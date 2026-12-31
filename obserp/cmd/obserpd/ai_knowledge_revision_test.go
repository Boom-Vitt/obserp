package main

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

func startKnowledgeRevisionFixture(t *testing.T) (*daemonRuntime, *httptest.Server, *http.Cookie) {
	t.Helper()
	env := testEnv()
	kbNoModel(t, env)
	root := t.TempDir()
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataFactoryDir: filepath.Join(root, "store"), DataFactorySourceHome: filepath.Join(root, "home")})
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	ts.Client().Timeout = 20 * time.Second
	owner := loginFixtureDaemon(t, ts, ts.Client())
	if knowledgeGet(t, ts.Client(), ts, owner, "GET", "/api/v2/ai/knowledge", nil) != 200 {
		t.Fatal("open knowledge")
	}
	return rt, ts, owner
}

func TestAIKnowledgeReviewCounts(t *testing.T) {
	rt, ts, owner := startKnowledgeRevisionFixture(t)
	var calls atomic.Int32
	rt.photoReviewer = func(context.Context, erpwire.Actor, []byte, bool) (photoReview, error) {
		if calls.Add(1)%2 == 1 {
			return photoReview{}, errPhotoReviewUnavailable
		}
		return photoReview{Kind: "document", Summary: "Receipt", Text: "ใบเสร็จรับเงิน\nเลขประจำตัวผู้เสียภาษี 1100700000009\nSubtotal 100.00"}, nil
	}
	var writes atomic.Int32
	rt.dataFactory.WithCASWriter(func(context.Context, string, string, string, []byte) error { writes.Add(1); return nil })
	const down = "attachment_review_unavailable"
	const invalid = "knowledge_fields_unverified"
	for _, tc := range []struct {
		names []string
		code  int
		issue string
	}{
		{[]string{"desk.png"}, 503, down},
		{[]string{"bill.png"}, 422, invalid},
		{[]string{"first.txt", "desk.png", "bill.png", "copy.txt", "last.txt", "blocked.txt", "skip.exe"}, 200, ""},
	} {
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		if err := mw.WriteField("folder", "office/guide"); err != nil {
			t.Fatal(err)
		}
		for _, name := range tc.names {
			w, err := mw.CreateFormFile("file", name)
			if err != nil {
				t.Fatal(err)
			}
			raw := []byte("Annual maintenance handbook page one")
			switch name {
			case "desk.png", "bill.png":
				raw = makeCrispScanImage(t, false, 2)
			case "blocked.txt":
				raw = []byte("HN 651187")
			case "last.txt":
				raw = []byte("Annual maintenance handbook page two")
			}
			if _, err = w.Write(raw); err != nil {
				t.Fatal(err)
			}
		}
		if err := mw.Close(); err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest("POST", ts.URL+"/api/v2/ai/knowledge", &b)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("Origin", ts.URL)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.AddCookie(owner)
		res, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body := readAllClose(t, res)
		var got struct {
			Added, Duplicate, Held, Skipped int
			Error                           string
			Issues                          map[string]int `json:"review_issues"`
		}
		if json.Unmarshal(body, &got) != nil || res.StatusCode != tc.code || got.Error != tc.issue || bytes.Contains(body, []byte("1100700000009")) {
			t.Errorf("status=%d want=%d counts=%+v", res.StatusCode, tc.code, got)
		}
		if tc.issue != "" {
			if got.Issues[tc.issue] != 1 || writes.Load() != 0 {
				t.Errorf("refusal=%+v writes=%d", got, writes.Load())
			}
			continue
		}
		if got.Added != 2 || got.Duplicate != 1 || got.Held != 1 || got.Skipped != 1 || got.Issues[down] != 1 || got.Issues[invalid] != 1 || writes.Load() != 2 {
			t.Fatalf("mixed response=%+v writes=%d", got, writes.Load())
		}
	}
	st := waitKnowledgeSettled(t, ts.Client(), ts, owner).Status
	if st.Documents != 2 || len(st.Files) != 2 || st.Files[0].Source != "office/guide" {
		t.Fatalf("files never indexed: %+v", st)
	}
}

func TestAIKnowledgeConcurrentUpload(t *testing.T) {
	for _, change := range []string{"replace", "restrict"} {
		t.Run(change, func(t *testing.T) {
			replace := change == "replace"
			rt, ts, owner := startKnowledgeRevisionFixture(t)
			employee := kbLogin(t, ts, ts.Client(), fixtureKBEmployeeEmail)
			blocked, resume := make(chan struct{}), make(chan struct{})
			var calls atomic.Int32
			rt.knowledgeOCR = func(ctx context.Context, _ string, page int, _ []byte) (datafactory.PageOCRResult, error) {
				count := calls.Add(1)
				if count == 2 {
					close(blocked)
					select {
					case <-resume:
					case <-ctx.Done():
						return datafactory.PageOCRResult{}, ctx.Err()
					}
				}
				text := "NewMaintenance confirmed office lamp inventory"
				if count <= 2 {
					text = "OldMaintenance superseded office desk inventory"
				}
				return datafactory.PageOCRResult{Text: text}, nil
			}
			pdf := makeScannedPDFBytes(t, [][]byte{makeCrispScanImage(t, true, 1), makeCrispScanImage(t, true, 2)})
			upload := func(role string) knowledgeResponse {
				code, out := knowledgeUploadBytes(t, ts.Client(), ts, owner, role, map[string][]byte{"inventory.pdf": pdf})
				if code != 200 {
					t.Fatalf("upload=%d", code)
				}
				return out
			}
			func() {
				defer close(resume)
				if upload("").Added != 1 {
					t.Fatal("initial upload")
				}
				select {
				case <-blocked:
				case <-time.After(8 * time.Second):
					t.Fatal("second page not reached")
				}
				if replace {
					pdf = makeScannedPDFBytes(t, [][]byte{makeCrispScanImage(t, true, 3)})
				}
				out := upload("accountant")
				if replace && out.Added != 1 || !replace && out.Duplicate != 1 {
					t.Fatalf("change=%+v", out)
				}
			}()
			settled := waitKnowledgeSettled(t, ts.Client(), ts, owner).Status
			if settled.Documents != 1 || len(settled.Files) != 1 || settled.Files[0].Role != "accountant" {
				t.Fatalf("unexpected files: %+v", settled.Files)
			}
			accountant := kbLogin(t, ts, ts.Client(), "accountant@creamledger.local")
			var allowed knowledgeSearchResponse
			if knowledgeGet(t, ts.Client(), ts, accountant, "GET", "/api/v2/ai/knowledge/search?q=NewMaintenance", &allowed) != 200 ||
				len(allowed.Hits) == 0 || allowed.Hits[0].ArticleID != settled.Files[0].NoteID {
				t.Error("accountant cannot find the current note")
			}
			for _, q := range []string{"OldMaintenance", "NewMaintenance"} {
				var sr knowledgeSearchResponse
				if knowledgeGet(t, ts.Client(), ts, employee, "GET", "/api/v2/ai/knowledge/search?q="+q, &sr) != 200 {
					t.Fatal("search")
				}
				for _, hit := range sr.Hits {
					if hit.Kind == "document" {
						t.Errorf("staff can read %s", q)
					}
				}
			}
			rt.memERP.mu.Lock()
			defer rt.memERP.mu.Unlock()
			for _, n := range rt.memERP.tables["notes"] {
				if strings.Contains(stringValue(n["tags"]), "OldMaintenance") {
					t.Error("stale note stored")
				}
			}
			for _, a := range rt.memERP.tables["knowledge_document_acls"] {
				if a["source_id"] == settled.Files[0].NoteID && a["visibility"] == "module_scoped" {
					return
				}
			}
			t.Error("missing restricted note ACL")
		})
	}
}
