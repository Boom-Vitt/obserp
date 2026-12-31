package harnessdb

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func assertZeroPlaintextOnDisk(t *testing.T, dir string, forbidden ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("expected database files on disk")
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, needle := range forbidden {
			if bytes.Contains(raw, []byte(needle)) {
				t.Fatalf("forensic breach: plaintext substring %q found in on-disk file %s", needle, entry.Name())
			}
		}
	}
}

func TestPageAEADZeroPlaintextFTSAndTamperDetection(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "memory.sqlite")
	key := make([]byte, MasterKeySize)
	for i := range key {
		key[i] = byte(17 + i)
	}

	ctx := context.Background()
	db, err := Open(dbPath, key)
	if err != nil {
		t.Fatalf("Open encrypted HarnessDB failed: %v", err)
	}

	const (
		fixtureTitleEN = "CONFIDENTIAL_INVOICE_994821"
		fixtureBodyTH  = "ความลับบัญชีบริษัท_8821"
		fixtureTaxRef  = "TAX_ID_0105559999999"
	)
	if err := db.SaveMemory(ctx, MemoryRecord{
		ID:    "mem-1",
		OrgID: "org-a",
		Title: fixtureTitleEN,
		Body:  "Fiscal close note: " + fixtureBodyTH + " " + fixtureTaxRef,
	}); err != nil {
		t.Fatalf("SaveMemory failed: %v", err)
	}

	// Search while WAL is active (before checkpoint) and verify tenant isolation.
	hits, err := db.SearchFTS(ctx, "org-a", fixtureTitleEN, 10)
	if err != nil || len(hits) != 1 || hits[0].ID != "mem-1" {
		t.Fatalf("SearchFTS EN failed: hits=%+v err=%v", hits, err)
	}
	hitsOtherOrg, err := db.SearchFTS(ctx, "org-b", fixtureTitleEN, 10)
	if err != nil || len(hitsOtherOrg) != 0 {
		t.Fatalf("tenant isolation failed in SearchFTS: %+v %v", hitsOtherOrg, err)
	}

	// Scan raw .sqlite AND active -wal files on disk before checkpoint: zero plaintext bytes!
	assertZeroPlaintextOnDisk(t, dir,
		"SQLite format 3",
		fixtureTitleEN,
		fixtureBodyTH,
		fixtureTaxRef,
		"harness_memories",
		"harness_fts",
	)

	if err := db.Checkpoint(ctx); err != nil {
		t.Fatalf("Checkpoint failed: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	// Re-scan after checkpoint + close: still zero plaintext bytes!
	assertZeroPlaintextOnDisk(t, dir,
		"SQLite format 3",
		fixtureTitleEN,
		fixtureBodyTH,
		fixtureTaxRef,
		"harness_memories",
		"harness_fts",
	)

	// Reopen with valid key succeeds and retains FTS records.
	db2, err := Open(dbPath, key)
	if err != nil {
		t.Fatalf("reopen with valid key failed: %v", err)
	}
	hitsTH, err := db2.SearchFTS(ctx, "org-a", fixtureBodyTH, 10)
	if err != nil || len(hitsTH) != 1 {
		t.Fatalf("SearchFTS TH after reopen failed: hits=%+v err=%v", hitsTH, err)
	}
	_ = db2.Close()

	// Wrong key must fail closed.
	wrongKey := append([]byte(nil), key...)
	wrongKey[0] ^= 0xff
	if badDB, err := Open(dbPath, wrongKey); err == nil {
		_ = badDB.Close()
		t.Fatal("wrong key unexpectedly opened encrypted database")
	}

	// Bit-flip tamper on encrypted page must fail AEAD verification.
	raw, err := os.ReadFile(dbPath)
	if err != nil || len(raw) <= headerTotalSize+64 {
		t.Fatalf("unexpected encrypted db size: len=%d err=%v", len(raw), err)
	}
	raw[headerTotalSize+40] ^= 0x01
	if err := os.WriteFile(dbPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if tamperedDB, err := Open(dbPath, key); err == nil {
		_, qErr := tamperedDB.SearchFTS(ctx, "org-a", fixtureTitleEN, 10)
		_ = tamperedDB.Close()
		if qErr == nil {
			t.Fatal("tampered encrypted database did not fail Poly1305 verification")
		}
	}
}
