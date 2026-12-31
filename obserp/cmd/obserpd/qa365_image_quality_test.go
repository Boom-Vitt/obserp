package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
)

func TestQA365ImageKnowledgeReviewRow(t *testing.T) {
	env := testEnv()
	const model = "qwen3-9b-gguf"
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			writeOpenAIModels(w, model)
			return
		}
		readOpenAIChat(r)
		writeOpenAIReply(w, true, "สายลม")
	}))
	defer stub.Close()
	env.AIProvider, env.AIBaseURL = "llamacpp", stub.URL
	tmp := t.TempDir()
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataFactoryDir: filepath.Join(tmp, "store"), DataFactorySourceHome: filepath.Join(tmp, "home")})
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	const suffix = "\nเลขงาน: ART-378\nวันที่: 11 มีนาคม 2030"
	rt.dfJobMu.Lock()
	rt.knowledgeOCR = func(_ context.Context, name string, _ int, _ []byte) (datafactory.PageOCRResult, error) {
		r := datafactory.PageOCRResult{Text: "ชื่อนิทรรศการ: สายลม" + suffix}
		if name == "conflict.png" {
			r.Independent = "ชื่อนิทรรศการ: แสงแดด" + suffix
		}
		return r, nil
	}
	rt.dfJobMu.Unlock()
	client := &http.Client{Timeout: 30 * time.Second}
	owner := loginFixtureDaemon(t, ts, client)
	files := map[string][]byte{"conflict.png": makeCrispScanImage(t, false, 31), "single.png": makeCrispScanImage(t, false, 32)}
	if code, up := knowledgeUploadBytes(t, client, ts, owner, "", files); code != http.StatusOK || up.Added != 2 {
		t.Fatalf("upload: %d %+v", code, up)
	}
	s := waitKnowledgeSettled(t, client, ts, owner).Status
	if len(s.Files) != 2 || s.Documents != 1 {
		t.Errorf("expected only the single read to be learned, got %d rows and %d documents", len(s.Files), s.Documents)
	}
	for _, f := range s.Files {
		switch f.Name {
		case "conflict.png":
			if f.State != "flagged" || f.StatusTH != "ต้องตรวจสอบ" || f.NoteID != "" || f.ReasonTH != "ระงับการนำเข้าภาพนี้ไว้เพราะผลอ่านสองครั้งไม่ตรงกัน กรุณาตรวจสอบต้นฉบับหรือใช้ภาพที่ชัดขึ้น" {
				t.Errorf("unsafe review row: %+v", f)
			}
		case "single.png":
			ask := kbAsk(t, ts, client, owner, "ชื่อนิทรรศการ ART-378", "")
			if !kbCites(ask, f.NoteID) || !strings.Contains(ask.Answer, "OCR ยังไม่ยืนยัน") || !ask.Saved {
				t.Errorf("KB response: %+v", ask)
			}
			if rt.unconfirmedNotes("unrelated")[f.NoteID] {
				t.Error("cross-organization OCR marking")
			}
			id, _, _ := rewindConversation(t, rt, ts, client, owner)
			live := eAnswer(d1Chat(t, client, ts.URL, owner, map[string]any{"conversation_id": id, "message": "ชื่อนิทรรศการ ART-378 คืออะไร", "model": model, "scope": "erp", "use_tools": false, "use_rag": true, "use_memory": false}))
			_, saved, _ := storedConversation(rt, id)
			if !strings.Contains(live, "สายลม") || !strings.Contains(live, "OCR ยังไม่ยืนยัน") || len(saved) < 2 || saved[len(saved)-1] != live {
				t.Errorf("missing OCR uncertainty %q %q", live, saved)
			}
			if f.State != "ready" || f.NoteID == "" || !strings.Contains(f.KindLabel, "ยังไม่ยืนยัน") {
				t.Errorf("missing uncertainty badge: %+v", f)
			}
		default:
			t.Errorf("unexpected file %q", f.Name)
		}
	}
}

func TestQA365ImageNumericUncertainty(t *testing.T) {
	const form = "แบบบันทึกกิจกรรมประจำสัปดาห์\nสถานที่: อาคารกลาง\n"
	for _, tc := range []struct{ name, a, b string }{
		{"date", "วันที่: 1 12 2030", "วันที่: 11 2 2030"},
		{"amount", "ค่าห้อง 1 500 บาท", "ค่าห้อง 15 00 บาท"},
		{"lines", "ค่าห้อง 100\n50 บาท", "ค่าห้อง 10\n050 บาท"},
		{"decimal", "ค่าห้อง 1 5.00", "ค่าห้อง 15.00"},
		{"row_order", "100\n7", "7\n100"},
		{"split_reference", "ชื่อกิจกรรม: เดินชมดาว\nหน้า 1 2 3", "ชื่อกิจกรรม: เดินชมดอย\nหน้า 1 2 3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := testEnv()
			kbNoModel(t, env)
			tmp := t.TempDir()
			rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataFactoryDir: filepath.Join(tmp, "store"), DataFactorySourceHome: filepath.Join(tmp, "home")})
			if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
				t.Fatal(err)
			}
			reads := map[string]datafactory.PageOCRResult{
				"forward.png": {Text: form + tc.a, Independent: form + tc.b},
				"reverse.png": {Text: form + tc.b, Independent: form + tc.a},
			}
			rt.dfJobMu.Lock()
			rt.knowledgeOCR = func(_ context.Context, name string, _ int, _ []byte) (datafactory.PageOCRResult, error) {
				return reads[name], nil
			}
			rt.dfJobMu.Unlock()
			client := &http.Client{Timeout: 30 * time.Second}
			owner := loginFixtureDaemon(t, ts, client)
			files := map[string][]byte{"forward.png": makeCrispScanImage(t, false, 31), "reverse.png": makeCrispScanImage(t, false, 32)}
			if code, up := knowledgeUploadBytes(t, client, ts, owner, "", files); code != http.StatusOK || up.Added != 2 {
				t.Fatalf("upload: %d %+v", code, up)
			}
			s := waitKnowledgeSettled(t, client, ts, owner).Status
			if len(s.Files) != 2 || s.Documents != 2 {
				t.Errorf("expected two unconfirmed notes, got %d rows and %d documents", len(s.Files), s.Documents)
			}
			for _, f := range s.Files {
				if f.State != "ready" || f.NoteID == "" || f.ReasonTH != "" || !strings.Contains(f.KindLabel, "OCR ยังไม่ยืนยัน") {
					t.Errorf("expected ready row with uncertainty badge: %+v", f)
				}
				var art struct{ Body string }
				if f.NoteID != "" {
					if code := knowledgeGet(t, client, ts, owner, http.MethodGet, "/api/v2/kb/articles/"+f.NoteID, &art); code != http.StatusOK || art.Body != reads[f.Name].Text {
						t.Errorf("%s: article status %d, body %q", f.Name, code, art.Body)
					}
				}
			}
		})
	}
}
