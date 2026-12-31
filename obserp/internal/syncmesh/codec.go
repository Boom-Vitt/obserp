package syncmesh

import (
	"bytes"
	"errors"
	"io"

	"github.com/fxamacker/cbor/v2"
	"github.com/klauspost/compress/zstd"
)

const (
	WireVersion          uint8 = 1
	MaxUncompressedBytes       = 4 * 1024 * 1024
	MaxCompressedBytes         = 2 * 1024 * 1024
)

var (
	// ErrDecompressionBomb aborts any zstd stream expanding beyond MaxUncompressedBytes (4 MiB).
	ErrDecompressionBomb = errors.New("syncmesh: zstd payload exceeds 4 MiB decompression bound")
	// ErrInvalidWirePayload rejects malformed wire versions, compressed overflows, or corrupted CBOR.
	ErrInvalidWirePayload = errors.New("syncmesh: invalid compressed CBOR sync batch")
)

// CryptoEraseTombstone instructs mobile devices to hard-delete and scrub a subject under PDPA erase_person.
type CryptoEraseTombstone struct {
	OrgID      string `cbor:"1,keyasint" json:"org_id"`
	EntityKind string `cbor:"2,keyasint" json:"entity_kind"`
	SubjectID  string `cbor:"3,keyasint" json:"subject_id"`
	ErasedAt   int64  `cbor:"4,keyasint" json:"erased_at"`
	Nonce      string `cbor:"5,keyasint" json:"nonce"`
}

// PullChangesBatch is the versioned zstd+CBOR sync frame exchanged with obserpd.
type PullChangesBatch struct {
	Version        uint8                  `cbor:"1,keyasint" json:"version"`
	OrgID          string                 `cbor:"2,keyasint" json:"org_id"`
	Cursor         uint64                 `cbor:"3,keyasint" json:"cursor"`
	LeaseExpiresAt int64                  `cbor:"4,keyasint" json:"lease_expires_at"`
	Changes        []SyncRecord           `cbor:"5,keyasint" json:"changes"`
	Tombstones     []CryptoEraseTombstone `cbor:"6,keyasint,omitempty" json:"tombstones,omitempty"`
}

var (
	detEncMode, _ = cbor.CoreDetEncOptions().EncMode()
	decMode, _    = cbor.DecOptions{
		MaxArrayElements: 50000,
		MaxMapPairs:      100000,
		MaxNestedLevels:  16,
	}.DecMode()
)

// EncodeBatch validates all records, encodes deterministic CBOR, and compresses with zstd.
func EncodeBatch(batch PullChangesBatch) ([]byte, error) {
	if batch.Version == 0 {
		batch.Version = WireVersion
	}
	if batch.Version != WireVersion || batch.OrgID == "" {
		return nil, ErrInvalidWirePayload
	}
	for _, rec := range batch.Changes {
		if err := ValidateRecord(rec); err != nil {
			return nil, err
		}
		if rec.OrgID != batch.OrgID {
			return nil, ErrInvalidWirePayload
		}
	}
	raw, err := detEncMode.Marshal(batch)
	if err != nil {
		return nil, err
	}
	if len(raw) > MaxUncompressedBytes {
		return nil, ErrDecompressionBomb
	}
	var compressed bytes.Buffer
	enc, err := zstd.NewWriter(&compressed, zstd.WithEncoderLevel(zstd.SpeedDefault))
	if err != nil {
		return nil, err
	}
	if _, err := enc.Write(raw); err != nil {
		_ = enc.Close()
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	out := compressed.Bytes()
	if len(out) > MaxCompressedBytes {
		return nil, ErrInvalidWirePayload
	}
	return out, nil
}

// DecodeBatch safely decompresses wire within a hard 4 MiB output cap and validates the CBOR batch.
func DecodeBatch(wire []byte) (PullChangesBatch, error) {
	if len(wire) == 0 || len(wire) > MaxCompressedBytes {
		return PullChangesBatch{}, ErrInvalidWirePayload
	}
	dec, err := zstd.NewReader(
		bytes.NewReader(wire),
		zstd.WithDecoderMaxMemory(MaxUncompressedBytes),
		zstd.WithDecoderMaxWindow(MaxUncompressedBytes),
	)
	if err != nil {
		return PullChangesBatch{}, ErrInvalidWirePayload
	}
	defer dec.Close()

	limited, err := io.ReadAll(io.LimitReader(dec, MaxUncompressedBytes+1))
	if err != nil {
		if errors.Is(err, zstd.ErrDecoderSizeExceeded) || errors.Is(err, zstd.ErrWindowSizeExceeded) {
			return PullChangesBatch{}, ErrDecompressionBomb
		}
		return PullChangesBatch{}, ErrInvalidWirePayload
	}
	if len(limited) > MaxUncompressedBytes {
		return PullChangesBatch{}, ErrDecompressionBomb
	}
	var batch PullChangesBatch
	if err := decMode.Unmarshal(limited, &batch); err != nil {
		return PullChangesBatch{}, ErrInvalidWirePayload
	}
	if batch.Version != WireVersion || batch.OrgID == "" {
		return PullChangesBatch{}, ErrInvalidWirePayload
	}
	for _, rec := range batch.Changes {
		if err := ValidateRecord(rec); err != nil {
			return PullChangesBatch{}, err
		}
		if rec.OrgID != batch.OrgID {
			return PullChangesBatch{}, ErrInvalidWirePayload
		}
	}
	return batch, nil
}
