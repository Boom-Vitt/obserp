package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/cas"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

func TestDriveDualReadCASAndLegacyFallback(t *testing.T) {
	now := time.Date(2026, 12, 15, 3, 0, 0, 0, time.UTC)
	orgA := "11111111-1111-4111-8111-111111111111"
	orgB := "22222222-2222-4222-8222-222222222222"

	casFileID := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	casVerID := "11111111-aaaa-4aaa-8aaa-111111111111"

	legacyFileID := "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	legacyVerID := "22222222-bbbb-4bbb-8bbb-222222222222"

	badHashFileID := "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
	badHashVerID := "33333333-cccc-4ccc-8ccc-333333333333"

	filesRoot := t.TempDir()
	casRoot := t.TempDir()

	// 0. StoreDriveVersionCAS must refuse PHI payloads before creating any CAS repo/chunks.
	if _, err := StoreDriveVersionCAS(casRoot, orgA, casFileID, casVerID, strings.NewReader("ผู้ป่วย HN 651187 เลขบัตร 1100800123456"), true); !errors.Is(err, phiguard.ErrBlocked) {
		t.Fatalf("expected phiguard.ErrBlocked from StoreDriveVersionCAS, got %v", err)
	}
	if entries, _ := os.ReadDir(casRoot); len(entries) != 0 {
		t.Fatalf("CAS root must stay empty after PHI rejection, found %d entries", len(entries))
	}

	// 1. Store CAS-only file (NOT on legacy disk at all!).
	casPayload := bytes.Repeat([]byte("%PDF-1.4\n% obserp clean invoice document line\n"), 500)
	casRes, err := StoreDriveVersionCAS(casRoot, orgA, casFileID, casVerID, bytes.NewReader(casPayload), true)
	if err != nil {
		t.Fatalf("StoreDriveVersionCAS failed: %v", err)
	}
	if casRes.SizeBytes != int64(len(casPayload)) {
		t.Fatalf("SizeBytes = %d, want %d", casRes.SizeBytes, len(casPayload))
	}

	// 2. Store legacy-only file on disk (NOT in CAS!).
	legacyPayload := []byte("legacy plain text attachment from disk")
	legacySum := sha256.Sum256(legacyPayload)
	if err := os.WriteFile(filepath.Join(filesRoot, legacyVerID), legacyPayload, 0o600); err != nil {
		t.Fatal(err)
	}

	// 3. Store CAS file whose PG metadata has a mismatched SHA-256.
	badHashPayload := []byte("clean text with wrong db sha256")
	badRes, err := StoreDriveVersionCAS(casRoot, orgA, badHashFileID, badHashVerID, bytes.NewReader(badHashPayload), false)
	if err != nil {
		t.Fatalf("StoreDriveVersionCAS badHash failed: %v", err)
	}

	store := &stubWorkspaceStore{
		rows: map[string][]erpwire.Row{
			"drive_files": {
				{"id": casFileID, "org_id": orgA, "name": "cas-invoice.pdf", "trashed_at": nil},
				{"id": legacyFileID, "org_id": orgA, "name": "legacy-note.txt", "trashed_at": nil},
				{"id": badHashFileID, "org_id": orgA, "name": "bad-hash.txt", "trashed_at": nil},
			},
			"drive_file_versions": {
				{"id": casVerID, "org_id": orgA, "file_id": casFileID, "version": int64(1), "size_bytes": casRes.SizeBytes, "content_type": "application/pdf", "sha256": casRes.SHA256},
				{"id": legacyVerID, "org_id": orgA, "file_id": legacyFileID, "version": int64(1), "size_bytes": int64(len(legacyPayload)), "content_type": "text/plain", "sha256": hex.EncodeToString(legacySum[:])},
				{"id": badHashVerID, "org_id": orgA, "file_id": badHashFileID, "version": int64(1), "size_bytes": badRes.SizeBytes, "content_type": "text/plain", "sha256": strings.Repeat("0", 64)},
			},
		},
	}

	actorA := makeDriveActor(t, now, orgA, []string{"drive:access"})
	actorB := makeDriveActor(t, now, orgB, []string{"drive:access"})
	newH := func(a erpwire.Actor) *Handler {
		return NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
			return r.Context(), a, nil
		}, func() time.Time { return now }).WithFilesRoot(filesRoot).WithCASRoot(casRoot)
	}
	hA := newH(actorA)
	hB := newH(actorB)

	// (a) Serves verified bytes from org's CAS repo when present.
	rec := httptest.NewRecorder()
	hA.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v2/workspace/drive/"+casFileID, nil))
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), casPayload) {
		t.Fatalf("CAS download failed: code=%d len=%d want=%d body=%q", rec.Code, rec.Body.Len(), len(casPayload), rec.Body.String()[:min(len(rec.Body.String()), 120)])
	}
	if rec.Header().Get("Content-Type") != "application/pdf" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("unexpected CAS download headers: %v", rec.Header())
	}

	// (b) Falls back seamlessly to legacy disk file when no CAS entry exists.
	legRec := httptest.NewRecorder()
	hA.ServeHTTP(legRec, httptest.NewRequest(http.MethodGet, "/api/v2/workspace/drive/"+legacyFileID, nil))
	if legRec.Code != http.StatusOK || !bytes.Equal(legRec.Body.Bytes(), legacyPayload) {
		t.Fatalf("legacy fallback failed: code=%d body=%q", legRec.Code, legRec.Body.String())
	}

	// (c1) Rejects cross-org access.
	crossRec := httptest.NewRecorder()
	hB.ServeHTTP(crossRec, httptest.NewRequest(http.MethodGet, "/api/v2/workspace/drive/"+casFileID, nil))
	if crossRec.Code != http.StatusNotFound {
		t.Fatalf("cross-org download = %d, want 404", crossRec.Code)
	}

	// (c2) Rejects PG sha256 mismatch even when CAS BLAKE3 is valid.
	badHashRec := httptest.NewRecorder()
	hA.ServeHTTP(badHashRec, httptest.NewRequest(http.MethodGet, "/api/v2/workspace/drive/"+badHashFileID, nil))
	if badHashRec.Code != http.StatusNotFound {
		t.Fatalf("sha256 mismatch download = %d, want 404", badHashRec.Code)
	}

	// (c3) Rejects corrupt CAS chunk — even if a legacy disk copy also exists (must fail closed!).
	if err := os.WriteFile(filepath.Join(filesRoot, casVerID), casPayload, 0o600); err != nil {
		t.Fatal(err)
	}
	orgDirA, err := cas.OrgRepoDir(casRoot, orgA)
	if err != nil {
		t.Fatal(err)
	}
	packs, err := filepath.Glob(filepath.Join(orgDirA, "packs", "*.xorb"))
	if err != nil || len(packs) == 0 {
		t.Fatalf("expected .xorb packs in %s", orgDirA)
	}
	for _, p := range packs {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if len(b) > cas.XorbHeaderSize+8 {
			b[cas.XorbHeaderSize+4] ^= 0xff
			if err := os.WriteFile(p, b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	corruptRec := httptest.NewRecorder()
	hA.ServeHTTP(corruptRec, httptest.NewRequest(http.MethodGet, "/api/v2/workspace/drive/"+casFileID, nil))
	if corruptRec.Code != http.StatusNotFound {
		t.Fatalf("corrupt CAS chunk download = %d, want 404 (fail closed, no silent fallback)", corruptRec.Code)
	}
}

func TestDriveDualRead_FallbackOnMissingOrCorruptIndexAndSpoolUnderDataDir(t *testing.T) {
	now := time.Date(2026, 12, 15, 3, 30, 0, 0, time.UTC)
	orgNoCAS := "33333333-3333-4333-8333-333333333333"
	orgCorruptDB := "44444444-4444-4444-8444-444444444444"
	orgSpool := "55555555-5555-4555-8555-555555555555"

	fileNoCAS := "dddddddd-dddd-4ddd-8ddd-dddddddddddd"
	verNoCAS := "44444444-dddd-4ddd-8ddd-444444444444"
	fileCorrupt := "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee"
	verCorrupt := "55555555-eeee-4eee-8eee-555555555555"
	fileSpool := "ffffffff-ffff-4fff-8fff-ffffffffffff"
	verSpool := "66666666-ffff-4fff-8fff-666666666666"

	filesRoot := t.TempDir()
	casRoot := t.TempDir()

	// Legacy files on disk for orgNoCAS and orgCorruptDB.
	payloadNoCAS := []byte("legacy file for org with no CAS repo")
	sumNoCAS := sha256.Sum256(payloadNoCAS)
	if err := os.WriteFile(filepath.Join(filesRoot, verNoCAS), payloadNoCAS, 0o600); err != nil {
		t.Fatal(err)
	}
	payloadCorrupt := []byte("legacy file for org with corrupt index.db")
	sumCorrupt := sha256.Sum256(payloadCorrupt)
	if err := os.WriteFile(filepath.Join(filesRoot, verCorrupt), payloadCorrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	// Create a corrupt (non-SQLite garbage) index.db for orgCorruptDB.
	corruptOrgDir, err := cas.OrgRepoDir(casRoot, orgCorruptDB)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(corruptOrgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(corruptOrgDir, "index.db"), []byte("NOT A VALID SQLITE DATABASE!!!"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Clean CAS file for orgSpool to verify temp spool location.
	payloadSpool := bytes.Repeat([]byte("verified cas drive spool line\n"), 200)
	spoolRes, err := StoreDriveVersionCAS(casRoot, orgSpool, fileSpool, verSpool, bytes.NewReader(payloadSpool), true)
	if err != nil {
		t.Fatalf("StoreDriveVersionCAS spool: %v", err)
	}

	store := &stubWorkspaceStore{
		rows: map[string][]erpwire.Row{
			"drive_files": {
				{"id": fileNoCAS, "org_id": orgNoCAS, "name": "nocas.txt", "trashed_at": nil},
				{"id": fileCorrupt, "org_id": orgCorruptDB, "name": "corruptdb.txt", "trashed_at": nil},
				{"id": fileSpool, "org_id": orgSpool, "name": "spool.txt", "trashed_at": nil},
			},
			"drive_file_versions": {
				{"id": verNoCAS, "org_id": orgNoCAS, "file_id": fileNoCAS, "version": int64(1), "size_bytes": int64(len(payloadNoCAS)), "content_type": "text/plain", "sha256": hex.EncodeToString(sumNoCAS[:])},
				{"id": verCorrupt, "org_id": orgCorruptDB, "file_id": fileCorrupt, "version": int64(1), "size_bytes": int64(len(payloadCorrupt)), "content_type": "text/plain", "sha256": hex.EncodeToString(sumCorrupt[:])},
				{"id": verSpool, "org_id": orgSpool, "file_id": fileSpool, "version": int64(1), "size_bytes": spoolRes.SizeBytes, "content_type": "text/plain", "sha256": spoolRes.SHA256},
			},
		},
	}
	makeH := func(orgID string) *Handler {
		actor := makeDriveActor(t, now, orgID, []string{"drive:access"})
		return NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
			return r.Context(), actor, nil
		}, func() time.Time { return now }).WithFilesRoot(filesRoot).WithCASRoot(casRoot)
	}

	// (a) Org with NO CAS repo falls back cleanly to legacy filesRoot.
	recA := httptest.NewRecorder()
	makeH(orgNoCAS).ServeHTTP(recA, httptest.NewRequest(http.MethodGet, "/api/v2/workspace/drive/"+fileNoCAS, nil))
	if recA.Code != http.StatusOK || !bytes.Equal(recA.Body.Bytes(), payloadNoCAS) {
		t.Fatalf("org with no CAS repo fallback failed: code=%d body=%q", recA.Code, recA.Body.String())
	}

	// (b) Org with corrupt/unreadable CAS index.db STILL serves legacy filesRoot!
	recB := httptest.NewRecorder()
	makeH(orgCorruptDB).ServeHTTP(recB, httptest.NewRequest(http.MethodGet, "/api/v2/workspace/drive/"+fileCorrupt, nil))
	if recB.Code != http.StatusOK || !bytes.Equal(recB.Body.Bytes(), payloadCorrupt) {
		t.Fatalf("org with corrupt index.db fallback failed: code=%d body=%q", recB.Code, recB.Body.String())
	}

	// (c) Temp spool MUST use <casRoot>/.tmp (0700), NEVER os.TempDir().
	// Point TMPDIR at a non-existent path so any call to os.CreateTemp("", ...) fails immediately!
	forbiddenTmp := filepath.Join(t.TempDir(), "must-never-be-created")
	t.Setenv("TMPDIR", forbiddenTmp)
	recC := httptest.NewRecorder()
	makeH(orgSpool).ServeHTTP(recC, httptest.NewRequest(http.MethodGet, "/api/v2/workspace/drive/"+fileSpool, nil))
	if recC.Code != http.StatusOK || !bytes.Equal(recC.Body.Bytes(), payloadSpool) {
		t.Fatalf("CAS download with unreachable TMPDIR failed (must spool under casRoot/.tmp): code=%d", recC.Code)
	}
	if _, err := os.Stat(forbiddenTmp); !os.IsNotExist(err) {
		t.Fatalf("forbidden TMPDIR was touched: err=%v", err)
	}
	spoolDir := filepath.Join(casRoot, ".tmp")
	info, err := os.Stat(spoolDir)
	if err != nil {
		t.Fatalf("expected spool dir %s to exist: %v", spoolDir, err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Fatalf("spool dir perm = %o, want 0700", perm)
	}
	if leftovers, _ := os.ReadDir(spoolDir); len(leftovers) != 0 {
		t.Fatalf("spool dir must have no leftover temp files, found %d", len(leftovers))
	}
}

func TestStoreDriveVersionCAS_BinaryAndImagePHIGates(t *testing.T) {
	casRoot := t.TempDir()
	orgID := "11111111-1111-4111-8111-111111111111"
	fileID := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"

	// 1. Clean colorful PNG image (binary non-UTF8 bytes!) MUST be accepted.
	colorImg := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := range 64 {
		for x := range 64 {
			colorImg.Set(x, y, color.RGBA{uint8(x * 4), uint8(y * 4), 200, 255})
		}
	}
	var cleanPNG bytes.Buffer
	if err := png.Encode(&cleanPNG, colorImg); err != nil {
		t.Fatal(err)
	}
	if _, err := StoreDriveVersionCAS(casRoot, orgID, fileID, "11111111-1111-4111-8111-111111111111", bytes.NewReader(cleanPNG.Bytes()), true); err != nil {
		t.Fatalf("clean PNG binary upload failed: %v", err)
	}

	// 2. Medical scan PNG image MUST be blocked by LooksMedicalScan.
	scanImg := image.NewGray(image.Rect(0, 0, 256, 256))
	for y := range 256 {
		for x := range 256 {
			dx, dy := x-128, y-128
			var g uint8
			if r2 := dx*dx + dy*dy; r2 < 100*100 {
				g = uint8(60 + r2*140/(100*100) + (x^y)&15)
			} else {
				g = uint8(4 + (x*7+y*13)%6)
			}
			scanImg.SetGray(x, y, color.Gray{Y: g})
		}
	}
	var scanPNG bytes.Buffer
	if err := png.Encode(&scanPNG, scanImg); err != nil {
		t.Fatal(err)
	}
	if _, err := StoreDriveVersionCAS(casRoot, orgID, fileID, "22222222-2222-4222-8222-222222222222", bytes.NewReader(scanPNG.Bytes()), true); !errors.Is(err, phiguard.ErrBlocked) {
		t.Fatalf("expected phiguard.ErrBlocked for medical scan PNG, got %v", err)
	}

	// 3. Binary payload with non-UTF8 bytes and NO PHI MUST succeed; binary payload containing embedded PHI MUST be blocked.
	cleanBin := append([]byte{0x25, 0x50, 0x44, 0x46, 0x2d, 0x31, 0x2e, 0x34, 0x0a, 0x00, 0xff, 0xfe, 0x80, 0x90}, []byte("Invoice Total 1250.00 THB\n")...)
	if _, err := StoreDriveVersionCAS(casRoot, orgID, fileID, "33333333-3333-4333-8333-333333333333", bytes.NewReader(cleanBin), true); err != nil {
		t.Fatalf("clean binary payload failed: %v", err)
	}
	phiBin := append([]byte{0x00, 0xff, 0xfe, 0x80, 0x90}, []byte("ผู้ป่วย HN 651187 เลขบัตร 1100800123456\n")...)
	if _, err := StoreDriveVersionCAS(casRoot, orgID, fileID, "44444444-4444-4444-8444-444444444444", bytes.NewReader(phiBin), true); !errors.Is(err, phiguard.ErrBlocked) {
		t.Fatalf("expected phiguard.ErrBlocked for binary payload with embedded PHI, got %v", err)
	}
}

func TestDriveHoldsAClaimFormPDF(t *testing.T) {
	t.Parallel()
	const form = "(Insured: Somchai Test) Tj\n(Diagnosis: J18.9 Pneumonia) Tj\n"
	for name, payload := range map[string]string{
		"plain PDF":  "%PDF-1.4\n" + form + "%%EOF\n",
		"binary PDF": "%PDF-1.4\n%\xe2\xe3\xcf\xd3\x00\n" + form + "%%EOF\n",
		"plain text": "Insured: Somchai Test\nDiagnosis: J18.9 Pneumonia\n",
	} {
		if err := screenDriveCASPayload([]byte(payload)); !errors.Is(err, phiguard.ErrBlocked) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := screenDriveCASPayload([]byte("%PDF-1.4\n%\xe2\xe3\xcf\xd3\x00\n(Invoice 128.50) Tj\n%%EOF\n")); err != nil {
		t.Errorf("an invoice: %v", err)
	}
	if err := screenDriveCASPayload([]byte("Invoice 128.50\nClaims: attach the form and the doctor's certificate\n")); err != nil {
		t.Errorf("a text note: %v", err)
	}
}
