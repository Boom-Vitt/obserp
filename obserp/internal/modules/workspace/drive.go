package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Boom-Vitt/obserp/internal/cas"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/google/uuid"
	_ "golang.org/x/image/webp"
)

const maxDriveDownloadBytes int64 = 1 << 30

// DriveCASResult summarizes a phiguard-screened drive version written to an org's CAS repo.
type DriveCASResult struct {
	ManifestName string
	SizeBytes    int64
	SHA256       string
	Put          cas.PutResult
}

var errDriveSizeExceeded = errors.New("workspace: drive payload exceeds expected size")

// StoreDriveVersionCAS screens drive bytes through phiguard BEFORE touching CAS, stores them in
// the org's isolated CAS repo under drive/<fileID>/<versionID>, and returns the verified byte
// length and SHA-256 digest matching drive_file_versions metadata.
func StoreDriveVersionCAS(casRoot, orgID, fileID, versionID string, data io.Reader, compress bool) (DriveCASResult, error) {
	if strings.TrimSpace(casRoot) == "" || !filepath.IsAbs(casRoot) {
		return DriveCASResult{}, errors.New("workspace: absolute casRoot required")
	}
	if !isLowerUUID(fileID) || !isLowerUUID(versionID) {
		return DriveCASResult{}, erpwire.ErrBadArguments
	}
	if data == nil {
		return DriveCASResult{}, erpwire.ErrBadArguments
	}
	orgDir, err := cas.OrgRepoDir(casRoot, orgID)
	if err != nil {
		return DriveCASResult{}, err
	}

	payload, err := io.ReadAll(io.LimitReader(data, maxDriveDownloadBytes+1))
	if err != nil {
		return DriveCASResult{}, err
	}
	if len(payload) == 0 || int64(len(payload)) > maxDriveDownloadBytes {
		return DriveCASResult{}, erpwire.ErrBadArguments
	}

	manifestName := fmt.Sprintf("drive/%s/%s", fileID, versionID)
	// Mandatory PHI gate BEFORE creating org CAS directory or writing any chunk/pack.
	if err := phiguard.CheckName(manifestName); err != nil {
		return DriveCASResult{}, err
	}
	if err := screenDriveCASPayload(payload); err != nil {
		return DriveCASResult{}, err
	}

	sum := sha256.Sum256(payload)
	shaHex := hex.EncodeToString(sum[:])

	if _, statErr := os.Stat(filepath.Join(orgDir, "index.db")); os.IsNotExist(statErr) {
		if err := cas.Init(orgDir); err != nil {
			return DriveCASResult{}, err
		}
	}
	repo, err := cas.Open(orgDir)
	if err != nil {
		return DriveCASResult{}, err
	}
	defer func() { _ = repo.Close() }()

	putRes, err := repo.PutReaderWithOptions(
		context.Background(),
		bytes.NewReader(payload),
		manifestName,
		cas.DefaultChunkConfig(),
		cas.PutOptions{CompressZstd: compress},
	)
	if err != nil {
		return DriveCASResult{}, err
	}
	if putRes.TotalBytes != int64(len(payload)) {
		return DriveCASResult{}, fmt.Errorf("workspace: cas byte count mismatch (got %d, want %d)", putRes.TotalBytes, len(payload))
	}
	return DriveCASResult{
		ManifestName: manifestName,
		SizeBytes:    int64(len(payload)),
		SHA256:       shaHex,
		Put:          putRes,
	}, nil
}

const maxDriveImagePixels = 40_000_000

// screenDriveCASPayload screens text directly via phiguard.Check, images via decode +
// phiguard.LooksMedicalScan + metadata text runs, and other binary payloads via printable text runs.
// shortcut: non-text binary drive payloads screen extracted printable text runs (plus pixel check on images); compressed/encrypted streams are not unpacked here.
func screenDriveCASPayload(payload []byte) error {
	plain := utf8.Valid(payload) && !bytes.ContainsRune(payload, 0)
	text := string(payload)
	if !plain || bytes.HasPrefix(payload, []byte("%PDF-")) {
		text = extractPrintableRuns(payload)
	}
	// shortcut: a compressed PDF stream and the pixels of a photo are not read here, only where OCR or a parser opens them.
	if phiguard.MedicalOverlay(text) {
		return fmt.Errorf("%w (claim_form)", phiguard.ErrBlocked)
	}
	if plain {
		return phiguard.Check(phiguard.Field{Name: "drive_file", Text: string(payload)})
	}
	if isDriveImageMagic(payload) {
		cfg, _, err := image.DecodeConfig(bytes.NewReader(payload))
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > maxDriveImagePixels {
			return fmt.Errorf("%w (unreadable_image)", phiguard.ErrBlocked)
		}
		if _, _, err := image.Decode(bytes.NewReader(payload)); err != nil {
			return fmt.Errorf("%w (unreadable_image)", phiguard.ErrBlocked)
		}
		if phiguard.LooksMedicalScan(payload) {
			return fmt.Errorf("%w (medical_scan)", phiguard.ErrBlocked)
		}
		if runs := extractPrintableRuns(payload); runs != "" {
			return phiguard.Check(phiguard.Field{Name: "drive_file_meta", Text: runs})
		}
		return nil
	}
	if runs := extractPrintableRuns(payload); runs != "" {
		return phiguard.Check(phiguard.Field{Name: "drive_file_text", Text: runs})
	}
	return nil
}

func isDriveImageMagic(b []byte) bool {
	if len(b) >= 8 && bytes.Equal(b[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		return true
	}
	if len(b) >= 3 && b[0] == 0xff && b[1] == 0xd8 && b[2] == 0xff {
		return true
	}
	if len(b) >= 12 && bytes.Equal(b[:4], []byte("RIFF")) && bytes.Equal(b[8:12], []byte("WEBP")) {
		return true
	}
	return false
}

// extractPrintableRuns collects valid UTF-8 printable ASCII and Thai runs (>= 4 runes)
// from binary payloads so embedded PHI markers are caught without false-positive binary rejections.
func extractPrintableRuns(b []byte) string {
	var out strings.Builder
	var run strings.Builder
	runRunes := 0
	flush := func() {
		if runRunes >= 4 {
			if s := strings.TrimSpace(run.String()); len(s) >= 4 {
				if out.Len() > 0 {
					out.WriteByte('\n')
				}
				out.WriteString(s)
			}
		}
		run.Reset()
		runRunes = 0
	}
	for i := 0; i < len(b); {
		r, sz := utf8.DecodeRune(b[i:])
		if r == utf8.RuneError && sz == 1 {
			flush()
			i++
			continue
		}
		isAccepted := (r >= 0x20 && r <= 0x7e) || (r >= 0x0e00 && r <= 0x0e7f) || r == '\t' || r == '\n' || r == '\r'
		if isAccepted {
			run.WriteRune(r)
			runRunes++
		} else {
			flush()
		}
		i += sz
	}
	flush()
	return out.String()
}

var allowedDriveContentTypes = map[string]bool{
	"application/pdf": true,
	"image/jpeg":      true,
	"image/png":       true,
	"image/webp":      true,
	"text/plain":      true,
	"text/csv":        true,
	"text/html":       true,
	"application/zip": true,
	"video/mp4":       true,
	"video/webm":      true,
	"video/quicktime": true,
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document":   true,
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         true,
	"application/vnd.openxmlformats-officedocument.presentationml.presentation": true,
}

func (h *Handler) handleDriveDownload(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet) {
		return
	}
	if r.URL.RawQuery != "" {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}
	now := h.now()
	ctx, actor, ok := rpcutil.RequireActor(w, r, h.resolve, now, "")
	if !ok {
		return
	}
	id := r.PathValue("id")
	if len(id) != 36 || uuid.Validate(id) != nil {
		rpcutil.WriteError(w, erpwire.ErrBadArguments)
		return
	}
	if err := actor.AuthorizeScope("drive", "access", "", "", now); err != nil {
		rpcutil.WriteError(w, erpwire.ErrForbidden)
		return
	}
	if h.store == nil {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	hasLegacyRoot := h.filesRoot != "" && filepath.IsAbs(h.filesRoot)
	hasCASRoot := h.casRoot != "" && filepath.IsAbs(h.casRoot)
	if !hasLegacyRoot && !hasCASRoot {
		rpcutil.WriteError(w, erpwire.ErrNotFound)
		return
	}

	var fileName, versionID, contentType, sha256Hex string
	var sizeBytes int64
	err := h.store.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		files, err := tx.Select(ctx, erpwire.Select{
			Table:   "drive_files",
			Columns: []string{"id", "name", "trashed_at"},
			Where: []erpwire.Predicate{
				{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
				{Column: "id", Op: erpwire.Equal, Value: id},
				{Column: "trashed_at", Op: erpwire.Is, Value: nil},
			},
			Limit: 1,
		})
		if err != nil {
			return err
		}
		if len(files.Rows) == 0 || files.Rows[0]["trashed_at"] != nil {
			return erpwire.ErrNotFound
		}
		fileName, _ = files.Rows[0]["name"].(string)

		vers, err := tx.Select(ctx, erpwire.Select{
			Table:   "drive_file_versions",
			Columns: []string{"id", "version", "size_bytes", "content_type", "sha256"},
			Where: []erpwire.Predicate{
				{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
				{Column: "file_id", Op: erpwire.Equal, Value: id},
			},
			Order: []erpwire.Order{{Column: "version", Descending: true}},
			Limit: 1,
		})
		if err != nil {
			return err
		}
		if len(vers.Rows) == 0 {
			return erpwire.ErrNotFound
		}
		best := vers.Rows[0]
		bestVer, _ := rpcutil.SatangFromRow(best, "version")
		for _, candidate := range vers.Rows[1:] {
			if ver, ok := rpcutil.SatangFromRow(candidate, "version"); ok && ver > bestVer {
				bestVer = ver
				best = candidate
			}
		}
		versionID, _ = best["id"].(string)
		contentType, _ = best["content_type"].(string)
		sha256Hex, _ = best["sha256"].(string)
		sz, ok := rpcutil.SatangFromRow(best, "size_bytes")
		if !ok {
			return erpwire.ErrNotFound
		}
		sizeBytes = int64(sz)
		return nil
	})
	if errors.Is(err, erpwire.ErrForbidden) {
		err = erpwire.ErrNotFound
	}
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}

	if !isLowerUUID(versionID) || !allowedDriveContentTypes[contentType] || sizeBytes < 1 || sizeBytes > maxDriveDownloadBytes || !isLowerHex64(sha256Hex) {
		rpcutil.WriteError(w, erpwire.ErrNotFound)
		return
	}

	if hasCASRoot {
		served, failedClosed := tryServeDriveFromCAS(ctx, w, h.casRoot, actor.OrgID(), id, versionID, fileName, contentType, sha256Hex, sizeBytes)
		if served {
			return
		}
		if failedClosed {
			rpcutil.WriteError(w, erpwire.ErrNotFound)
			return
		}
	}

	if !hasLegacyRoot {
		rpcutil.WriteError(w, erpwire.ErrNotFound)
		return
	}

	root := filepath.Clean(h.filesRoot)
	diskPath := filepath.Join(root, versionID)
	if filepath.Dir(diskPath) != root {
		rpcutil.WriteError(w, erpwire.ErrNotFound)
		return
	}
	linfo, err := os.Lstat(diskPath)
	if err != nil || linfo.Mode()&os.ModeSymlink != 0 || !linfo.Mode().IsRegular() {
		rpcutil.WriteError(w, erpwire.ErrNotFound)
		return
	}
	f, err := os.Open(diskPath)
	if err != nil {
		rpcutil.WriteError(w, erpwire.ErrNotFound)
		return
	}
	defer func() { _ = f.Close() }()

	finfo, err := f.Stat()
	if err != nil || !finfo.Mode().IsRegular() || !os.SameFile(linfo, finfo) || finfo.Size() != sizeBytes {
		rpcutil.WriteError(w, erpwire.ErrNotFound)
		return
	}
	hasher := sha256.New()
	n, err := io.Copy(hasher, io.LimitReader(f, sizeBytes+1))
	if err != nil || n != sizeBytes || hex.EncodeToString(hasher.Sum(nil)) != sha256Hex {
		rpcutil.WriteError(w, erpwire.ErrNotFound)
		return
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		rpcutil.WriteError(w, erpwire.ErrNotFound)
		return
	}
	after, err := f.Stat()
	if err != nil || after.Size() != finfo.Size() || !after.ModTime().Equal(finfo.ModTime()) {
		rpcutil.WriteError(w, erpwire.ErrNotFound)
		return
	}

	writeDriveDownloadHeaders(w, fileName, contentType, sizeBytes)
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, io.LimitReader(f, sizeBytes))
}

type cappedWriter struct {
	w         io.Writer
	remaining int64
}

func (c *cappedWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > c.remaining {
		return 0, errDriveSizeExceeded
	}
	n, err := c.w.Write(p)
	c.remaining -= int64(n)
	return n, err
}

func writeDriveDownloadHeaders(w http.ResponseWriter, fileName, contentType string, sizeBytes int64) {
	wireType := contentType
	if contentType == "text/html" {
		wireType = "application/octet-stream"
	} else if strings.HasPrefix(contentType, "text/") {
		wireType += "; charset=utf-8"
	}
	w.Header().Set("Content-Type", wireType)
	w.Header().Set("Content-Disposition", attachmentDisposition(fileName))
	w.Header().Set("Content-Length", strconv.FormatInt(sizeBytes, 10))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Security-Policy", "sandbox")
}

// tryServeDriveFromCAS attempts to stream a verified drive file version from the actor's
// isolated org CAS repo. Returns (served=true, failedClosed=false) on success,
// (false, false) when the org has no CAS repo, CAS open/lookup errors, or no matching manifest
// (allowing clean legacy disk fallback), or (false, true) ONLY when a matching CAS manifest
// was opened and fails integrity/hash/size checks (fail closed).
func tryServeDriveFromCAS(ctx context.Context, w http.ResponseWriter, casRoot, orgID, fileID, versionID, fileName, contentType, sha256Hex string, sizeBytes int64) (served bool, failedClosed bool) {
	orgDir, err := cas.OrgRepoDir(casRoot, orgID)
	if err != nil {
		log.Printf("workspace drive: cas org dir fallback: %v", err)
		return false, false
	}
	if _, err := os.Stat(filepath.Join(orgDir, "index.db")); err != nil {
		if !os.IsNotExist(err) {
			log.Printf("workspace drive: cas stat fallback: %v", err)
		}
		return false, false
	}
	repo, err := cas.Open(orgDir)
	if err != nil {
		log.Printf("workspace drive: cas open fallback: %v", err)
		return false, false
	}
	defer func() { _ = repo.Close() }()

	candidates := []string{
		fmt.Sprintf("drive/%s/%s", fileID, versionID),
		fmt.Sprintf("drive/%s", versionID),
	}
	matchedName := ""
	for _, manifestName := range candidates {
		found, hasErr := repo.HasManifest(ctx, manifestName)
		if hasErr != nil {
			log.Printf("workspace drive: cas manifest lookup fallback: %v", hasErr)
			return false, false
		}
		if found {
			matchedName = manifestName
			break
		}
	}
	if matchedName == "" {
		return false, false
	}

	// Spool verified bytes inside a 0700 subdir under casRoot, never system /tmp.
	spoolDir := filepath.Join(filepath.Clean(casRoot), ".tmp")
	if err := os.MkdirAll(spoolDir, 0o700); err != nil {
		log.Printf("workspace drive: create cas spool dir: %v", err)
		return false, true
	}
	_ = os.Chmod(spoolDir, 0o700)
	tmpFile, err := os.CreateTemp(spoolDir, "obserp-drive-cas-*")
	if err != nil {
		log.Printf("workspace drive: create cas spool file: %v", err)
		return false, true
	}
	tmpPath := tmpFile.Name()
	defer func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
	}()

	hasher := sha256.New()
	cw := &cappedWriter{w: io.MultiWriter(tmpFile, hasher), remaining: sizeBytes}
	written, _, getErr := repo.GetToWriter(ctx, matchedName, 0, cw)
	if errors.Is(getErr, cas.ErrNotFound) {
		return false, false
	}
	if getErr != nil || written != sizeBytes || hex.EncodeToString(hasher.Sum(nil)) != sha256Hex {
		return false, true
	}
	if _, seekErr := tmpFile.Seek(0, io.SeekStart); seekErr != nil {
		return false, true
	}

	writeDriveDownloadHeaders(w, fileName, contentType, sizeBytes)
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, io.LimitReader(tmpFile, sizeBytes))
	return true, false
}

func isLowerUUID(s string) bool {
	return len(s) == 36 && strings.ToLower(s) == s && uuid.Validate(s) == nil
}

func isLowerHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func attachmentDisposition(name string) string {
	var clean strings.Builder
	for _, r := range strings.TrimSpace(name) {
		if r >= 0x20 && r != 0x7f {
			clean.WriteRune(r)
		}
	}
	raw := clean.String()
	var fallback strings.Builder
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == ' ' || r == '.' || r == '_' || r == '-' {
			fallback.WriteRune(r)
		} else {
			fallback.WriteByte('_')
		}
	}
	ascii := strings.TrimLeft(fallback.String(), ".")
	if fallback.Len() > len(ascii) {
		ascii = "_" + ascii
	}
	if strings.TrimSpace(ascii) == "" {
		ascii = "download"
	}
	if raw == "" {
		raw = ascii
	}
	var encoded strings.Builder
	for i := 0; i < len(raw); i++ {
		b := raw[i]
		if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '.' || b == '_' || b == '-' {
			encoded.WriteByte(b)
		} else {
			fmt.Fprintf(&encoded, "%%%02X", b)
		}
	}
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, ascii, encoded.String())
}
