package harnessdb

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const MasterKeySize = 32

// KeyProvider loads or provisions the 32-byte master key wrapping Page-AEAD SQLite files.
type KeyProvider interface {
	LoadOrCreateKey(ctx context.Context, account string) ([]byte, error)
}

// StaticKeyProvider supplies an explicit in-memory 32-byte key (primarily for testing and sealed injection).
type StaticKeyProvider struct {
	Key []byte
}

func (s StaticKeyProvider) LoadOrCreateKey(context.Context, string) ([]byte, error) {
	if len(s.Key) < MasterKeySize {
		return nil, errors.New("harnessdb: static key shorter than 32 bytes")
	}
	return append([]byte(nil), s.Key...), nil
}

// FileKeyProvider wraps a 32-byte key encrypted or protected via OS-specific wrapping
// inside a private 0700 directory.
type FileKeyProvider struct {
	Dir string
}

func (p FileKeyProvider) LoadOrCreateKey(_ context.Context, account string) ([]byte, error) {
	clean := strings.TrimSpace(account)
	if clean == "" || strings.ContainsAny(clean, `/\.: `) {
		return nil, errors.New("harnessdb: invalid key account name")
	}
	if err := os.MkdirAll(p.Dir, 0o700); err != nil {
		return nil, err
	}
	keyPath := filepath.Join(p.Dir, clean+".key")
	if raw, err := os.ReadFile(keyPath); err == nil {
		unsealed, openErr := osUnprotectKey(raw)
		if openErr != nil || len(unsealed) < MasterKeySize {
			return nil, errors.New("harnessdb: failed to unprotect stored key")
		}
		return unsealed, nil
	}
	secret := make([]byte, MasterKeySize)
	if _, err := rand.Read(secret); err != nil {
		return nil, err
	}
	sealed, err := osProtectKey(secret)
	if err != nil {
		clear(secret)
		return nil, err
	}
	if err := os.WriteFile(keyPath, sealed, 0o600); err != nil {
		clear(secret)
		return nil, err
	}
	return secret, nil
}
