package main

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/google/uuid"
)

// A knowledge learn screens the visible pending notes, but only indexes the matched revision.
// A chunk holding patient data is never sent to the embedder; its note stays stored, the clean learned note
// is embedded, and the refused chunks are counted on the learned row with the Thai notice (D3h).
func TestLearnIndexScreensEachChunk(t *testing.T) {
	t.Parallel()
	env := testEnv()
	var mu sync.Mutex
	var sent []string
	kbStubEmbedder(t, env, func(_ context.Context, in []string) bool {
		mu.Lock()
		sent = append(sent, in...)
		mu.Unlock()
		return true
	})
	tmp := t.TempDir()
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataFactoryDir: filepath.Join(tmp, "store"), DataFactorySourceHome: filepath.Join(tmp, "home")})
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	kbWaitFor(t, 10*time.Second, "the start-up KB indexing", func() bool { return kbAllPublishedIndexed(rt) })

	kbNote := uuid.NewString()
	rt.memERP.mu.Lock()
	rt.memERP.tables["notes"] = append(rt.memERP.tables["notes"], erpwire.Row{
		"id": kbNote, "org_id": fixtureOrgID, "title": "ส่งต่อหอผู้ป่วยใน AN 651187", "tags": "ward", "visibility": "workspace",
		"author_id": fixtureUserID, "created_at": "2026-12-12T01:00:00Z",
	}, erpwire.Row{
		"id": uuid.NewString(), "org_id": fixtureOrgID, "title": "Another revision still pending", "visibility": "workspace",
		"author_id": fixtureUserID, "created_at": "2026-12-12T01:01:00Z",
	})
	rt.memERP.mu.Unlock()
	mu.Lock()
	sent = nil
	mu.Unlock()

	client := &http.Client{Timeout: 30 * time.Second}
	owner := loginFixtureDaemon(t, ts, client)
	files := map[string][]byte{"power-outage.txt": []byte("แนวทางปฏิบัติเมื่อไฟฟ้าดับ แจ้งทีมวิศวกรรมอาคารภายใน 15 นาที " + uuid.NewString())}
	if code, up := knowledgeUploadBytes(t, client, ts, owner, "", files); code != http.StatusOK || up.Added != 1 {
		t.Fatalf("upload: code=%d %+v", code, up)
	}
	settled := waitKnowledgeSettled(t, client, ts, owner).Status.Files
	if len(settled) != 1 || settled[0].State != "ready" {
		t.Fatalf("want one ready row, got %+v", settled)
	}

	mu.Lock()
	defer mu.Unlock()
	learned := false
	for _, s := range sent {
		if strings.Contains(s, "Another revision still pending") {
			t.Error("a learn indexed an unrelated revision")
		}
		if strings.Contains(s, "651187") {
			t.Errorf("a KB note chunk with an admission number reached the embedder: %q", s)
		}
		learned = learned || strings.Contains(s, settled[0].NoteID)
	}
	if !learned {
		t.Errorf("the learned note was not embedded: %q", sent)
	}
	if !strings.Contains(settled[0].ReasonTH, "1 ส่วน") || !strings.Contains(settled[0].ReasonTH, "ข้อมูลระบุตัวผู้ป่วย") {
		t.Errorf("refused chunk not counted on the learned row: %q", settled[0].ReasonTH)
	}
	rt.memERP.mu.RLock()
	defer rt.memERP.mu.RUnlock()
	kept := false
	for _, n := range rt.memERP.tables["notes"] {
		kept = kept || stringValue(n["id"]) == kbNote
	}
	if !kept {
		t.Error("the KB note itself was removed")
	}
}
