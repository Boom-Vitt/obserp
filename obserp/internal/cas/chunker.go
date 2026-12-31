package cas

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/bits"

	"github.com/zeebo/blake3"
)

const (
	DefaultMinChunkSize    = 16 * 1024
	DefaultTargetChunkSize = 64 * 1024
	DefaultMaxChunkSize    = 256 * 1024
	MaxAllowedChunkSize    = MaxPackPayload
)

// ChunkConfig controls Normalized FastCDC chunk boundaries.
type ChunkConfig struct {
	MinSize    int
	TargetSize int
	MaxSize    int
}

// DefaultChunkConfig returns the standard 16 KiB / 64 KiB / 256 KiB FastCDC profile.
func DefaultChunkConfig() ChunkConfig {
	return ChunkConfig{
		MinSize:    DefaultMinChunkSize,
		TargetSize: DefaultTargetChunkSize,
		MaxSize:    DefaultMaxChunkSize,
	}
}

func (c ChunkConfig) normalizeAndValidate() (ChunkConfig, error) {
	if c == (ChunkConfig{}) {
		return DefaultChunkConfig(), nil
	}
	if c.MinSize <= 0 {
		return ChunkConfig{}, fmt.Errorf("cas: invalid min chunk size %d (must be > 0)", c.MinSize)
	}
	if c.TargetSize < c.MinSize {
		return ChunkConfig{}, fmt.Errorf("cas: target chunk size %d < min %d", c.TargetSize, c.MinSize)
	}
	if c.MaxSize < c.TargetSize {
		return ChunkConfig{}, fmt.Errorf("cas: max chunk size %d < target %d", c.MaxSize, c.TargetSize)
	}
	if c.MaxSize > MaxAllowedChunkSize {
		return ChunkConfig{}, fmt.Errorf("cas: max chunk size %d exceeds pack cap %d", c.MaxSize, MaxAllowedChunkSize)
	}
	return c, nil
}

// gearTable holds 256 deterministic uint64 Gear-hash constants derived via BLAKE3 XOF.
var gearTable [256]uint64

func init() {
	var raw [256 * 8]byte
	blake3.DeriveKey("obserp-cas-fastcdc-gear-v1", nil, raw[:])
	for i := range gearTable {
		gearTable[i] = binary.LittleEndian.Uint64(raw[i*8 : (i+1)*8])
	}
}

// Chunker streams content-defined chunks from an io.Reader using constant MaxSize memory.
type Chunker struct {
	r     io.Reader
	cfg   ChunkConfig
	maskS uint64
	maskL uint64
	buf   []byte
	start int
	end   int
	eof   bool
}

// NewChunker creates a streaming Normalized FastCDC (NC=2, Xia et al.) chunker.
func NewChunker(r io.Reader, cfg ChunkConfig) (*Chunker, error) {
	if r == nil {
		return nil, errors.New("cas: nil reader")
	}
	norm, err := cfg.normalizeAndValidate()
	if err != nil {
		return nil, err
	}
	avgBits := bits.Len(uint(norm.TargetSize)) - 1
	maskS := highBitMask(clampInt(avgBits+2, 1, 63))
	maskL := highBitMask(clampInt(avgBits-2, 1, 63))
	return &Chunker{
		r:     r,
		cfg:   norm,
		maskS: maskS,
		maskL: maskL,
		buf:   make([]byte, norm.MaxSize),
	}, nil
}

// Next returns the next content-defined chunk slice backed by the chunker's reusable buffer.
// The returned slice is only valid until the subsequent call to Next.
func (c *Chunker) Next() ([]byte, error) {
	if c.end-c.start < c.cfg.MaxSize && !c.eof {
		if c.start > 0 {
			copy(c.buf, c.buf[c.start:c.end])
			c.end -= c.start
			c.start = 0
		}
		for c.end < len(c.buf) {
			n, err := c.r.Read(c.buf[c.end:])
			if n > 0 {
				c.end += n
			}
			if err == io.EOF {
				c.eof = true
				break
			}
			if err != nil {
				return nil, err
			}
		}
	}

	avail := c.end - c.start
	if avail == 0 {
		return nil, io.EOF
	}

	cut := fastCDCCut(c.buf[c.start:c.end], c.cfg, c.maskS, c.maskL)
	chunk := c.buf[c.start : c.start+cut]
	c.start += cut
	return chunk, nil
}

func fastCDCCut(data []byte, cfg ChunkConfig, maskS, maskL uint64) int {
	n := len(data)
	if n <= cfg.MinSize {
		return n
	}
	normal := min(cfg.TargetSize, n)
	limit := min(cfg.MaxSize, n)

	var fp uint64
	for i := cfg.MinSize; i < normal; i++ {
		fp = (fp << 1) + gearTable[data[i]]
		if (fp & maskS) == 0 {
			return i + 1
		}
	}
	for i := normal; i < limit; i++ {
		fp = (fp << 1) + gearTable[data[i]]
		if (fp & maskL) == 0 {
			return i + 1
		}
	}
	return limit
}

func highBitMask(n int) uint64 {
	return ^uint64(0) << (64 - uint(n))
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
