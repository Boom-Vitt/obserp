package cas

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/zeebo/blake3"
)

// PutOptions controls optional behavior during PutWithOptions / PutReaderWithOptions.
type PutOptions struct {
	CompressZstd bool
}

// PutResult reports chunking and deduplication statistics for a completed Put.
type PutResult struct {
	Name          string
	Version       int64
	FileBlake3    [32]byte
	TotalChunks   int
	NewChunks     int
	DedupedChunks int
	TotalBytes    int64
	NewBytes      int64
	DedupedBytes  int64
	PacksCreated  int
	CreatedAt     int64
}

// Repo is an opened handle to an on-disk Xet-style CAS repository.
type Repo struct {
	dir          string
	packsDir     string
	manifestsDir string
	db           *sql.DB
}

// DriverName returns the active embedded SQL driver ("turso" on desktop/server, "sqlite3" on mobileembed/cas_sqlite).
func DriverName() string {
	return dbDriverName
}

// OrgRepoDir resolves the isolated per-organisation CAS repository directory under baseRoot.
// orgID must be 1..64 strictly lowercase ASCII characters in [a-z0-9_-] starting with [a-z0-9]
// so uppercase variants can never silently alias another tenant's repository.
func OrgRepoDir(baseRoot, orgID string) (string, error) {
	trimmedRoot := strings.TrimSpace(baseRoot)
	if trimmedRoot == "" || strings.ContainsRune(baseRoot, 0) {
		return "", errors.New("cas: base root directory required")
	}
	if orgID == "" || len(orgID) > 64 || strings.TrimSpace(orgID) != orgID {
		return "", fmt.Errorf("cas: invalid org id %q", orgID)
	}
	for i := 0; i < len(orgID); i++ {
		c := orgID[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		if i == 0 && !isAlphaNum {
			return "", fmt.Errorf("cas: invalid org id %q (must start with lowercase alphanumeric)", orgID)
		}
		if !isAlphaNum && c != '-' && c != '_' {
			return "", fmt.Errorf("cas: invalid org id %q (must be strictly lowercase [a-z0-9_-])", orgID)
		}
	}
	absBase, err := filepath.Abs(trimmedRoot)
	if err != nil {
		return "", fmt.Errorf("cas: resolve base root: %w", err)
	}
	joined := filepath.Join(absBase, orgID)
	if filepath.Dir(joined) != absBase || filepath.Base(joined) != orgID {
		return "", fmt.Errorf("cas: invalid org id %q (path escape)", orgID)
	}
	return joined, nil
}

// ValidateName rejects empty names, path traversal, leading slashes, backslashes, and control characters.
func ValidateName(name string) error {
	if name == "" {
		return errors.New("cas: name must not be empty")
	}
	if strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") {
		return fmt.Errorf("cas: invalid name %q (leading/trailing slash)", name)
	}
	if strings.Contains(name, `\`) || strings.Contains(name, "..") {
		return fmt.Errorf("cas: invalid name %q (forbidden path token)", name)
	}
	for i := 0; i < len(name); i++ {
		if name[i] < 0x20 || name[i] == 0x7f {
			return fmt.Errorf("cas: invalid name %q (control character)", name)
		}
	}
	for _, seg := range strings.Split(name, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("cas: invalid name %q (empty or relative segment)", name)
		}
	}
	return nil
}

// Init creates a new CAS repository layout (packs/, manifests/, index.db, .cas.lock).
func Init(repoDir string) error {
	if strings.TrimSpace(repoDir) == "" {
		return errors.New("cas: repo directory required")
	}
	absDir, err := filepath.Abs(repoDir)
	if err != nil {
		return fmt.Errorf("cas: resolve repo path: %w", err)
	}
	for _, sub := range []string{absDir, filepath.Join(absDir, "packs"), filepath.Join(absDir, "manifests")} {
		if err := os.MkdirAll(sub, 0o755); err != nil {
			return fmt.Errorf("cas: create directory %s: %w", sub, err)
		}
	}
	lockFile, err := os.OpenFile(filepath.Join(absDir, ".cas.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("cas: create lock file: %w", err)
	}
	_ = lockFile.Close()

	unlock, err := lockRepo(absDir)
	if err != nil {
		return err
	}
	defer unlock()

	db, err := openIndexDB(filepath.Join(absDir, "index.db"))
	if err != nil {
		return fmt.Errorf("cas: open index.db: %w", err)
	}
	defer db.Close()
	if err := initSchema(context.Background(), db); err != nil {
		return err
	}
	return nil
}

// Open opens an initialized CAS repository.
func Open(repoDir string) (*Repo, error) {
	if strings.TrimSpace(repoDir) == "" {
		return nil, errors.New("cas: repo directory required")
	}
	absDir, err := filepath.Abs(repoDir)
	if err != nil {
		return nil, fmt.Errorf("cas: resolve repo path: %w", err)
	}
	indexPath := filepath.Join(absDir, "index.db")
	if _, err := os.Stat(indexPath); err != nil {
		return nil, fmt.Errorf("cas: repository not initialized at %s: %w", absDir, err)
	}
	db, err := openIndexDB(indexPath)
	if err != nil {
		return nil, fmt.Errorf("cas: open index.db: %w", err)
	}
	if err := configureDB(context.Background(), db); err != nil {
		_ = db.Close()
		return nil, err
	}
	var schemaCheck int
	if err := db.QueryRowContext(context.Background(), `SELECT 1 FROM manifests LIMIT 1`).Scan(&schemaCheck); err != nil && !errors.Is(err, sql.ErrNoRows) {
		_ = db.Close()
		return nil, fmt.Errorf("cas: verify index.db: %w", err)
	}
	return &Repo{
		dir:          absDir,
		packsDir:     filepath.Join(absDir, "packs"),
		manifestsDir: filepath.Join(absDir, "manifests"),
		db:           db,
	}, nil
}

// Close closes the underlying index database connection.
func (r *Repo) Close() error {
	if r == nil || r.db == nil {
		return nil
	}
	return r.db.Close()
}

// Put streams srcPath through FastCDC, deduplicates chunks, writes immutable .xorb packs,
// and commits a new manifest version atomically.
func (r *Repo) Put(ctx context.Context, srcPath string, name string, cfg ChunkConfig) (PutResult, error) {
	return r.PutWithOptions(ctx, srcPath, name, cfg, PutOptions{})
}

// PutWithOptions streams srcPath through FastCDC with optional pack compression.
func (r *Repo) PutWithOptions(ctx context.Context, srcPath string, name string, cfg ChunkConfig, opts PutOptions) (PutResult, error) {
	if err := ValidateName(name); err != nil {
		return PutResult{}, err
	}
	f, err := os.Open(srcPath)
	if err != nil {
		return PutResult{}, fmt.Errorf("cas: open input file: %w", err)
	}
	defer f.Close()
	return r.PutReaderWithOptions(ctx, f, name, cfg, opts)
}

// PutReaderWithOptions streams input from src through FastCDC with optional zstd compression,
// deduplicates against both the current batch and index.db, flushes sealed .xorb packs first,
// and commits metadata in one DB transaction.
func (r *Repo) PutReaderWithOptions(ctx context.Context, src io.Reader, name string, cfg ChunkConfig, opts PutOptions) (PutResult, error) {
	if err := ValidateName(name); err != nil {
		return PutResult{}, err
	}
	fileHasher := blake3.New()
	chunker, err := NewChunker(io.TeeReader(src, fileHasher), cfg)
	if err != nil {
		return PutResult{}, err
	}

	var zstdEnc *zstd.Encoder
	if opts.CompressZstd {
		zstdEnc, err = zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedDefault), zstd.WithEncoderConcurrency(1))
		if err != nil {
			return PutResult{}, fmt.Errorf("cas: create zstd encoder: %w", err)
		}
		defer zstdEnc.Close()
	}

	unlock, err := lockRepo(r.dir)
	if err != nil {
		return PutResult{}, err
	}
	defer unlock()

	existsStmt, err := r.db.PrepareContext(ctx, `SELECT 1 FROM chunks WHERE chunk_hash = ? LIMIT 1`)
	if err != nil {
		return PutResult{}, fmt.Errorf("cas: prepare chunk lookup: %w", err)
	}

	inBatchSeen := make(map[[32]byte]struct{})
	var chunkHashes [][32]byte
	var sealedPacks []SealedPack
	var currentPack *PackWriter
	defer func() {
		if existsStmt != nil {
			_ = existsStmt.Close()
		}
		if currentPack != nil {
			currentPack.Abort()
		}
	}()

	var res PutResult
	res.Name = name

	for {
		if err := ctx.Err(); err != nil {
			return PutResult{}, err
		}
		chunk, err := chunker.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return PutResult{}, fmt.Errorf("cas: chunk input: %w", err)
		}

		h := blake3.Sum256(chunk)
		chunkHashes = append(chunkHashes, h)
		chunkLen := int64(len(chunk))
		res.TotalChunks++
		res.TotalBytes += chunkLen

		if _, seen := inBatchSeen[h]; seen {
			res.DedupedChunks++
			res.DedupedBytes += chunkLen
			continue
		}

		var dummy int
		lookupErr := existsStmt.QueryRowContext(ctx, h[:]).Scan(&dummy)
		if lookupErr == nil {
			inBatchSeen[h] = struct{}{}
			res.DedupedChunks++
			res.DedupedBytes += chunkLen
			continue
		}
		if !errors.Is(lookupErr, sql.ErrNoRows) {
			return PutResult{}, fmt.Errorf("cas: lookup chunk: %w", lookupErr)
		}

		inBatchSeen[h] = struct{}{}
		res.NewChunks++
		res.NewBytes += chunkLen

		stored := chunk
		if zstdEnc != nil {
			stored = zstdEnc.EncodeAll(chunk, nil)
		}
		if currentPack != nil && !currentPack.CanFit(len(stored)) {
			sp, err := currentPack.Seal()
			if err != nil {
				return PutResult{}, err
			}
			sealedPacks = append(sealedPacks, sp)
			currentPack = nil
		}
		if currentPack == nil {
			currentPack, err = NewPackWriterWithOptions(r.packsDir, opts.CompressZstd)
			if err != nil {
				return PutResult{}, err
			}
		}
		if err := currentPack.addChunkEncoded(h, stored, len(chunk)); err != nil {
			return PutResult{}, err
		}
	}

	if currentPack != nil {
		sp, err := currentPack.Seal()
		if err != nil {
			return PutResult{}, err
		}
		sealedPacks = append(sealedPacks, sp)
		currentPack = nil
	}

	// Close read statement before starting the write transaction on our single DB connection.
	_ = existsStmt.Close()
	existsStmt = nil

	copy(res.FileBlake3[:], fileHasher.Sum(nil))
	res.PacksCreated = len(sealedPacks)
	res.CreatedAt = time.Now().Unix()

	version, err := commitPutTx(ctx, r.db, sealedPacks, name, res.TotalBytes, res.FileBlake3, chunkHashes, res.CreatedAt)
	if err != nil {
		return PutResult{}, err
	}
	res.Version = version

	if err := writeManifestJSONSnapshot(r.manifestsDir, name, version, res.TotalBytes, res.FileBlake3, res.CreatedAt, chunkHashes); err != nil {
		return PutResult{}, err
	}
	return res, nil
}

// GetToWriter streams a stored file (latest version when version == 0) into dst, verifying
// every chunk BLAKE3 digest, expected raw length, and the whole-file BLAKE3 digest.
func (r *Repo) GetToWriter(ctx context.Context, name string, version int64, dst io.Writer) (int64, [32]byte, error) {
	if err := ValidateName(name); err != nil {
		return 0, [32]byte{}, err
	}
	if version < 0 {
		return 0, [32]byte{}, fmt.Errorf("cas: invalid version %d", version)
	}
	if dst == nil {
		return 0, [32]byte{}, errors.New("cas: destination writer required")
	}

	rec, err := loadManifest(ctx, r.db, name, version)
	if err != nil {
		return 0, [32]byte{}, err
	}

	packCache := make(map[string]*validatedPack)
	defer func() {
		for _, pf := range packCache {
			_ = pf.file.Close()
		}
	}()

	fileHasher := blake3.New()
	var written int64
	for _, cl := range rec.Chunks {
		if err := ctx.Err(); err != nil {
			return written, [32]byte{}, err
		}
		pf, ok := packCache[cl.PackID]
		if !ok {
			pf, err = openValidatedPack(r.packsDir, cl.PackID)
			if err != nil {
				return written, [32]byte{}, err
			}
			packCache[cl.PackID] = pf
		}
		data, err := pf.readChunk(cl.Offset, cl.StoredLen, cl.RawLen, cl.Hash)
		if err != nil {
			return written, [32]byte{}, err
		}
		if _, err := dst.Write(data); err != nil {
			return written, [32]byte{}, fmt.Errorf("cas: write output chunk: %w", err)
		}
		_, _ = fileHasher.Write(data)
		written += int64(len(data))
	}

	var gotFileHash [32]byte
	copy(gotFileHash[:], fileHasher.Sum(nil))
	if written != rec.TotalBytes {
		return written, [32]byte{}, fmt.Errorf("cas: reconstructed byte count mismatch (got %d, want %d)", written, rec.TotalBytes)
	}
	if gotFileHash != rec.FileBlake3 {
		return written, [32]byte{}, fmt.Errorf("cas: whole-file BLAKE3 mismatch (got %x, want %x)", gotFileHash, rec.FileBlake3)
	}
	return written, gotFileHash, nil
}

// Get reconstructs a stored file (latest version when version == 0) into outputPath atomically,
// verifying every chunk BLAKE3 digest and the streaming whole-file BLAKE3 digest.
func (r *Repo) Get(ctx context.Context, name string, version int64, outputPath string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	if version < 0 {
		return fmt.Errorf("cas: invalid version %d", version)
	}
	if strings.TrimSpace(outputPath) == "" {
		return errors.New("cas: output path required")
	}

	outDir := filepath.Dir(outputPath)
	tmpFile, err := os.CreateTemp(outDir, ".obserp-cas-get-*")
	if err != nil {
		return fmt.Errorf("cas: create temp output: %w", err)
	}
	tmpPath := tmpFile.Name()
	committed := false
	defer func() {
		if !committed {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	if _, _, err := r.GetToWriter(ctx, name, version, tmpFile); err != nil {
		return err
	}

	if err := tmpFile.Sync(); err != nil {
		return fmt.Errorf("cas: sync output file: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("cas: close output file: %w", err)
	}
	if err := os.Rename(tmpPath, outputPath); err != nil {
		return fmt.Errorf("cas: move output file into place: %w", err)
	}
	committed = true
	return nil
}

// Stats returns repository-wide file, chunk, pack, and deduplication statistics.
func (r *Repo) Stats(ctx context.Context) (RepoStats, error) {
	return queryRepoStats(ctx, r.db)
}

// HasManifest reports whether at least one manifest version exists for name.
func (r *Repo) HasManifest(ctx context.Context, name string) (bool, error) {
	if err := ValidateName(name); err != nil {
		return false, err
	}
	var dummy int
	err := r.db.QueryRowContext(ctx, `SELECT 1 FROM manifests WHERE name = ? LIMIT 1`, name).Scan(&dummy)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("cas: check manifest %s: %w", name, err)
	}
	return true, nil
}

// PurgeManifest physically removes all versions of manifest name, its JSON snapshots,
// any chunks no longer referenced by remaining manifests, and all bytes of those dead chunks
// from .xorb packs (deleting empty packs and rewriting shared packs atomically).
func (r *Repo) PurgeManifest(name string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	unlock, err := lockRepo(r.dir)
	if err != nil {
		return err
	}
	defer unlock()

	ctx := context.Background()
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("cas: begin purge tx: %w", err)
	}
	committed := false
	var newlyCreatedPacks []string
	defer func() {
		if !committed {
			_ = tx.Rollback()
			for _, pid := range newlyCreatedPacks {
				_ = os.Remove(filepath.Join(r.packsDir, pid+".xorb"))
			}
		}
	}()

	rows, err := tx.QueryContext(ctx, `SELECT manifest_id, version FROM manifests WHERE name = ?`, name)
	if err != nil {
		return fmt.Errorf("cas: query manifests for purge: %w", err)
	}
	var manifestIDs []int64
	var versions []int64
	for rows.Next() {
		var mid, ver int64
		if err := rows.Scan(&mid, &ver); err != nil {
			_ = rows.Close()
			return fmt.Errorf("cas: scan manifest for purge: %w", err)
		}
		manifestIDs = append(manifestIDs, mid)
		versions = append(versions, ver)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("cas: iterate manifests for purge: %w", err)
	}
	_ = rows.Close()
	if len(manifestIDs) == 0 {
		return nil
	}

	candidateSet := make(map[[32]byte]struct{})
	var candidates [][32]byte
	for _, mid := range manifestIDs {
		crows, err := tx.QueryContext(ctx, `SELECT chunk_hash FROM manifest_chunks WHERE manifest_id = ?`, mid)
		if err != nil {
			return fmt.Errorf("cas: query manifest chunks for purge: %w", err)
		}
		for crows.Next() {
			var hb []byte
			if err := crows.Scan(&hb); err != nil {
				_ = crows.Close()
				return fmt.Errorf("cas: scan chunk hash for purge: %w", err)
			}
			if len(hb) != 32 {
				continue
			}
			var h [32]byte
			copy(h[:], hb)
			if _, seen := candidateSet[h]; !seen {
				candidateSet[h] = struct{}{}
				candidates = append(candidates, h)
			}
		}
		if err := crows.Err(); err != nil {
			_ = crows.Close()
			return fmt.Errorf("cas: iterate chunk hashes for purge: %w", err)
		}
		_ = crows.Close()
	}

	for _, mid := range manifestIDs {
		if _, err := tx.ExecContext(ctx, `DELETE FROM manifest_chunks WHERE manifest_id = ?`, mid); err != nil {
			return fmt.Errorf("cas: delete manifest_chunks: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM manifests WHERE manifest_id = ?`, mid); err != nil {
			return fmt.Errorf("cas: delete manifest: %w", err)
		}
	}

	affectedPackSet := make(map[string]struct{})
	for _, h := range candidates {
		var ref int
		refErr := tx.QueryRowContext(ctx, `SELECT 1 FROM manifest_chunks WHERE chunk_hash = ? LIMIT 1`, h[:]).Scan(&ref)
		if refErr == nil {
			continue
		}
		if !errors.Is(refErr, sql.ErrNoRows) {
			return fmt.Errorf("cas: check chunk reference: %w", refErr)
		}
		var packID string
		if err := tx.QueryRowContext(ctx, `SELECT pack_id FROM chunks WHERE chunk_hash = ?`, h[:]).Scan(&packID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			return fmt.Errorf("cas: lookup chunk pack: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM chunks WHERE chunk_hash = ?`, h[:]); err != nil {
			return fmt.Errorf("cas: delete unreferenced chunk: %w", err)
		}
		affectedPackSet[packID] = struct{}{}
	}

	affectedPacks := make([]string, 0, len(affectedPackSet))
	for pid := range affectedPackSet {
		affectedPacks = append(affectedPacks, pid)
	}
	sort.Strings(affectedPacks)

	var packsToDelete []string
	nowUnix := time.Now().Unix()
	for _, oldPackID := range affectedPacks {
		if !isValidPackID(oldPackID) {
			return fmt.Errorf("cas: invalid pack id %q during purge", oldPackID)
		}
		srows, err := tx.QueryContext(ctx,
			`SELECT chunk_hash, offset, stored_len, raw_len FROM chunks WHERE pack_id = ? ORDER BY offset ASC`, oldPackID)
		if err != nil {
			return fmt.Errorf("cas: query surviving chunks in pack %s: %w", oldPackID, err)
		}
		var survivors []chunkLocation
		for srows.Next() {
			var hb []byte
			var offset, storedLen, rawLen int64
			if err := srows.Scan(&hb, &offset, &storedLen, &rawLen); err != nil {
				_ = srows.Close()
				return fmt.Errorf("cas: scan surviving chunk: %w", err)
			}
			if len(hb) != 32 || offset < 0 || storedLen < 0 || rawLen < 0 {
				_ = srows.Close()
				return fmt.Errorf("cas: corrupt chunk row in pack %s", oldPackID)
			}
			var cl chunkLocation
			copy(cl.Hash[:], hb)
			cl.PackID = oldPackID
			cl.Offset = uint64(offset)
			cl.StoredLen = uint32(storedLen)
			cl.RawLen = uint32(rawLen)
			survivors = append(survivors, cl)
		}
		if err := srows.Err(); err != nil {
			_ = srows.Close()
			return fmt.Errorf("cas: iterate surviving chunks: %w", err)
		}
		_ = srows.Close()

		if len(survivors) == 0 {
			if _, err := tx.ExecContext(ctx, `DELETE FROM packs WHERE pack_id = ?`, oldPackID); err != nil {
				return fmt.Errorf("cas: delete empty pack %s: %w", oldPackID, err)
			}
			packsToDelete = append(packsToDelete, oldPackID)
			continue
		}

		// Shared pack: rewrite a clean .xorb containing ONLY surviving chunks.
		sp, err := r.rewritePackClean(oldPackID, survivors)
		if err != nil {
			return err
		}
		var exists int
		exErr := tx.QueryRowContext(ctx, `SELECT 1 FROM packs WHERE pack_id = ? LIMIT 1`, sp.PackID).Scan(&exists)
		if errors.Is(exErr, sql.ErrNoRows) {
			newlyCreatedPacks = append(newlyCreatedPacks, sp.PackID)
		} else if exErr != nil {
			return fmt.Errorf("cas: check rewritten pack %s: %w", sp.PackID, exErr)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO packs(pack_id, chunk_count, raw_bytes, stored_bytes, created_at) VALUES (?, ?, ?, ?, ?)`,
			sp.PackID, sp.ChunkCount, sp.RawBytes, sp.StoredBytes, nowUnix); err != nil {
			return fmt.Errorf("cas: insert rewritten pack %s: %w", sp.PackID, err)
		}
		for _, e := range sp.Entries {
			if _, err := tx.ExecContext(ctx,
				`UPDATE chunks SET pack_id = ?, offset = ?, stored_len = ?, raw_len = ? WHERE chunk_hash = ?`,
				sp.PackID, int64(e.Offset), int64(e.StoredLen), int64(e.RawLen), e.Hash[:]); err != nil {
				return fmt.Errorf("cas: repoint chunk to rewritten pack %s: %w", sp.PackID, err)
			}
		}
		if sp.PackID != oldPackID {
			if _, err := tx.ExecContext(ctx, `DELETE FROM packs WHERE pack_id = ?`, oldPackID); err != nil {
				return fmt.Errorf("cas: delete superseded pack %s: %w", oldPackID, err)
			}
			packsToDelete = append(packsToDelete, oldPackID)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("cas: commit purge tx: %w", err)
	}
	committed = true

	for _, ver := range versions {
		snapPath := filepath.Join(r.manifestsDir, safeManifestFilename(name, ver))
		if err := os.Remove(snapPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("cas: remove manifest snapshot %s: %w", snapPath, err)
		}
	}
	_ = syncDir(r.manifestsDir)

	for _, pid := range packsToDelete {
		packPath := filepath.Join(r.packsDir, pid+".xorb")
		if err := os.Remove(packPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("cas: remove purged pack %s: %w", pid, err)
		}
	}
	_ = syncDir(r.packsDir)
	return nil
}

func (r *Repo) rewritePackClean(oldPackID string, survivors []chunkLocation) (SealedPack, error) {
	oldPack, err := openValidatedPack(r.packsDir, oldPackID)
	if err != nil {
		return SealedPack{}, err
	}
	defer func() { _ = oldPack.file.Close() }()

	compressZstd := (oldPack.hdr.Flags & xorbFlagZstd) != 0
	pw, err := NewPackWriterWithOptions(r.packsDir, compressZstd)
	if err != nil {
		return SealedPack{}, err
	}
	defer pw.Abort()

	for _, cl := range survivors {
		// Verify integrity of each surviving chunk before copying its stored bytes into the new pack.
		if _, err := oldPack.readChunk(cl.Offset, cl.StoredLen, cl.RawLen, cl.Hash); err != nil {
			return SealedPack{}, err
		}
		stored := make([]byte, cl.StoredLen)
		if _, err := oldPack.file.ReadAt(stored, int64(cl.Offset)); err != nil {
			return SealedPack{}, fmt.Errorf("cas: read surviving chunk from %s: %w", oldPackID, err)
		}
		if err := pw.addChunkEncoded(cl.Hash, stored, int(cl.RawLen)); err != nil {
			return SealedPack{}, err
		}
	}
	return pw.Seal()
}

// PutOrgBlob stores data into the isolated per-organisation CAS repository at OrgRepoDir(casRoot, orgID)
// under manifest name using zstd compression, initializing the org repository on first write.
// Callers must enforce PHI screening before calling PutOrgBlob.
func PutOrgBlob(ctx context.Context, casRoot, orgID, name string, data []byte) error {
	orgDir, err := OrgRepoDir(casRoot, orgID)
	if err != nil {
		return err
	}
	if _, statErr := os.Stat(filepath.Join(orgDir, "index.db")); os.IsNotExist(statErr) {
		if err := Init(orgDir); err != nil {
			return err
		}
	}
	repo, err := Open(orgDir)
	if err != nil {
		return err
	}
	defer func() { _ = repo.Close() }()
	_, err = repo.PutReaderWithOptions(ctx, bytes.NewReader(data), name, DefaultChunkConfig(), PutOptions{CompressZstd: true})
	return err
}

// PurgeOrgBlob physically removes manifest name and any unreferenced chunk bytes from the
// isolated per-organisation CAS repository at OrgRepoDir(casRoot, orgID).
// Returns nil when the org repository does not exist yet.
func PurgeOrgBlob(casRoot, orgID, name string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	orgDir, err := OrgRepoDir(casRoot, orgID)
	if err != nil {
		return err
	}
	if _, statErr := os.Stat(filepath.Join(orgDir, "index.db")); os.IsNotExist(statErr) {
		return nil
	}
	repo, err := Open(orgDir)
	if err != nil {
		return err
	}
	defer func() { _ = repo.Close() }()
	return repo.PurgeManifest(name)
}
