package cas

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"

	"github.com/klauspost/compress/zstd"
	"github.com/zeebo/blake3"
)

const (
	MaxPackPayload      = 16 * 1024 * 1024 // 16 MiB payload cap per .xorb pack
	XorbHeaderSize      = 32
	XorbFooterEntrySize = 48
	XorbTrailerSize     = 40

	xorbMagic    = "XORB0001"
	xorbEndMagic = "XORBEND1"
	xorbVersion  = uint16(1)
	xorbFlagRaw  = uint16(0)
	xorbFlagZstd = uint16(1 << 0) // 0x0001
)

var castagnoliTable = crc32.MakeTable(crc32.Castagnoli)

// PackEntry describes one chunk stored inside a sealed .xorb pack.
type PackEntry struct {
	Hash      [32]byte
	Offset    uint64
	StoredLen uint32
	RawLen    uint32
}

// SealedPack summarizes a finalized immutable .xorb pack file.
type SealedPack struct {
	PackID      string
	ChunkCount  int
	RawBytes    int64
	StoredBytes int64
	Entries     []PackEntry
}

type xorbHeader struct {
	Version      uint16
	Flags        uint16
	ChunkCount   uint32
	FooterOffset uint64
}

// PackWriter streams unique chunks into a temporary .xorb file and atomically seals it.
type PackWriter struct {
	packsDir     string
	tmpPath      string
	file         *os.File
	payloadBytes int64
	rawBytes     int64
	compressZstd bool
	entries      []PackEntry
	sealed       bool
}

// NewPackWriterWithOptions opens a new temporary .xorb pack file inside packsDir with optional zstd compression.
func NewPackWriterWithOptions(packsDir string, compressZstd bool) (*PackWriter, error) {
	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return nil, fmt.Errorf("cas: generate temp pack id: %w", err)
	}
	tmpPath := filepath.Join(packsDir, ".tmp-"+hex.EncodeToString(rnd[:])+".xorb")
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_RDWR|os.O_EXCL, 0o600)
	if err != nil {
		return nil, fmt.Errorf("cas: create temp pack: %w", err)
	}
	var zeroHdr [XorbHeaderSize]byte
	if _, err := f.Write(zeroHdr[:]); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return nil, fmt.Errorf("cas: write header placeholder: %w", err)
	}
	return &PackWriter{
		packsDir:     packsDir,
		tmpPath:      tmpPath,
		file:         f,
		compressZstd: compressZstd,
	}, nil
}

// CanFit reports whether adding a chunk of n bytes stays within MaxPackPayload.
// An empty pack always accepts a single chunk up to MaxPackPayload.
func (w *PackWriter) CanFit(n int) bool {
	if n > MaxPackPayload {
		return false
	}
	return len(w.entries) == 0 || w.payloadBytes+int64(n) <= MaxPackPayload
}

func (w *PackWriter) addChunkEncoded(hash [32]byte, stored []byte, rawLen int) error {
	if w.sealed || w.file == nil {
		return errors.New("cas: pack writer closed")
	}
	if rawLen < 0 || rawLen > MaxPackPayload {
		return fmt.Errorf("cas: raw chunk length %d exceeds max payload %d", rawLen, MaxPackPayload)
	}
	if !w.CanFit(len(stored)) {
		return fmt.Errorf("cas: chunk of %d bytes exceeds pack capacity (used=%d cap=%d)", len(stored), w.payloadBytes, MaxPackPayload)
	}
	offset := uint64(XorbHeaderSize) + uint64(w.payloadBytes)
	if _, err := w.file.Write(stored); err != nil {
		return fmt.Errorf("cas: write chunk payload: %w", err)
	}
	w.entries = append(w.entries, PackEntry{
		Hash:      hash,
		Offset:    offset,
		StoredLen: uint32(len(stored)),
		RawLen:    uint32(rawLen),
	})
	w.payloadBytes += int64(len(stored))
	w.rawBytes += int64(rawLen)
	return nil
}

// Seal finalizes the header, footer, and BLAKE3 trailer, fsyncs, and atomically installs the pack.
func (w *PackWriter) Seal() (SealedPack, error) {
	if w.sealed || w.file == nil {
		return SealedPack{}, errors.New("cas: pack writer already closed")
	}
	if len(w.entries) == 0 {
		w.Abort()
		return SealedPack{}, errors.New("cas: cannot seal empty pack")
	}

	footerOffset := uint64(XorbHeaderSize) + uint64(w.payloadBytes)
	flags := xorbFlagRaw
	if w.compressZstd {
		flags = xorbFlagZstd
	}
	var hdr [XorbHeaderSize]byte
	copy(hdr[0:8], xorbMagic)
	binary.LittleEndian.PutUint16(hdr[8:10], xorbVersion)
	binary.LittleEndian.PutUint16(hdr[10:12], flags)
	binary.LittleEndian.PutUint32(hdr[12:16], uint32(len(w.entries)))
	binary.LittleEndian.PutUint64(hdr[16:24], footerOffset)
	binary.LittleEndian.PutUint32(hdr[24:28], 0)
	binary.LittleEndian.PutUint32(hdr[28:32], crc32.Checksum(hdr[0:28], castagnoliTable))

	if _, err := w.file.WriteAt(hdr[:], 0); err != nil {
		return SealedPack{}, fmt.Errorf("cas: write pack header: %w", err)
	}

	footer := make([]byte, len(w.entries)*XorbFooterEntrySize)
	for i, e := range w.entries {
		base := i * XorbFooterEntrySize
		copy(footer[base:base+32], e.Hash[:])
		binary.LittleEndian.PutUint64(footer[base+32:base+40], e.Offset)
		binary.LittleEndian.PutUint32(footer[base+40:base+44], e.StoredLen)
		binary.LittleEndian.PutUint32(footer[base+44:base+48], e.RawLen)
	}
	if _, err := w.file.WriteAt(footer, int64(footerOffset)); err != nil {
		return SealedPack{}, fmt.Errorf("cas: write pack footer: %w", err)
	}

	// Compute pack_blake3 over Header + Payloads + Footer without buffering 16 MiB in RAM.
	hasher := blake3.New()
	_, _ = hasher.Write(hdr[:])
	payloadReader := io.NewSectionReader(w.file, XorbHeaderSize, w.payloadBytes)
	copyBuf := make([]byte, 32*1024)
	if _, err := io.CopyBuffer(hasher, payloadReader, copyBuf); err != nil {
		return SealedPack{}, fmt.Errorf("cas: hash pack payloads: %w", err)
	}
	_, _ = hasher.Write(footer)

	packDigest := hasher.Sum(nil)
	packID := hex.EncodeToString(packDigest)

	var trailer [XorbTrailerSize]byte
	copy(trailer[0:32], packDigest)
	copy(trailer[32:40], xorbEndMagic)

	trailerOffset := int64(footerOffset) + int64(len(footer))
	if _, err := w.file.WriteAt(trailer[:], trailerOffset); err != nil {
		return SealedPack{}, fmt.Errorf("cas: write pack trailer: %w", err)
	}
	if err := w.file.Sync(); err != nil {
		return SealedPack{}, fmt.Errorf("cas: sync temp pack: %w", err)
	}
	if err := w.file.Close(); err != nil {
		w.file = nil
		return SealedPack{}, fmt.Errorf("cas: close temp pack: %w", err)
	}
	w.file = nil

	dstPath := filepath.Join(w.packsDir, packID+".xorb")
	if _, err := os.Stat(dstPath); err == nil {
		_ = os.Remove(w.tmpPath)
	} else if err := os.Rename(w.tmpPath, dstPath); err != nil {
		_ = os.Remove(w.tmpPath)
		return SealedPack{}, fmt.Errorf("cas: install pack %s: %w", packID, err)
	}
	if err := syncDir(w.packsDir); err != nil {
		return SealedPack{}, fmt.Errorf("cas: sync packs dir: %w", err)
	}

	w.sealed = true
	return SealedPack{
		PackID:      packID,
		ChunkCount:  len(w.entries),
		RawBytes:    w.rawBytes,
		StoredBytes: trailerOffset + XorbTrailerSize,
		Entries:     w.entries,
	}, nil
}

// Abort closes and removes an unsealed temp pack file. Safe to call after Seal.
func (w *PackWriter) Abort() {
	if w == nil || w.sealed {
		return
	}
	if w.file != nil {
		_ = w.file.Close()
		w.file = nil
	}
	if w.tmpPath != "" {
		_ = os.Remove(w.tmpPath)
		w.tmpPath = ""
	}
}

// ReadChunk opens a .xorb pack read-only, validates its header/bounds, reads and optionally
// zstd-decompresses the slice via ReadAt, and verifies the chunk's BLAKE3 digest over raw bytes.
func ReadChunk(repoDir, packID string, offset uint64, storedLen uint32, expectedHash [32]byte) ([]byte, error) {
	pf, err := openValidatedPack(filepath.Join(repoDir, "packs"), packID)
	if err != nil {
		return nil, err
	}
	defer pf.file.Close()
	return pf.readChunk(offset, storedLen, 0, expectedHash)
}

type validatedPack struct {
	packID string
	file   *os.File
	hdr    xorbHeader
}

func openValidatedPack(packsDir, packID string) (*validatedPack, error) {
	if !isValidPackID(packID) {
		return nil, fmt.Errorf("cas: invalid pack id %q", packID)
	}
	p := filepath.Join(packsDir, packID+".xorb")
	f, err := os.Open(p)
	if err != nil {
		return nil, fmt.Errorf("cas: open pack %s: %w", packID, err)
	}
	hdr, err := validatePackFile(f, packID)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return &validatedPack{packID: packID, file: f, hdr: hdr}, nil
}

func validatePackFile(f *os.File, packID string) (xorbHeader, error) {
	info, err := f.Stat()
	if err != nil {
		return xorbHeader{}, fmt.Errorf("cas: stat pack %s: %w", packID, err)
	}
	if info.Size() < XorbHeaderSize+XorbTrailerSize {
		return xorbHeader{}, fmt.Errorf("cas: pack %s truncated (size=%d)", packID, info.Size())
	}

	var hdr [XorbHeaderSize]byte
	if _, err := f.ReadAt(hdr[:], 0); err != nil {
		return xorbHeader{}, fmt.Errorf("cas: read pack %s header: %w", packID, err)
	}
	if string(hdr[0:8]) != xorbMagic {
		return xorbHeader{}, fmt.Errorf("cas: pack %s bad magic", packID)
	}
	ver := binary.LittleEndian.Uint16(hdr[8:10])
	if ver != xorbVersion {
		return xorbHeader{}, fmt.Errorf("cas: pack %s unsupported version %d", packID, ver)
	}
	flags := binary.LittleEndian.Uint16(hdr[10:12])
	if flags != xorbFlagRaw && flags != xorbFlagZstd {
		return xorbHeader{}, fmt.Errorf("cas: pack %s unsupported flags 0x%04x", packID, flags)
	}
	chunkCount := binary.LittleEndian.Uint32(hdr[12:16])
	footerOffset := binary.LittleEndian.Uint64(hdr[16:24])
	reserved := binary.LittleEndian.Uint32(hdr[24:28])
	gotCRC := binary.LittleEndian.Uint32(hdr[28:32])
	wantCRC := crc32.Checksum(hdr[0:28], castagnoliTable)
	if gotCRC != wantCRC {
		return xorbHeader{}, fmt.Errorf("cas: pack %s header CRC32C mismatch (got 0x%08x, want 0x%08x)", packID, gotCRC, wantCRC)
	}
	if reserved != 0 {
		return xorbHeader{}, fmt.Errorf("cas: pack %s non-zero reserved header field", packID)
	}
	if chunkCount == 0 {
		return xorbHeader{}, fmt.Errorf("cas: pack %s has zero chunks", packID)
	}
	if footerOffset < XorbHeaderSize {
		return xorbHeader{}, fmt.Errorf("cas: pack %s invalid footer offset %d", packID, footerOffset)
	}
	footerSize := uint64(chunkCount) * XorbFooterEntrySize
	expectedSize := footerOffset + footerSize + XorbTrailerSize
	if expectedSize < footerOffset || int64(expectedSize) != info.Size() {
		return xorbHeader{}, fmt.Errorf("cas: pack %s size mismatch (file=%d expected=%d)", packID, info.Size(), expectedSize)
	}

	var endMagic [8]byte
	if _, err := f.ReadAt(endMagic[:], info.Size()-8); err != nil {
		return xorbHeader{}, fmt.Errorf("cas: read pack %s trailer: %w", packID, err)
	}
	if string(endMagic[:]) != xorbEndMagic {
		return xorbHeader{}, fmt.Errorf("cas: pack %s bad end magic", packID)
	}

	return xorbHeader{
		Version:      ver,
		Flags:        flags,
		ChunkCount:   chunkCount,
		FooterOffset: footerOffset,
	}, nil
}

func (p *validatedPack) readChunk(offset uint64, storedLen uint32, expectedRawLen uint32, expectedHash [32]byte) ([]byte, error) {
	if offset < XorbHeaderSize || offset > p.hdr.FooterOffset || uint64(storedLen) > p.hdr.FooterOffset-offset {
		return nil, fmt.Errorf("cas: pack %s chunk bounds out of range (offset=%d len=%d footer=%d)",
			p.packID, offset, storedLen, p.hdr.FooterOffset)
	}
	if storedLen > MaxPackPayload {
		return nil, fmt.Errorf("cas: pack %s chunk length %d exceeds max payload", p.packID, storedLen)
	}
	if expectedRawLen > MaxPackPayload {
		return nil, fmt.Errorf("cas: pack %s expected raw length %d exceeds max payload", p.packID, expectedRawLen)
	}
	buf := make([]byte, storedLen)
	if _, err := p.file.ReadAt(buf, int64(offset)); err != nil {
		return nil, fmt.Errorf("cas: pack %s read chunk at %d: %w", p.packID, offset, err)
	}

	raw := buf
	if p.hdr.Flags&xorbFlagZstd != 0 {
		maxDecoded := MaxPackPayload
		if expectedRawLen > 0 {
			maxDecoded = int(expectedRawLen)
		}
		zr, err := zstd.NewReader(
			bytes.NewReader(buf),
			zstd.WithDecoderConcurrency(1),
			zstd.WithDecoderLowmem(true),
			zstd.WithDecoderMaxWindow(MaxPackPayload),
			zstd.WithDecoderMaxMemory(MaxPackPayload),
		)
		if err != nil {
			return nil, fmt.Errorf("cas: pack %s create zstd decoder: %w", p.packID, err)
		}
		decoded, err := io.ReadAll(io.LimitReader(zr, int64(maxDecoded)+1))
		zr.Close()
		if err != nil {
			return nil, fmt.Errorf("cas: pack %s zstd decode failed: %w", p.packID, err)
		}
		if len(decoded) > maxDecoded {
			return nil, fmt.Errorf("cas: pack %s zstd chunk exceeds max decoded size %d", p.packID, maxDecoded)
		}
		if expectedRawLen > 0 && uint32(len(decoded)) != expectedRawLen {
			return nil, fmt.Errorf("cas: pack %s zstd raw length mismatch (got %d, want %d)", p.packID, len(decoded), expectedRawLen)
		}
		raw = decoded
	} else if expectedRawLen > 0 && storedLen != expectedRawLen {
		return nil, fmt.Errorf("cas: pack %s raw length mismatch (got %d, want %d)", p.packID, storedLen, expectedRawLen)
	}

	if got := blake3.Sum256(raw); got != expectedHash {
		return nil, fmt.Errorf("cas: pack %s chunk BLAKE3 verification failed (got %x, want %x)", p.packID, got, expectedHash)
	}
	return raw, nil
}

func isValidPackID(id string) bool {
	if len(id) != 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}
