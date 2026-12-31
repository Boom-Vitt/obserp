package harnessdb

import (
	"context"
	"path/filepath"
	"testing"
)

func TestDeleteByOrgPrefix(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "prefix.sqlite")
	key := make([]byte, MasterKeySize)
	for i := range key {
		key[i] = byte(31 + i)
	}

	ctx := context.Background()
	db, err := Open(dbPath, key)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = db.Close() }()

	records := []MemoryRecord{
		{ID: "m1", OrgID: "bot_mem:org1:bot1:shared", Title: "bot_shared:fact", Body: "AlphaTargetToken shared fact"},
		{ID: "m2", OrgID: "bot_mem:org1:bot1:u:userA", Title: "user_private:fact", Body: "AlphaTargetToken userA private"},
		{ID: "m3", OrgID: "bot_mem:org1:bot1:u:userB", Title: "user_private:fact", Body: "AlphaTargetToken userB private"},
		{ID: "m4", OrgID: "bot_mem:org1:bot2:shared", Title: "bot_shared:fact", Body: "AlphaTargetToken other bot"},
		{ID: "m5", OrgID: "bot_mem:org2:bot1:shared", Title: "bot_shared:fact", Body: "AlphaTargetToken other org"},
		{ID: "m6", OrgID: "mem:org1:userA", Title: "legacy:fact", Body: "AlphaTargetToken legacy user memory"},
	}
	for _, rec := range records {
		if err := db.SaveMemory(ctx, rec); err != nil {
			t.Fatalf("SaveMemory(%s) failed: %v", rec.ID, err)
		}
	}

	// Guard: empty or invalid prefixes MUST be rejected without wiping anything.
	for _, bad := range []string{"", "   ", "bot_mem:", "bot_mem:org1:", "bot_mem:org1:bot1", "%", "mem:"} {
		if err := db.DeleteByOrgPrefix(ctx, bad); err == nil {
			t.Fatalf("DeleteByOrgPrefix(%q) expected error, got nil", bad)
		}
	}
	if hits, err := db.SearchFTS(ctx, "bot_mem:org1:bot1:shared", "AlphaTargetToken", 10); err != nil || len(hits) != 1 {
		t.Fatalf("rejected prefix unexpectedly deleted data: hits=%+v err=%v", hits, err)
	}

	// Valid bot_mem:<org>:<bot>: prefix purges shared + every user's private slice for bot1 only.
	if err := db.DeleteByOrgPrefix(ctx, "bot_mem:org1:bot1:"); err != nil {
		t.Fatalf("DeleteByOrgPrefix valid prefix failed: %v", err)
	}

	for _, purgedNS := range []string{
		"bot_mem:org1:bot1:shared",
		"bot_mem:org1:bot1:u:userA",
		"bot_mem:org1:bot1:u:userB",
	} {
		if hits, err := db.SearchFTS(ctx, purgedNS, "AlphaTargetToken", 10); err != nil || len(hits) != 0 {
			t.Fatalf("expected namespace %q purged from FTS5, got hits=%+v err=%v", purgedNS, hits, err)
		}
	}

	// Unrelated bot, unrelated org, and legacy memory must survive intact.
	for _, keptNS := range []string{
		"bot_mem:org1:bot2:shared",
		"bot_mem:org2:bot1:shared",
		"mem:org1:userA",
	} {
		if hits, err := db.SearchFTS(ctx, keptNS, "AlphaTargetToken", 10); err != nil || len(hits) != 1 {
			t.Fatalf("expected namespace %q preserved, got hits=%+v err=%v", keptNS, hits, err)
		}
	}
}
