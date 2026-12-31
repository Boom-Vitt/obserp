package cas

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ErrNotFound is returned when a requested manifest name or version does not exist.
var ErrNotFound = errors.New("cas: manifest not found")

// ManifestJSON is the atomic JSON snapshot written to manifests/<safe>.v<version>.json.
type ManifestJSON struct {
	Name       string   `json:"name"`
	Version    int64    `json:"version"`
	TotalBytes int64    `json:"total_bytes"`
	FileBlake3 string   `json:"file_blake3"`
	CreatedAt  int64    `json:"created_at"`
	Chunks     []string `json:"chunks"`
}

// RepoStats summarizes repository-wide storage and deduplication metrics.
type RepoStats struct {
	Files        int64   `json:"files"`
	UniqueNames  int64   `json:"unique_names"`
	UniqueChunks int64   `json:"unique_chunks"`
	PackCount    int64   `json:"pack_count"`
	LogicalBytes int64   `json:"logical_bytes"`
	StoredBytes  int64   `json:"stored_bytes"`
	DedupRatio   float64 `json:"dedup_ratio"`
}

type manifestRecord struct {
	ManifestID int64
	Name       string
	Version    int64
	TotalBytes int64
	FileBlake3 [32]byte
	ChunkCount int64
	CreatedAt  int64
	Chunks     []chunkLocation
}

type chunkLocation struct {
	Hash      [32]byte
	PackID    string
	Offset    uint64
	StoredLen uint32
	RawLen    uint32
}

var schemaStatements = []string{
	`CREATE TABLE IF NOT EXISTS packs (
		pack_id TEXT PRIMARY KEY,
		chunk_count INTEGER NOT NULL,
		raw_bytes INTEGER NOT NULL,
		stored_bytes INTEGER NOT NULL,
		created_at INTEGER NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS chunks (
		chunk_hash BLOB PRIMARY KEY,
		pack_id TEXT NOT NULL REFERENCES packs(pack_id),
		offset INTEGER NOT NULL,
		stored_len INTEGER NOT NULL,
		raw_len INTEGER NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS idx_chunks_pack ON chunks(pack_id)`,
	`CREATE TABLE IF NOT EXISTS manifests (
		manifest_id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		version INTEGER NOT NULL,
		total_bytes INTEGER NOT NULL,
		file_blake3 BLOB NOT NULL,
		chunk_count INTEGER NOT NULL,
		created_at INTEGER NOT NULL,
		UNIQUE(name, version)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_manifests_name_ver ON manifests(name, version DESC)`,
	`CREATE TABLE IF NOT EXISTS manifest_chunks (
		manifest_id INTEGER NOT NULL REFERENCES manifests(manifest_id),
		seq INTEGER NOT NULL,
		chunk_hash BLOB NOT NULL REFERENCES chunks(chunk_hash),
		PRIMARY KEY(manifest_id, seq)
	)`,
}

func configureDB(ctx context.Context, db *sql.DB) error {
	db.SetMaxOpenConns(1)
	// Reading an attachment needs only these fixed connection settings.
	const timeout, keys = "PRAGMA busy_timeout = 5000", "PRAGMA foreign_keys = ON"
	if _, err := db.ExecContext(ctx, timeout); err != nil {
		return fmt.Errorf("cas: configure db (%s): %w", timeout, err)
	}
	if _, err := db.ExecContext(ctx, keys); err != nil {
		return fmt.Errorf("cas: configure db (%s): %w", keys, err)
	}
	return nil
}

func initSchema(ctx context.Context, db *sql.DB) error {
	if err := configureDB(ctx, db); err != nil {
		return err
	}
	for _, stmt := range schemaStatements {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("cas: init schema (%s): %w", firstLine(stmt), err)
		}
	}
	return nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return strings.TrimSpace(s)
}

func commitPutTx(
	ctx context.Context,
	db *sql.DB,
	sealedPacks []SealedPack,
	name string,
	totalBytes int64,
	fileHash [32]byte,
	chunkHashes [][32]byte,
	createdAt int64,
) (int64, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("cas: begin commit tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if len(sealedPacks) > 0 {
		packStmt, err := tx.PrepareContext(ctx,
			`INSERT OR IGNORE INTO packs(pack_id, chunk_count, raw_bytes, stored_bytes, created_at) VALUES (?, ?, ?, ?, ?)`)
		if err != nil {
			return 0, fmt.Errorf("cas: prepare pack insert: %w", err)
		}
		chunkStmt, err := tx.PrepareContext(ctx,
			`INSERT OR IGNORE INTO chunks(chunk_hash, pack_id, offset, stored_len, raw_len) VALUES (?, ?, ?, ?, ?)`)
		if err != nil {
			_ = packStmt.Close()
			return 0, fmt.Errorf("cas: prepare chunk insert: %w", err)
		}

		for _, sp := range sealedPacks {
			if _, err := packStmt.ExecContext(ctx, sp.PackID, sp.ChunkCount, sp.RawBytes, sp.StoredBytes, createdAt); err != nil {
				_ = chunkStmt.Close()
				_ = packStmt.Close()
				return 0, fmt.Errorf("cas: insert pack %s: %w", sp.PackID, err)
			}
			for _, e := range sp.Entries {
				if _, err := chunkStmt.ExecContext(ctx, e.Hash[:], sp.PackID, int64(e.Offset), int64(e.StoredLen), int64(e.RawLen)); err != nil {
					_ = chunkStmt.Close()
					_ = packStmt.Close()
					return 0, fmt.Errorf("cas: insert chunk in pack %s: %w", sp.PackID, err)
				}
			}
		}
		_ = chunkStmt.Close()
		_ = packStmt.Close()
	}

	var nextVersion int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) + 1 FROM manifests WHERE name = ?`, name).Scan(&nextVersion); err != nil {
		return 0, fmt.Errorf("cas: compute next version: %w", err)
	}

	res, err := tx.ExecContext(ctx,
		`INSERT INTO manifests(name, version, total_bytes, file_blake3, chunk_count, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		name, nextVersion, totalBytes, fileHash[:], len(chunkHashes), createdAt)
	if err != nil {
		return 0, fmt.Errorf("cas: insert manifest: %w", err)
	}
	manifestID, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("cas: read manifest_id: %w", err)
	}

	if len(chunkHashes) > 0 {
		mcStmt, err := tx.PrepareContext(ctx,
			`INSERT INTO manifest_chunks(manifest_id, seq, chunk_hash) VALUES (?, ?, ?)`)
		if err != nil {
			return 0, fmt.Errorf("cas: prepare manifest_chunks insert: %w", err)
		}
		for i, h := range chunkHashes {
			if _, err := mcStmt.ExecContext(ctx, manifestID, i, h[:]); err != nil {
				_ = mcStmt.Close()
				return 0, fmt.Errorf("cas: insert manifest chunk seq %d: %w", i, err)
			}
		}
		_ = mcStmt.Close()
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("cas: commit manifest tx: %w", err)
	}
	return nextVersion, nil
}

func loadManifest(ctx context.Context, db *sql.DB, name string, version int64) (*manifestRecord, error) {
	var rec manifestRecord
	var hashBytes []byte
	var row *sql.Row
	if version <= 0 {
		row = db.QueryRowContext(ctx,
			`SELECT manifest_id, name, version, total_bytes, file_blake3, chunk_count, created_at
			 FROM manifests WHERE name = ? ORDER BY version DESC LIMIT 1`, name)
	} else {
		row = db.QueryRowContext(ctx,
			`SELECT manifest_id, name, version, total_bytes, file_blake3, chunk_count, created_at
			 FROM manifests WHERE name = ? AND version = ?`, name, version)
	}
	if err := row.Scan(&rec.ManifestID, &rec.Name, &rec.Version, &rec.TotalBytes, &hashBytes, &rec.ChunkCount, &rec.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: %s (version=%d)", ErrNotFound, name, version)
		}
		return nil, fmt.Errorf("cas: query manifest: %w", err)
	}
	if len(hashBytes) != 32 {
		return nil, fmt.Errorf("cas: corrupt file_blake3 length %d in manifest %d", len(hashBytes), rec.ManifestID)
	}
	copy(rec.FileBlake3[:], hashBytes)

	rows, err := db.QueryContext(ctx,
		`SELECT mc.chunk_hash, c.pack_id, c.offset, c.stored_len, c.raw_len
		 FROM manifest_chunks mc
		 JOIN chunks c ON c.chunk_hash = mc.chunk_hash
		 WHERE mc.manifest_id = ?
		 ORDER BY mc.seq ASC`, rec.ManifestID)
	if err != nil {
		return nil, fmt.Errorf("cas: query manifest chunks: %w", err)
	}
	defer rows.Close()

	rec.Chunks = make([]chunkLocation, 0, rec.ChunkCount)
	for rows.Next() {
		var hBytes []byte
		var packID string
		var offset, storedLen, rawLen int64
		if err := rows.Scan(&hBytes, &packID, &offset, &storedLen, &rawLen); err != nil {
			return nil, fmt.Errorf("cas: scan manifest chunk: %w", err)
		}
		if len(hBytes) != 32 || offset < 0 || storedLen < 0 || rawLen < 0 {
			return nil, fmt.Errorf("cas: corrupt chunk metadata in manifest %d", rec.ManifestID)
		}
		var loc chunkLocation
		copy(loc.Hash[:], hBytes)
		loc.PackID = packID
		loc.Offset = uint64(offset)
		loc.StoredLen = uint32(storedLen)
		loc.RawLen = uint32(rawLen)
		rec.Chunks = append(rec.Chunks, loc)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("cas: iterate manifest chunks: %w", err)
	}
	if int64(len(rec.Chunks)) != rec.ChunkCount {
		return nil, fmt.Errorf("cas: manifest %d chunk count mismatch (got %d, expected %d)",
			rec.ManifestID, len(rec.Chunks), rec.ChunkCount)
	}
	return &rec, nil
}

func queryRepoStats(ctx context.Context, db *sql.DB) (RepoStats, error) {
	var st RepoStats
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*), COUNT(DISTINCT name), COALESCE(SUM(total_bytes), 0) FROM manifests`).
		Scan(&st.Files, &st.UniqueNames, &st.LogicalBytes); err != nil {
		return RepoStats{}, fmt.Errorf("cas: query manifest stats: %w", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM chunks`).Scan(&st.UniqueChunks); err != nil {
		return RepoStats{}, fmt.Errorf("cas: query chunk stats: %w", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(stored_bytes), 0) FROM packs`).
		Scan(&st.PackCount, &st.StoredBytes); err != nil {
		return RepoStats{}, fmt.Errorf("cas: query pack stats: %w", err)
	}
	if st.StoredBytes > 0 {
		st.DedupRatio = float64(st.LogicalBytes) / float64(st.StoredBytes)
	}
	return st, nil
}

func writeManifestJSONSnapshot(manifestsDir string, name string, version int64, totalBytes int64, fileHash [32]byte, createdAt int64, chunkHashes [][32]byte) error {
	chunksHex := make([]string, len(chunkHashes))
	for i, h := range chunkHashes {
		chunksHex[i] = hex.EncodeToString(h[:])
	}
	payload, err := json.MarshalIndent(ManifestJSON{
		Name:       name,
		Version:    version,
		TotalBytes: totalBytes,
		FileBlake3: hex.EncodeToString(fileHash[:]),
		CreatedAt:  createdAt,
		Chunks:     chunksHex,
	}, "", "  ")
	if err != nil {
		return fmt.Errorf("cas: marshal manifest json: %w", err)
	}
	payload = append(payload, '\n')

	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return fmt.Errorf("cas: random temp manifest name: %w", err)
	}
	tmpPath := filepath.Join(manifestsDir, ".tmp-"+hex.EncodeToString(rnd[:])+".json")
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("cas: create temp manifest json: %w", err)
	}
	if _, err := f.Write(payload); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("cas: write temp manifest json: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("cas: sync temp manifest json: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("cas: close temp manifest json: %w", err)
	}

	dstPath := filepath.Join(manifestsDir, safeManifestFilename(name, version))
	if err := os.Rename(tmpPath, dstPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("cas: install manifest json: %w", err)
	}
	return syncDir(manifestsDir)
}

func safeManifestFilename(name string, version int64) string {
	var b strings.Builder
	for i := 0; i < len(name) && b.Len() < 48; i++ {
		c := name[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	slug := strings.TrimLeft(b.String(), ".")
	if slug == "" {
		slug = "blob"
	}
	sum := sha256.Sum256([]byte(name))
	return fmt.Sprintf("%s-%s.v%d.json", slug, hex.EncodeToString(sum[:6]), version)
}
