package datafactory

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/cas"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

func TestSaveKnowledgeUploadFor_CASPerOrgIsolationAndPHIGate(t *testing.T) {
	ctx := context.Background()
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()

	casRoot := filepath.Join(safeTempDir(t), "cas")
	store.WithCASRoot(casRoot).WithCASWriter(cas.PutOrgBlob)

	orgA := "11111111-1111-4111-8111-111111111111"
	orgB := "22222222-2222-4222-8222-222222222222"

	// 1. PHI-containing upload rejected by phiguard MUST leave zero CAS files/dirs on disk.
	phiBody := "รายงานผู้ป่วย HN 651187 เลขบัตร 1100800123456 นัดตรวจซ้ำ"
	if _, _, _, err := store.SaveKnowledgeUploadFor(orgA, "u-1", "sop", "phi.txt", "", strings.NewReader(phiBody)); !errors.Is(err, phiguard.ErrBlocked) {
		t.Fatalf("expected phiguard.ErrBlocked for PHI upload, got %v", err)
	}
	if _, err := os.Stat(casRoot); !os.IsNotExist(err) {
		t.Fatalf("CAS root %s must not exist after rejected PHI upload (err=%v)", casRoot, err)
	}

	// 2. Empty orgID MUST NOT write anything to CAS.
	cleanPayload := bytes.Repeat([]byte("คู่มือมาตรฐานบัญชีภาษีมูลค่าเพิ่ม 7% สำหรับคลังสินค้า\n"), 400)
	if _, _, _, err := store.SaveKnowledgeUploadFor("", "u-anon", "sop", "anon.txt", "", bytes.NewReader(cleanPayload)); err != nil {
		t.Fatalf("SaveKnowledgeUploadFor empty org failed: %v", err)
	}
	if _, err := os.Stat(casRoot); !os.IsNotExist(err) {
		t.Fatalf("CAS root %s must not exist for empty orgID (err=%v)", casRoot, err)
	}

	// 3. Two distinct orgs uploading identical bytes MUST write into strictly isolated per-org CAS dirs.
	entryA, dupA, _, err := store.SaveKnowledgeUploadFor(orgA, "u-a", "sop", "vat.txt", "", bytes.NewReader(cleanPayload))
	if err != nil || dupA {
		t.Fatalf("orgA upload failed: dup=%v err=%v", dupA, err)
	}
	entryB, dupB, _, err := store.SaveKnowledgeUploadFor(orgB, "u-b", "sop", "vat.txt", "", bytes.NewReader(cleanPayload))
	if err != nil || dupB {
		t.Fatalf("orgB upload failed: dup=%v err=%v", dupB, err)
	}

	dirA, err := cas.OrgRepoDir(casRoot, orgA)
	if err != nil {
		t.Fatal(err)
	}
	dirB, err := cas.OrgRepoDir(casRoot, orgB)
	if err != nil {
		t.Fatal(err)
	}
	if dirA == dirB {
		t.Fatalf("orgA and orgB resolved to identical CAS dir %q", dirA)
	}

	// Verify both orgs have their own independent repo, chunks, and exact restored bytes.
	verifyOrgCAS := func(orgDir, entryID string, want []byte) cas.RepoStats {
		t.Helper()
		repo, err := cas.Open(orgDir)
		if err != nil {
			t.Fatalf("cas.Open(%q) failed: %v", orgDir, err)
		}
		defer repo.Close()
		var buf bytes.Buffer
		if _, _, err := repo.GetToWriter(ctx, "kb/"+entryID, 0, &buf); err != nil {
			t.Fatalf("GetToWriter(kb/%s) failed: %v", entryID, err)
		}
		if !bytes.Equal(buf.Bytes(), want) {
			t.Fatalf("restored bytes mismatch for %s: got %d want %d", entryID, buf.Len(), len(want))
		}
		st, err := repo.Stats(ctx)
		if err != nil {
			t.Fatalf("Stats failed: %v", err)
		}
		return st
	}

	stA := verifyOrgCAS(dirA, entryA.ID, cleanPayload)
	stB := verifyOrgCAS(dirB, entryB.ID, cleanPayload)
	if stA.Files != 1 || stB.Files != 1 || stA.UniqueChunks < 1 || stB.UniqueChunks < 1 {
		t.Fatalf("unexpected isolated stats: A=%+v B=%+v", stA, stB)
	}

	// Cross-org isolation: orgA's repo must NOT contain orgB's manifest, and deleting orgA leaves orgB readable.
	repoA, err := cas.Open(dirA)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := repoA.GetToWriter(ctx, "kb/"+entryB.ID, 0, &bytes.Buffer{}); !errors.Is(err, cas.ErrNotFound) {
		t.Fatalf("expected ErrNotFound reading orgB entry from orgA repo, got %v", err)
	}
	_ = repoA.Close()

	if err := os.RemoveAll(dirA); err != nil {
		t.Fatal(err)
	}
	verifyOrgCAS(dirB, entryB.ID, cleanPayload)

	// 4. Image with trailing PHI bytes after PNG IEND: only clean re-encoded still bytes may enter CAS!
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	smuggled := append(bytes.Clone(pngBuf.Bytes()), []byte("HN 651187 1100800123456")...)
	imgEntry, _, _, err := store.SaveKnowledgeUploadFor(orgB, "u-b", "sop", "diagram.png", "", bytes.NewReader(smuggled))
	if err != nil {
		t.Fatalf("clean PNG with stripped trailer failed: %v", err)
	}
	repoB, err := cas.Open(dirB)
	if err != nil {
		t.Fatal(err)
	}
	defer repoB.Close()
	var imgOut bytes.Buffer
	if _, _, err := repoB.GetToWriter(ctx, "kb/"+imgEntry.ID, 0, &imgOut); err != nil {
		t.Fatalf("GetToWriter image failed: %v", err)
	}
	if bytes.Contains(imgOut.Bytes(), []byte("651187")) || bytes.Contains(imgOut.Bytes(), []byte("1100800123456")) {
		t.Fatal("smuggled trailing PHI bytes leaked into CAS image copy")
	}
}

func makeMedicalScanPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, 256, 256))
	for y := range 256 {
		for x := range 256 {
			dx, dy := x-128, y-128
			var g uint8
			if r2 := dx*dx + dy*dy; r2 < 100*100 {
				g = uint8(60 + r2*140/(100*100) + (x^y)&15)
			} else {
				g = uint8(4 + (x*7+y*13)%6)
			}
			img.SetGray(x, y, color.Gray{Y: g})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if !phiguard.LooksMedicalScan(buf.Bytes()) {
		t.Fatal("test fixture must trigger phiguard.LooksMedicalScan")
	}
	return buf.Bytes()
}

func TestSaveKnowledgeUploadFor_MedicalScanBlockedAndPhysicalPurgeAndOrphanCleanup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	orgID := "11111111-1111-4111-8111-111111111111"

	// 1. Medical scan image MUST be blocked before writing to CAS or KnowledgeDir.
	t.Run("medical_scan_blocked_before_cas", func(t *testing.T) {
		store := NewStore(safeTempDir(t))
		defer func() { _ = store.Close() }()
		casRoot := filepath.Join(safeTempDir(t), "cas")
		store.WithCASRoot(casRoot).WithCASWriter(cas.PutOrgBlob).WithCASPurger(cas.PurgeOrgBlob)

		scanPNG := makeMedicalScanPNG(t)
		if _, _, _, err := store.SaveKnowledgeUploadFor(orgID, "u-1", "sop", "chest.png", "", bytes.NewReader(scanPNG)); !errors.Is(err, phiguard.ErrBlocked) {
			t.Fatalf("expected phiguard.ErrBlocked for medical scan image, got %v", err)
		}
		if _, err := os.Stat(casRoot); !os.IsNotExist(err) {
			t.Fatalf("CAS root %s must not exist after blocked medical scan (err=%v)", casRoot, err)
		}
		if _, err := os.Stat(filepath.Join(store.KnowledgeDir(), orgID, "sop", "chest.png")); !os.IsNotExist(err) {
			t.Fatalf("medical scan must not be written to KnowledgeDir (err=%v)", err)
		}
	})

	// 2. RemoveKnowledgeEntryForOrg AND replacement upload physically purge CAS blobs (solo & shared packs).
	t.Run("remove_and_replace_physical_purge", func(t *testing.T) {
		store := NewStore(safeTempDir(t))
		defer func() { _ = store.Close() }()
		casRoot := filepath.Join(safeTempDir(t), "cas")
		// Use uncompressed PutOrgBlob wrapper so raw unique markers would appear in .xorb if not purged.
		rawPut := func(ctx context.Context, root, oid, name string, data []byte) error {
			dir, err := cas.OrgRepoDir(root, oid)
			if err != nil {
				return err
			}
			if _, stErr := os.Stat(filepath.Join(dir, "index.db")); os.IsNotExist(stErr) {
				if err := cas.Init(dir); err != nil {
					return err
				}
			}
			repo, err := cas.Open(dir)
			if err != nil {
				return err
			}
			defer repo.Close()
			_, err = repo.PutReaderWithOptions(ctx, bytes.NewReader(data), name, cas.DefaultChunkConfig(), cas.PutOptions{CompressZstd: false})
			return err
		}
		store.WithCASRoot(casRoot).WithCASWriter(rawPut).WithCASPurger(cas.PurgeOrgBlob)

		sharedPrefix := bytes.Repeat([]byte("SHARED-POLICY-HEADER-SECTION-AAA\n"), 1800) // ~60 KiB
		v1Body := append(bytes.Clone(sharedPrefix), bytes.Repeat([]byte("OLD-VERSION-SECRET-V1-MARKER\n"), 2000)...)
		v2Body := append(bytes.Clone(sharedPrefix), bytes.Repeat([]byte("NEW-VERSION-CLEAN-V2-MARKER\n"), 2000)...)

		e1, _, _, err := store.SaveKnowledgeUploadFor(orgID, "u-1", "sop", "handbook.txt", "", bytes.NewReader(v1Body))
		if err != nil {
			t.Fatalf("upload v1: %v", err)
		}
		// Replace handbook.txt with v2Body -> old e1.ID MUST be physically purged while v2 survives!
		e2, _, _, err := store.SaveKnowledgeUploadFor(orgID, "u-1", "sop", "handbook.txt", "", bytes.NewReader(v2Body))
		if err != nil {
			t.Fatalf("upload v2 replacement: %v", err)
		}
		orgDir, err := cas.OrgRepoDir(casRoot, orgID)
		if err != nil {
			t.Fatal(err)
		}
		assertNoBytesInPacks := func(marker string) {
			t.Helper()
			packs, _ := filepath.Glob(filepath.Join(orgDir, "packs", "*.xorb"))
			for _, p := range packs {
				raw, rErr := os.ReadFile(p)
				if rErr != nil {
					t.Fatal(rErr)
				}
				if bytes.Contains(raw, []byte(marker)) {
					t.Fatalf("purged marker %q still present on disk in %s", marker, p)
				}
			}
		}
		assertNoBytesInPacks("OLD-VERSION-SECRET-V1-MARKER")

		repo, err := cas.Open(orgDir)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := repo.GetToWriter(ctx, "kb/"+e1.ID, 0, &bytes.Buffer{}); !errors.Is(err, cas.ErrNotFound) {
			t.Fatalf("replaced entry kb/%s still in CAS: %v", e1.ID, err)
		}
		var gotV2 bytes.Buffer
		if _, _, err := repo.GetToWriter(ctx, "kb/"+e2.ID, 0, &gotV2); err != nil || !bytes.Equal(gotV2.Bytes(), v2Body) {
			t.Fatalf("replacement entry kb/%s unreadable after purge: err=%v len=%d", e2.ID, err, gotV2.Len())
		}
		_ = repo.Close()

		// Now RemoveKnowledgeEntryForOrg deletes e2 -> solo pack must vanish completely.
		if _, ok, err := store.RemoveKnowledgeEntryForOrg(orgID, e2.ID, false); err != nil || !ok {
			t.Fatalf("RemoveKnowledgeEntryForOrg: ok=%v err=%v", ok, err)
		}
		assertNoBytesInPacks("NEW-VERSION-CLEAN-V2-MARKER")
		if packs, _ := filepath.Glob(filepath.Join(orgDir, "packs", "*.xorb")); len(packs) != 0 {
			t.Fatalf("expected 0 .xorb packs after removing last entry, got %v", packs)
		}
	})

	// 3. ForgetFile physically deletes kb/<entry.ID> from CAS too.
	t.Run("forget_file_purges_cas", func(t *testing.T) {
		tmp := safeTempDir(t)
		store := NewStore(filepath.Join(tmp, "df"))
		defer func() { _ = store.Close() }()
		casRoot := filepath.Join(tmp, "cas")
		store.WithCASRoot(casRoot).WithCASWriter(cas.PutOrgBlob).WithCASPurger(cas.PurgeOrgBlob)

		entry, _, _, err := store.SaveKnowledgeUploadFor(orgID, "u-1", "sop", "forgetme.md", "", strings.NewReader("# SOP\nคู่มือการจัดการคลังสินค้า 2026"))
		if err != nil {
			t.Fatalf("SaveKnowledgeUploadFor: %v", err)
		}
		confirmTestPipelineRoots(t, ctx, store, store.KnowledgeDir())
		if _, err := store.RunWorkflowPipeline(ctx, PipelineOptions{
			HomeDir: filepath.Join(tmp, "home"), Roots: []string{store.KnowledgeDir()}, IncludeDisk: true, MaxContentBytes: KnowledgeMaxContentBytes,
		}); err != nil {
			t.Fatalf("RunWorkflowPipeline: %v", err)
		}
		files, _, err := store.LearnedFiles(ctx, 10)
		if err != nil {
			t.Fatalf("LearnedFiles: %v", err)
		}
		target := byNameOf(files)["forgetme.md"]
		if target.ID == "" {
			t.Fatalf("forgetme.md not found in LearnedFiles: %+v", files)
		}
		if ok, err := store.ForgetFile(ctx, target.ID); err != nil || !ok {
			t.Fatalf("ForgetFile: ok=%v err=%v", ok, err)
		}
		orgDir, _ := cas.OrgRepoDir(casRoot, orgID)
		repo, err := cas.Open(orgDir)
		if err != nil {
			t.Fatal(err)
		}
		defer repo.Close()
		if _, _, err := repo.GetToWriter(ctx, "kb/"+entry.ID, 0, &bytes.Buffer{}); !errors.Is(err, cas.ErrNotFound) {
			t.Fatalf("expected kb/%s purged after ForgetFile, got %v", entry.ID, err)
		}
		if packs, _ := filepath.Glob(filepath.Join(orgDir, "packs", "*.xorb")); len(packs) != 0 {
			t.Fatalf("expected 0 .xorb packs after ForgetFile, got %v", packs)
		}
	})

	// 4. CAS write failure removes newly created file in KnowledgeDir (no orphan), never clobbers pre-existing file.
	t.Run("cas_write_failure_cleans_orphan_only", func(t *testing.T) {
		store := NewStore(safeTempDir(t))
		defer func() { _ = store.Close() }()
		casRoot := filepath.Join(safeTempDir(t), "cas")
		failErr := errors.New("simulated cas write failure")
		store.WithCASRoot(casRoot).WithCASWriter(func(ctx context.Context, root, oid, name string, data []byte) error {
			return failErr
		})

		if _, _, _, err := store.SaveKnowledgeUploadFor(orgID, "u-1", "sop", "orphan.txt", "", strings.NewReader("clean sop text")); !errors.Is(err, failErr) {
			t.Fatalf("expected simulated CAS error, got %v", err)
		}
		orphanPath := filepath.Join(store.KnowledgeDir(), orgID, "sop", "orphan.txt")
		if _, err := os.Stat(orphanPath); !os.IsNotExist(err) {
			t.Fatalf("orphan file %s must be removed when CAS write fails (err=%v)", orphanPath, err)
		}

		// Pre-existing file at dst must NOT be deleted when a subsequent replacement CAS write fails.
		store.WithCASWriter(cas.PutOrgBlob)
		if _, _, _, err := store.SaveKnowledgeUploadFor(orgID, "u-1", "sop", "keep.txt", "", strings.NewReader("initial clean sop v1")); err != nil {
			t.Fatalf("seed pre-existing keep.txt: %v", err)
		}
		store.WithCASWriter(func(ctx context.Context, root, oid, name string, data []byte) error {
			return failErr
		})
		if _, _, _, err := store.SaveKnowledgeUploadFor(orgID, "u-1", "sop", "keep.txt", "", strings.NewReader("updated clean sop v2")); !errors.Is(err, failErr) {
			t.Fatalf("expected simulated CAS error on replacement, got %v", err)
		}
		keepPath := filepath.Join(store.KnowledgeDir(), orgID, "sop", "keep.txt")
		if _, err := os.Stat(keepPath); err != nil {
			t.Fatalf("pre-existing file %s must not be deleted on failed replacement CAS write: %v", keepPath, err)
		}
	})
}
