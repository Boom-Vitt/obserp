package cas

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/zeebo/blake3"
)

func TestZstdRoundTripAndCompressionSavings(t *testing.T) {
	repo, repoDir := initTestRepo(t)
	ctx := context.Background()

	// Highly compressible payload (512 KiB structured repetitive JSON-like text) + mixed raw file.
	compressible := bytes.Repeat([]byte(`{"org":"siam-trading","sku":"SKU-001","desc":"Thai ERP invoice line item","qty":10}`+"\n"), 6400)
	rawPayload := deterministicBytes(42, 128*1024)

	tmpDir := t.TempDir()
	compSrc := filepath.Join(tmpDir, "comp.jsonl")
	rawSrc := filepath.Join(tmpDir, "raw.bin")
	if err := os.WriteFile(compSrc, compressible, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rawSrc, rawPayload, 0o600); err != nil {
		t.Fatal(err)
	}

	resZ, err := repo.PutWithOptions(ctx, compSrc, "logs/comp.jsonl", DefaultChunkConfig(), PutOptions{CompressZstd: true})
	if err != nil {
		t.Fatalf("PutWithOptions(zstd) failed: %v", err)
	}
	if resZ.FileBlake3 != blake3.Sum256(compressible) {
		t.Fatalf("FileBlake3 mismatch for zstd put")
	}

	stAfterZ, err := repo.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stAfterZ.StoredBytes >= stAfterZ.LogicalBytes/5 {
		t.Fatalf("expected strong zstd savings: stored=%d logical=%d", stAfterZ.StoredBytes, stAfterZ.LogicalBytes)
	}

	// Verify header flags bit0 (0x0001) on the created .xorb pack.
	packs, err := filepath.Glob(filepath.Join(repoDir, "packs", "*.xorb"))
	if err != nil || len(packs) == 0 {
		t.Fatalf("expected at least one .xorb pack, got %d (err=%v)", len(packs), err)
	}
	hdrBytes, err := os.ReadFile(packs[0])
	if err != nil {
		t.Fatal(err)
	}
	if gotFlags := binary.LittleEndian.Uint16(hdrBytes[10:12]); gotFlags != xorbFlagZstd {
		t.Fatalf("pack flags = 0x%04x, want 0x%04x", gotFlags, xorbFlagZstd)
	}

	// Store a second raw (uncompressed) file in the same repo to verify mixed raw+zstd coexistence.
	if _, err := repo.Put(ctx, rawSrc, "blobs/raw.bin", DefaultChunkConfig()); err != nil {
		t.Fatalf("Put(raw) failed: %v", err)
	}

	// Verify Get + GetToWriter on both files.
	outComp := filepath.Join(tmpDir, "out-comp.jsonl")
	if err := repo.Get(ctx, "logs/comp.jsonl", 0, outComp); err != nil {
		t.Fatalf("Get(zstd) failed: %v", err)
	}
	gotComp, err := os.ReadFile(outComp)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotComp, compressible) {
		t.Fatalf("zstd Get payload mismatch: got %d bytes, want %d bytes", len(gotComp), len(compressible))
	}

	var buf bytes.Buffer
	n, gotHash, err := repo.GetToWriter(ctx, "logs/comp.jsonl", 0, &buf)
	if err != nil {
		t.Fatalf("GetToWriter(zstd) failed: %v", err)
	}
	if n != int64(len(compressible)) || gotHash != blake3.Sum256(compressible) || !bytes.Equal(buf.Bytes(), compressible) {
		t.Fatalf("GetToWriter(zstd) mismatch: n=%d hash=%x", n, gotHash)
	}

	outRaw := filepath.Join(tmpDir, "out-raw.bin")
	if err := repo.Get(ctx, "blobs/raw.bin", 0, outRaw); err != nil {
		t.Fatalf("Get(raw) failed: %v", err)
	}
	gotRaw, err := os.ReadFile(outRaw)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotRaw, rawPayload) {
		t.Fatalf("raw Get payload mismatch")
	}
}

func TestZstdCorruptAndDecompressionBombRejected(t *testing.T) {
	repo, repoDir := initTestRepo(t)
	ctx := context.Background()

	// 1. Corrupt zstd payload inside a real pack must be rejected.
	payload := bytes.Repeat([]byte("obserp-cas-zstd-integrity-check-line\n"), 2000)
	src := filepath.Join(t.TempDir(), "clean.txt")
	if err := os.WriteFile(src, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.PutWithOptions(ctx, src, "clean.txt", DefaultChunkConfig(), PutOptions{CompressZstd: true}); err != nil {
		t.Fatal(err)
	}
	rec, err := loadManifest(ctx, repo.db, "clean.txt", 1)
	if err != nil {
		t.Fatal(err)
	}
	c0 := rec.Chunks[0]

	// Valid ReadChunk works on zstd pack too.
	gotChunk, err := ReadChunk(repoDir, c0.PackID, c0.Offset, c0.StoredLen, c0.Hash)
	if err != nil || len(gotChunk) != int(c0.RawLen) {
		t.Fatalf("ReadChunk valid zstd failed: len=%d want=%d err=%v", len(gotChunk), c0.RawLen, err)
	}

	// Flip a byte in the compressed payload.
	packPath := filepath.Join(repoDir, "packs", c0.PackID+".xorb")
	rawPack, err := os.ReadFile(packPath)
	if err != nil {
		t.Fatal(err)
	}
	rawPack[c0.Offset+uint64(c0.StoredLen/2)] ^= 0xff
	if err := os.WriteFile(packPath, rawPack, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := repo.Get(ctx, "clean.txt", 1, filepath.Join(t.TempDir(), "bad.txt")); err == nil {
		t.Fatal("expected Get to reject corrupted zstd payload")
	}
	if _, err := ReadChunk(repoDir, c0.PackID, c0.Offset, c0.StoredLen, c0.Hash); err == nil {
		t.Fatal("expected ReadChunk to reject corrupted zstd payload")
	}

	// 2. Decompression bomb: craft a valid zstd .xorb pack whose chunk inflates to > MaxPackPayload (17 MiB of zeros, ~1 KiB compressed).
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()

	bombRaw := make([]byte, MaxPackPayload+1024*1024) // 17 MiB zeros
	bombCompressed := enc.EncodeAll(bombRaw, nil)
	bombHash := blake3.Sum256(bombRaw)

	// Build a structurally valid .xorb pack with flags = xorbFlagZstd containing bombCompressed.
	bombPackID, err := writeCraftedZstdPack(filepath.Join(repoDir, "packs"), bombHash, bombCompressed, 4096)
	if err != nil {
		t.Fatalf("craft bomb pack: %v", err)
	}

	// 2a. Direct ReadChunk (no expectedRawLen) must reject because inflated size > MaxPackPayload.
	if _, err := ReadChunk(repoDir, bombPackID, XorbHeaderSize, uint32(len(bombCompressed)), bombHash); err == nil {
		t.Fatal("expected ReadChunk to reject zstd decompression bomb exceeding MaxPackPayload")
	}

	// 2b. validatedPack.readChunk with expectedRawLen=4096 on a smaller 64 KiB zstd stream must reject on rawLen mismatch/oversize!
	mediumRaw := make([]byte, 64*1024)
	mediumCompressed := enc.EncodeAll(mediumRaw, nil)
	mediumHash := blake3.Sum256(mediumRaw)
	medPackID, err := writeCraftedZstdPack(filepath.Join(repoDir, "packs"), mediumHash, mediumCompressed, 4096)
	if err != nil {
		t.Fatalf("craft medium mismatch pack: %v", err)
	}
	pf, err := openValidatedPack(filepath.Join(repoDir, "packs"), medPackID)
	if err != nil {
		t.Fatalf("open medium pack: %v", err)
	}
	defer pf.file.Close()
	if _, err := pf.readChunk(XorbHeaderSize, uint32(len(mediumCompressed)), 4096, mediumHash); err == nil {
		t.Fatal("expected readChunk to reject zstd chunk inflating beyond expectedRawLen")
	}
}

func writeCraftedZstdPack(packsDir string, chunkHash [32]byte, compressed []byte, claimedRawLen uint32) (string, error) {
	footerOffset := uint64(XorbHeaderSize) + uint64(len(compressed))
	var hdr [XorbHeaderSize]byte
	copy(hdr[0:8], xorbMagic)
	binary.LittleEndian.PutUint16(hdr[8:10], xorbVersion)
	binary.LittleEndian.PutUint16(hdr[10:12], xorbFlagZstd)
	binary.LittleEndian.PutUint32(hdr[12:16], 1)
	binary.LittleEndian.PutUint64(hdr[16:24], footerOffset)
	binary.LittleEndian.PutUint32(hdr[24:28], 0)
	binary.LittleEndian.PutUint32(hdr[28:32], crc32.Checksum(hdr[0:28], castagnoliTable))

	var footer [XorbFooterEntrySize]byte
	copy(footer[0:32], chunkHash[:])
	binary.LittleEndian.PutUint64(footer[32:40], XorbHeaderSize)
	binary.LittleEndian.PutUint32(footer[40:44], uint32(len(compressed)))
	binary.LittleEndian.PutUint32(footer[44:48], claimedRawLen)

	h := blake3.New()
	_, _ = h.Write(hdr[:])
	_, _ = h.Write(compressed)
	_, _ = h.Write(footer[:])
	digest := h.Sum(nil)

	var trailer [XorbTrailerSize]byte
	copy(trailer[0:32], digest)
	copy(trailer[32:40], xorbEndMagic)

	var buf bytes.Buffer
	buf.Write(hdr[:])
	buf.Write(compressed)
	buf.Write(footer[:])
	buf.Write(trailer[:])

	packID := strings.ToLower(strings.TrimSpace(byteHex(digest)))
	dst := filepath.Join(packsDir, packID+".xorb")
	if err := os.WriteFile(dst, buf.Bytes(), 0o600); err != nil {
		return "", err
	}
	return packID, nil
}

func byteHex(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, len(b)*2)
	for i, v := range b {
		out[i*2] = digits[v>>4]
		out[i*2+1] = digits[v&0x0f]
	}
	return string(out)
}

func TestOrgRepoDirValidation(t *testing.T) {
	base := t.TempDir()

	valid := []struct {
		orgID string
		want  string
	}{
		{"11111111-1111-4111-8111-111111111111", "11111111-1111-4111-8111-111111111111"},
		{"org1", "org1"},
		{"tenant_a-2", "tenant_a-2"},
	}
	for _, tc := range valid {
		got, err := OrgRepoDir(base, tc.orgID)
		if err != nil {
			t.Fatalf("OrgRepoDir(%q, %q) unexpected err: %v", base, tc.orgID, err)
		}
		absBase, _ := filepath.Abs(base)
		want := filepath.Join(absBase, tc.want)
		if got != want {
			t.Fatalf("OrgRepoDir(%q) = %q, want %q", tc.orgID, got, want)
		}
	}

	invalid := []string{
		"",
		" ",
		" org1",
		"org1 ",
		"Org1",
		"TENANT_A",
		"AAAAAAAA-BBBB-4CCC-8DDD-EEEEEEEEEEEE",
		"11111111-1111-4111-8111-11111111111A",
		".",
		"..",
		"../etc",
		"org/../other",
		"a/b",
		`a\b`,
		"org\x00id",
		"org\nid",
		"-leading",
		"_leading",
		"org.dot",
		"org$bad",
		"org:1",
		"องค์กร",
		strings.Repeat("a", 65),
	}
	for _, bad := range invalid {
		if got, err := OrgRepoDir(base, bad); err == nil {
			t.Errorf("OrgRepoDir(base, %q) = %q, want error", bad, got)
		}
	}

	if _, err := OrgRepoDir("", "org1"); err == nil {
		t.Error("OrgRepoDir with empty baseRoot should fail")
	}
	if _, err := OrgRepoDir(base+"\x00evil", "org1"); err == nil {
		t.Error("OrgRepoDir with NUL in baseRoot should fail")
	}
}

func TestPurgeManifest_SoloAndSharedPackPhysicalErasure(t *testing.T) {
	ctx := context.Background()

	// 1. Solo-pack deletion: purging the only manifest must remove rows, JSON snapshots, and .xorb pack.
	repo, repoDir := initTestRepo(t)
	secret := []byte("UNIQUE-SECRET-MARKER-SOLO-9918273645\n")
	payloadV1 := bytes.Repeat(secret, 400)
	payloadV2 := bytes.Repeat([]byte("UNIQUE-SECRET-MARKER-V2-8817263544\n"), 400)
	if _, err := repo.PutReaderWithOptions(ctx, bytes.NewReader(payloadV1), "kb/doc:solo", DefaultChunkConfig(), PutOptions{CompressZstd: false}); err != nil {
		t.Fatalf("Put v1: %v", err)
	}
	if _, err := repo.PutReaderWithOptions(ctx, bytes.NewReader(payloadV2), "kb/doc:solo", DefaultChunkConfig(), PutOptions{CompressZstd: false}); err != nil {
		t.Fatalf("Put v2: %v", err)
	}
	if err := repo.PurgeManifest("kb/doc:solo"); err != nil {
		t.Fatalf("PurgeManifest(kb/doc:solo) failed: %v", err)
	}
	if _, _, err := repo.GetToWriter(ctx, "kb/doc:solo", 0, &bytes.Buffer{}); err == nil {
		t.Fatal("expected GetToWriter to fail after PurgeManifest")
	}
	st, err := repo.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if st.Files != 0 || st.UniqueChunks != 0 || st.PackCount != 0 {
		t.Fatalf("expected empty repo after solo purge, got %+v", st)
	}
	if packs, _ := filepath.Glob(filepath.Join(repoDir, "packs", "*.xorb")); len(packs) != 0 {
		t.Fatalf("expected 0 .xorb packs after solo purge, got %v", packs)
	}
	if snaps, _ := filepath.Glob(filepath.Join(repoDir, "manifests", "*.json")); len(snaps) != 0 {
		t.Fatalf("expected 0 manifest JSON snapshots after solo purge, got %v", snaps)
	}
	// Purging a non-existent manifest is idempotent.
	if err := repo.PurgeManifest("kb/doc:does-not-exist"); err != nil {
		t.Fatalf("idempotent PurgeManifest failed: %v", err)
	}

	// 2. Shared-pack rewrite (both raw and zstd): two manifests sharing chunks in the same .xorb pack.
	for _, compress := range []bool{false, true} {
		sharedRepo, sharedDir := initTestRepo(t)
		sharedChunk := deterministicBytes(7, 48*1024)
		uniqueDoomed := append([]byte("DOOMED-UNIQUE-BYTES-77441122-"), deterministicBytes(19, 48*1024)...)
		uniqueKept := append([]byte("KEPT-SIBLING-BYTES-33559900-"), deterministicBytes(23, 48*1024)...)

		// File A contains both sharedChunk and uniqueDoomed in a single initial pack!
		fileA := append(bytes.Clone(sharedChunk), uniqueDoomed...)
		// File B reuses sharedChunk (from file A's pack!) plus adds uniqueKept.
		fileB := append(bytes.Clone(sharedChunk), uniqueKept...)

		if _, err := sharedRepo.PutReaderWithOptions(ctx, bytes.NewReader(fileA), "kb/doc:doomed", DefaultChunkConfig(), PutOptions{CompressZstd: compress}); err != nil {
			t.Fatalf("Put fileA (zstd=%v): %v", compress, err)
		}
		if _, err := sharedRepo.PutReaderWithOptions(ctx, bytes.NewReader(fileB), "kb/doc:kept", DefaultChunkConfig(), PutOptions{CompressZstd: compress}); err != nil {
			t.Fatalf("Put fileB (zstd=%v): %v", compress, err)
		}

		// Record the pack ID that held fileA's chunks (shared with fileB).
		recA, err := loadManifest(ctx, sharedRepo.db, "kb/doc:doomed", 1)
		if err != nil {
			t.Fatalf("loadManifest doomed: %v", err)
		}
		oldPackID := recA.Chunks[0].PackID

		if err := sharedRepo.PurgeManifest("kb/doc:doomed"); err != nil {
			t.Fatalf("PurgeManifest(doomed, zstd=%v) failed: %v", compress, err)
		}

		// Old shared pack file must be physically removed and replaced by a clean pack!
		if _, err := os.Stat(filepath.Join(sharedDir, "packs", oldPackID+".xorb")); !os.IsNotExist(err) {
			t.Fatalf("old shared pack %s.xorb must be deleted on disk (zstd=%v, err=%v)", oldPackID, compress, err)
		}
		// Zero bytes of uniqueDoomed may survive in any .xorb or manifest JSON on disk.
		packs, _ := filepath.Glob(filepath.Join(sharedDir, "packs", "*.xorb"))
		if len(packs) == 0 {
			t.Fatalf("expected surviving packs for kept sibling (zstd=%v)", compress)
		}
		for _, p := range packs {
			raw, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(raw, []byte("DOOMED-UNIQUE-BYTES-77441122-")) {
				t.Fatalf("doomed bytes survived in pack %s (zstd=%v)", p, compress)
			}
		}
		// Kept sibling must still read back byte-for-byte with full BLAKE3 verification!
		var gotB bytes.Buffer
		if _, _, err := sharedRepo.GetToWriter(ctx, "kb/doc:kept", 0, &gotB); err != nil {
			t.Fatalf("GetToWriter(kept, zstd=%v) failed after shared-pack rewrite: %v", compress, err)
		}
		if !bytes.Equal(gotB.Bytes(), fileB) {
			t.Fatalf("kept sibling payload mismatch after shared-pack rewrite (zstd=%v)", compress)
		}
	}

	// 3. PurgeOrgBlob helper on isolated org repo + non-existent org repo.
	casRoot := t.TempDir()
	orgID := "11111111-1111-4111-8111-111111111111"
	if err := PurgeOrgBlob(casRoot, orgID, "kb/doc:missing"); err != nil {
		t.Fatalf("PurgeOrgBlob on non-existent org repo failed: %v", err)
	}
	if err := PutOrgBlob(ctx, casRoot, orgID, "kb/doc:one", bytes.Repeat([]byte("ORG-BLOB-MARKER\n"), 200)); err != nil {
		t.Fatalf("PutOrgBlob: %v", err)
	}
	if err := PurgeOrgBlob(casRoot, orgID, "kb/doc:one"); err != nil {
		t.Fatalf("PurgeOrgBlob: %v", err)
	}
	orgDir, _ := OrgRepoDir(casRoot, orgID)
	if packs, _ := filepath.Glob(filepath.Join(orgDir, "packs", "*.xorb")); len(packs) != 0 {
		t.Fatalf("expected 0 .xorb packs after PurgeOrgBlob, got %v", packs)
	}
}
