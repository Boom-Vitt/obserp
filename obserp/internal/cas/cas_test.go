package cas

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/zeebo/blake3"
)

func deterministicBytes(seed uint64, n int) []byte {
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	buf := make([]byte, n)
	for i := 0; i < n; i += 8 {
		v := rng.Uint64()
		for j := 0; j < 8 && i+j < n; j++ {
			buf[i+j] = byte(v >> (8 * j))
		}
	}
	return buf
}

func initTestRepo(t *testing.T) (*Repo, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "repo")
	if err := Init(dir); err != nil {
		t.Fatalf("Init(%q) failed: %v", dir, err)
	}
	repo, err := Open(dir)
	if err != nil {
		t.Fatalf("Open(%q) failed: %v", dir, err)
	}
	t.Cleanup(func() {
		if err := repo.Close(); err != nil {
			t.Errorf("repo.Close() failed: %v", err)
		}
	})
	return repo, dir
}

func TestDriverIsTurso(t *testing.T) {
	repo, _ := initTestRepo(t)

	drvType := reflect.TypeOf(repo.db.Driver())
	if drvType.Kind() == reflect.Pointer {
		drvType = drvType.Elem()
	}
	pkgPath := drvType.PkgPath()

	if isMobileEmbed {
		if got := DriverName(); got != "sqlite3" {
			t.Fatalf("mobileembed DriverName() = %q, want sqlite3", got)
		}
		if !strings.Contains(pkgPath, "ncruces/go-sqlite3") {
			t.Fatalf("mobileembed sql.DB driver package = %q, want ncruces/go-sqlite3", pkgPath)
		}
		return
	}

	if got := DriverName(); got != "turso" {
		t.Fatalf("DriverName() = %q, want turso", got)
	}
	if !strings.Contains(pkgPath, "turso.tech/database/tursogo") {
		t.Fatalf("sql.DB driver package = %q, want turso.tech/database/tursogo", pkgPath)
	}
}

func TestRoundTripSmallLargeAndEmpty(t *testing.T) {
	repo, repoDir := initTestRepo(t)
	ctx := context.Background()

	cases := []struct {
		name string
		size int
		seed uint64
	}{
		{name: "empty.bin", size: 0, seed: 1},
		{name: "small.bin", size: 100, seed: 2},
		{name: "medium-512k.bin", size: 512 * 1024, seed: 3},
		{name: "large-3m.bin", size: 3 * 1024 * 1024, seed: 4},
	}

	tmpDir := t.TempDir()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := deterministicBytes(tc.seed, tc.size)
			wantHash := blake3.Sum256(data)

			srcPath := filepath.Join(tmpDir, "src-"+tc.name)
			if err := os.WriteFile(srcPath, data, 0o600); err != nil {
				t.Fatalf("write src: %v", err)
			}

			res, err := repo.Put(ctx, srcPath, tc.name, DefaultChunkConfig())
			if err != nil {
				t.Fatalf("Put(%q) failed: %v", tc.name, err)
			}
			if res.Version != 1 {
				t.Fatalf("Version = %d, want 1", res.Version)
			}
			if res.TotalBytes != int64(tc.size) {
				t.Fatalf("TotalBytes = %d, want %d", res.TotalBytes, tc.size)
			}
			if res.FileBlake3 != wantHash {
				t.Fatalf("FileBlake3 mismatch: got %x, want %x", res.FileBlake3, wantHash)
			}
			if tc.size == 0 && res.TotalChunks != 0 {
				t.Fatalf("empty file TotalChunks = %d, want 0", res.TotalChunks)
			}

			// Verify JSON manifest snapshot exists and matches.
			manifestPath := filepath.Join(repoDir, "manifests", safeManifestFilename(tc.name, res.Version))
			rawManifest, err := os.ReadFile(manifestPath)
			if err != nil {
				t.Fatalf("read JSON manifest %q: %v", manifestPath, err)
			}
			var mj ManifestJSON
			if err := json.Unmarshal(rawManifest, &mj); err != nil {
				t.Fatalf("unmarshal JSON manifest: %v", err)
			}
			if mj.Name != tc.name || mj.Version != 1 || mj.TotalBytes != int64(tc.size) || mj.FileBlake3 != hex.EncodeToString(wantHash[:]) {
				t.Fatalf("manifest JSON mismatch: %+v", mj)
			}

			dstPath := filepath.Join(tmpDir, "dst-"+tc.name)
			if err := repo.Get(ctx, tc.name, 0, dstPath); err != nil {
				t.Fatalf("Get(%q) failed: %v", tc.name, err)
			}
			got, err := os.ReadFile(dstPath)
			if err != nil {
				t.Fatalf("read dst: %v", err)
			}
			if !bytes.Equal(got, data) {
				t.Fatalf("reconstructed bytes differ for %s (got len %d, want len %d)", tc.name, len(got), len(data))
			}
			if gotHash := blake3.Sum256(got); gotHash != wantHash {
				t.Fatalf("reconstructed BLAKE3 mismatch")
			}
		})
	}
}

func TestFastCDCShiftResilientDedup(t *testing.T) {
	repo, _ := initTestRepo(t)
	ctx := context.Background()
	tmpDir := t.TempDir()

	base := deterministicBytes(42, 2*1024*1024)
	prefix := deterministicBytes(99, 1024)
	shifted := make([]byte, len(prefix)+len(base))
	copy(shifted, prefix)
	copy(shifted[len(prefix):], base)

	v1Path := filepath.Join(tmpDir, "v1.bin")
	v2Path := filepath.Join(tmpDir, "v2.bin")
	if err := os.WriteFile(v1Path, base, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(v2Path, shifted, 0o600); err != nil {
		t.Fatal(err)
	}

	r1, err := repo.Put(ctx, v1Path, "dataset.bin", DefaultChunkConfig())
	if err != nil {
		t.Fatalf("Put v1: %v", err)
	}
	if r1.NewChunks == 0 || r1.NewBytes != int64(len(base)) {
		t.Fatalf("unexpected v1 stats: %+v", r1)
	}

	r2, err := repo.Put(ctx, v2Path, "dataset.bin", DefaultChunkConfig())
	if err != nil {
		t.Fatalf("Put v2: %v", err)
	}
	if r2.Version != 2 {
		t.Fatalf("v2 Version = %d, want 2", r2.Version)
	}

	chunkReuse := float64(r2.DedupedChunks) / float64(r2.TotalChunks)
	byteReuse := float64(r2.DedupedBytes) / float64(r2.TotalBytes)
	if chunkReuse <= 0.85 || byteReuse <= 0.85 {
		t.Fatalf("FastCDC shift-resilient dedup too low: chunkReuse=%.2f%% (%d/%d), byteReuse=%.2f%% (%d/%d)",
			chunkReuse*100, r2.DedupedChunks, r2.TotalChunks, byteReuse*100, r2.DedupedBytes, r2.TotalBytes)
	}

	outV2 := filepath.Join(tmpDir, "out-v2.bin")
	if err := repo.Get(ctx, "dataset.bin", 2, outV2); err != nil {
		t.Fatalf("Get v2: %v", err)
	}
	got, err := os.ReadFile(outV2)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, shifted) {
		t.Fatal("v2 reconstruction mismatch")
	}
}

func TestIntraFileDedup(t *testing.T) {
	repo, _ := initTestRepo(t)
	ctx := context.Background()
	tmpDir := t.TempDir()

	block := deterministicBytes(777, 128*1024)
	const repeats = 16
	data := bytes.Repeat(block, repeats)

	src := filepath.Join(tmpDir, "repeat.bin")
	if err := os.WriteFile(src, data, 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := repo.Put(ctx, src, "repeat.bin", DefaultChunkConfig())
	if err != nil {
		t.Fatalf("Put repeat: %v", err)
	}
	if res.DedupedChunks == 0 {
		t.Fatalf("expected intra-file dedup, got 0 deduped chunks: %+v", res)
	}
	// Repeating 128 KiB x 16 = 2 MiB; new bytes should be well under 25% of total.
	if res.NewBytes >= res.TotalBytes/4 {
		t.Fatalf("expected NewBytes << TotalBytes, got NewBytes=%d TotalBytes=%d", res.NewBytes, res.TotalBytes)
	}

	dst := filepath.Join(tmpDir, "repeat-out.bin")
	if err := repo.Get(ctx, "repeat.bin", 0, dst); err != nil {
		t.Fatalf("Get repeat: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatal("intra-file dedup reconstruction mismatch")
	}
}

func TestMultiPackRollover(t *testing.T) {
	repo, repoDir := initTestRepo(t)
	ctx := context.Background()
	tmpDir := t.TempDir()

	// >18 MiB incompressible data must span >=2 .xorb packs, each payload <=16 MiB.
	const totalSize = 18*1024*1024 + 512*1024
	data := deterministicBytes(2026, totalSize)

	src := filepath.Join(tmpDir, "big.bin")
	if err := os.WriteFile(src, data, 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := repo.Put(ctx, src, "big.bin", DefaultChunkConfig())
	if err != nil {
		t.Fatalf("Put big: %v", err)
	}
	if res.PacksCreated < 2 {
		t.Fatalf("PacksCreated = %d, want >= 2", res.PacksCreated)
	}

	packFiles, err := filepath.Glob(filepath.Join(repoDir, "packs", "*.xorb"))
	if err != nil {
		t.Fatal(err)
	}
	if len(packFiles) < 2 {
		t.Fatalf("found %d .xorb files, want >= 2", len(packFiles))
	}

	for _, pf := range packFiles {
		f, err := os.Open(pf)
		if err != nil {
			t.Fatalf("open pack %s: %v", pf, err)
		}
		var hdr [XorbHeaderSize]byte
		if _, err := f.ReadAt(hdr[:], 0); err != nil {
			f.Close()
			t.Fatalf("read header %s: %v", pf, err)
		}
		footerOffset := binary.LittleEndian.Uint64(hdr[16:24])
		payloadBytes := footerOffset - XorbHeaderSize
		f.Close()
		if payloadBytes == 0 || payloadBytes > MaxPackPayload {
			t.Fatalf("pack %s payloadBytes = %d, want in (0, %d]", pf, payloadBytes, MaxPackPayload)
		}
	}

	dst := filepath.Join(tmpDir, "big-out.bin")
	if err := repo.Get(ctx, "big.bin", 0, dst); err != nil {
		t.Fatalf("Get big: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatal("multi-pack reconstruction mismatch")
	}
}

func TestCorruptionDetection(t *testing.T) {
	ctx := context.Background()

	t.Run("payload_bitflip", func(t *testing.T) {
		repo, repoDir := initTestRepo(t)
		tmpDir := t.TempDir()
		src := filepath.Join(tmpDir, "data.bin")
		if err := os.WriteFile(src, deterministicBytes(101, 256*1024), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := repo.Put(ctx, src, "corrupt-payload.bin", DefaultChunkConfig()); err != nil {
			t.Fatal(err)
		}

		packFiles, _ := filepath.Glob(filepath.Join(repoDir, "packs", "*.xorb"))
		if len(packFiles) != 1 {
			t.Fatalf("expected 1 pack, got %d", len(packFiles))
		}
		raw, err := os.ReadFile(packFiles[0])
		if err != nil {
			t.Fatal(err)
		}
		raw[XorbHeaderSize+10] ^= 0x01 // Flip 1 bit inside first chunk payload.
		if err := os.WriteFile(packFiles[0], raw, 0o600); err != nil {
			t.Fatal(err)
		}

		outPath := filepath.Join(tmpDir, "out.bin")
		err = repo.Get(ctx, "corrupt-payload.bin", 0, outPath)
		if err == nil {
			t.Fatal("expected Get to fail on corrupted chunk payload, got nil")
		}
		if _, statErr := os.Stat(outPath); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("expected no partial output file after failed Get, statErr=%v", statErr)
		}
	})

	t.Run("header_bitflip", func(t *testing.T) {
		repo, repoDir := initTestRepo(t)
		tmpDir := t.TempDir()
		src := filepath.Join(tmpDir, "data.bin")
		if err := os.WriteFile(src, deterministicBytes(102, 128*1024), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := repo.Put(ctx, src, "corrupt-header.bin", DefaultChunkConfig()); err != nil {
			t.Fatal(err)
		}

		packFiles, _ := filepath.Glob(filepath.Join(repoDir, "packs", "*.xorb"))
		if len(packFiles) != 1 {
			t.Fatalf("expected 1 pack, got %d", len(packFiles))
		}
		raw, err := os.ReadFile(packFiles[0])
		if err != nil {
			t.Fatal(err)
		}
		raw[12] ^= 0x01 // Flip 1 bit in chunk_count header field (breaks CRC32C).
		if err := os.WriteFile(packFiles[0], raw, 0o600); err != nil {
			t.Fatal(err)
		}

		outPath := filepath.Join(tmpDir, "out.bin")
		err = repo.Get(ctx, "corrupt-header.bin", 0, outPath)
		if err == nil {
			t.Fatal("expected Get to fail on corrupted header, got nil")
		}
		if _, statErr := os.Stat(outPath); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("expected no partial output file after failed Get, statErr=%v", statErr)
		}
	})

	t.Run("truncated_pack_and_readchunk_direct", func(t *testing.T) {
		repo, repoDir := initTestRepo(t)
		tmpDir := t.TempDir()
		src := filepath.Join(tmpDir, "data.bin")
		if err := os.WriteFile(src, deterministicBytes(103, 128*1024), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := repo.Put(ctx, src, "trunc.bin", DefaultChunkConfig()); err != nil {
			t.Fatal(err)
		}

		rec, err := loadManifest(ctx, repo.db, "trunc.bin", 1)
		if err != nil || len(rec.Chunks) == 0 {
			t.Fatalf("loadManifest failed: rec=%v err=%v", rec, err)
		}
		c0 := rec.Chunks[0]
		got, err := ReadChunk(repoDir, c0.PackID, c0.Offset, c0.StoredLen, c0.Hash)
		if err != nil || len(got) != int(c0.StoredLen) {
			t.Fatalf("ReadChunk valid chunk failed: len=%d err=%v", len(got), err)
		}

		// Truncate pack file by 16 bytes -> ReadChunk & Get must fail explicitly.
		packPath := filepath.Join(repoDir, "packs", c0.PackID+".xorb")
		info, err := os.Stat(packPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(packPath, info.Size()-16); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadChunk(repoDir, c0.PackID, c0.Offset, c0.StoredLen, c0.Hash); err == nil {
			t.Fatal("expected ReadChunk to fail on truncated pack")
		}
		outPath := filepath.Join(tmpDir, "trunc-out.bin")
		if err := repo.Get(ctx, "trunc.bin", 0, outPath); err == nil {
			t.Fatal("expected Get to fail on truncated pack")
		}
		if _, statErr := os.Stat(outPath); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("expected no partial output file after truncated Get, statErr=%v", statErr)
		}
	})
}

func TestVersioningAndPathValidation(t *testing.T) {
	repo, _ := initTestRepo(t)
	ctx := context.Background()
	tmpDir := t.TempDir()

	v1Data := deterministicBytes(501, 100*1024)
	v2Data := deterministicBytes(502, 150*1024)
	p1 := filepath.Join(tmpDir, "v1")
	p2 := filepath.Join(tmpDir, "v2")
	if err := os.WriteFile(p1, v1Data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p2, v2Data, 0o600); err != nil {
		t.Fatal(err)
	}

	r1, err := repo.Put(ctx, p1, "models/weights.bin", DefaultChunkConfig())
	if err != nil || r1.Version != 1 {
		t.Fatalf("Put v1: res=%+v err=%v", r1, err)
	}
	r2, err := repo.Put(ctx, p2, "models/weights.bin", DefaultChunkConfig())
	if err != nil || r2.Version != 2 {
		t.Fatalf("Put v2: res=%+v err=%v", r2, err)
	}

	outLatest := filepath.Join(tmpDir, "out-latest")
	if err := repo.Get(ctx, "models/weights.bin", 0, outLatest); err != nil {
		t.Fatalf("Get latest: %v", err)
	}
	gotLatest, _ := os.ReadFile(outLatest)
	if !bytes.Equal(gotLatest, v2Data) {
		t.Fatal("Get latest did not return v2")
	}

	outV1 := filepath.Join(tmpDir, "out-v1")
	if err := repo.Get(ctx, "models/weights.bin", 1, outV1); err != nil {
		t.Fatalf("Get v1: %v", err)
	}
	gotV1, _ := os.ReadFile(outV1)
	if !bytes.Equal(gotV1, v1Data) {
		t.Fatal("Get version 1 did not return v1")
	}

	badNames := []string{
		"",
		"../evil",
		"a/../b",
		"/etc/passwd",
		`dir\file`,
		"bad\x00null",
		"bad\nnewline",
		"trailing/",
	}
	for _, bad := range badNames {
		if _, err := repo.Put(ctx, p1, bad, DefaultChunkConfig()); err == nil {
			t.Errorf("Put(%q) should have been rejected", bad)
		}
		if err := repo.Get(ctx, bad, 0, filepath.Join(tmpDir, "bad-out")); err == nil {
			t.Errorf("Get(%q) should have been rejected", bad)
		}
	}
}

func TestConcurrentPuts(t *testing.T) {
	repo, _ := initTestRepo(t)
	ctx := context.Background()
	tmpDir := t.TempDir()

	const workers = 8
	files := make([]string, workers)
	payloads := make([][]byte, workers)
	// Shared prefix spans multiple FastCDC chunks so concurrent puts exercise DB dedup too.
	sharedPrefix := deterministicBytes(808, 384*1024)

	for i := 0; i < workers; i++ {
		tail := deterministicBytes(uint64(900+i), 64*1024)
		buf := append(append([]byte(nil), sharedPrefix...), tail...)
		payloads[i] = buf
		p := filepath.Join(tmpDir, fmt.Sprintf("w-%d.bin", i))
		if err := os.WriteFile(p, buf, 0o600); err != nil {
			t.Fatal(err)
		}
		files[i] = p
	}

	var wg sync.WaitGroup
	errs := make(chan error, workers)
	versions := make(chan int64, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			res, err := repo.Put(ctx, files[idx], "concurrent.bin", DefaultChunkConfig())
			if err != nil {
				errs <- err
				return
			}
			versions <- res.Version
		}(i)
	}
	wg.Wait()
	close(errs)
	close(versions)

	for err := range errs {
		t.Fatalf("concurrent Put failed: %v", err)
	}

	seen := make(map[int64]bool, workers)
	for v := range versions {
		seen[v] = true
	}
	for v := int64(1); v <= workers; v++ {
		if !seen[v] {
			t.Fatalf("missing sequential version %d in concurrent puts: %v", v, seen)
		}
	}

	st, err := repo.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if st.Files != workers || st.UniqueNames != 1 {
		t.Fatalf("unexpected stats after concurrent puts: %+v", st)
	}
	if st.LogicalBytes != int64(workers*(384+64)*1024) {
		t.Fatalf("LogicalBytes = %d, want %d", st.LogicalBytes, workers*(384+64)*1024)
	}
	if st.DedupRatio <= 1.0 {
		t.Fatalf("expected DedupRatio > 1.0 with shared prefix, got %.2f", st.DedupRatio)
	}
}
