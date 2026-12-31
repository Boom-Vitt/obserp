package datafactory

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// D4 r4 class A: a run with summarization off never replaces a shared [AI] summary, whatever kind
// of hub the edited document feeds (folder hub, Thai category hub, or none).
func TestSummaryOffKeepsAISummaries(t *testing.T) {
	const thaiDoc = "# HDG-FIN-01 ระเบียบการเบิกจ่ายเงินสดย่อย\n\n- หมวด: การเงินและบัญชี\n- หน่วยงาน: ฝ่ายการเงินและบัญชี\n- แท็ก: HDG-FIN-01\n\nให้ใช้แบบฟอร์ม FIN-PC-01 อนุมัติโดยผู้อำนวยการฝ่าย\n"
	edit := func(name, body string) func(t *testing.T, dir string) {
		return func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	forms := []struct {
		name string
		edit func(t *testing.T, dir string)
	}{
		{"ordinary file edited", edit("readme.txt", "ordinary folder notes, edited\n")},
		{"structured Thai document edited", edit("HDG-FIN-01.md", thaiDoc+"\nแก้ไขเพิ่มเติม: ใช้กับทุกหน่วยงาน\n")},
		{"structured Thai document added to the category", edit("HDG-FIN-03.md", "# HDG-FIN-03 ระเบียบการคืนเงินทดรองจ่าย\n\n- หมวด: การเงินและบัญชี\n- หน่วยงาน: ฝ่ายการเงินและบัญชี\n- แท็ก: HDG-FIN-03\n\nคืนเงินภายในสิบห้าวัน\n")},
		{"nothing edited", nil},
	}
	for _, f := range forms {
		t.Run("breaks/"+f.name, func(t *testing.T) {
			store, dir, run := summaryKeepFixture(t, thaiDoc)
			n := 0
			run(func(_ context.Context, _, _ string) (string, error) {
				n++
				return fmt.Sprintf("สรุปชุมชน %d", n), nil
			})
			before := aiSummaries(t, store)
			if len(before) < 2 {
				t.Fatalf("fixture must give a folder hub and a category hub [AI] summaries, got %v", before)
			}
			if f.edit != nil {
				f.edit(t, dir)
			}
			run(nil)
			after := aiSummaries(t, store)
			for id, sum := range before {
				if after[id] != sum {
					t.Errorf("%s: [AI] summary %q replaced by %q", id, sum, after[id])
				}
			}
		})
	}

	t.Run("holds/summarization on replaces the summary of an edited hub", func(t *testing.T) {
		store, dir, run := summaryKeepFixture(t, thaiDoc)
		run(func(_ context.Context, _, _ string) (string, error) { return "สรุปรอบแรก", nil })
		edit("HDG-FIN-01.md", thaiDoc+"\nแก้ไข\n")(t, dir)
		run(func(_ context.Context, _, _ string) (string, error) { return "สรุปรอบสอง", nil })
		for id, sum := range aiSummaries(t, store) {
			if sum != "[AI] สรุปรอบสอง" {
				t.Errorf("%s kept %q after a summarizing run", id, sum)
			}
		}
	})
	t.Run("holds/a legacy [AI] summary is not carried into the shared row", func(t *testing.T) {
		store, _, run := summaryKeepFixture(t, thaiDoc)
		run(nil)
		db, err := store.openGraphDB()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`UPDATE gv_nodes SET owner_legacy = 1, summary = '[AI] legacy owner summary' WHERE kind = 'community'`); err != nil {
			t.Fatal(err)
		}
		run(nil)
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM gv_nodes WHERE summary = '[AI] legacy owner summary' AND owner_legacy = 0`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Fatalf("%d legacy [AI] summaries carried into shared hubs", n)
		}
	})
}

func summaryKeepFixture(t *testing.T, thaiDoc string) (*Store, string, func(func(context.Context, string, string) (string, error))) {
	t.Helper()
	ctx := context.Background()
	dir := filepath.Join(safeTempDir(t), "docs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"readme.txt":    "ordinary folder notes for the shared hub\n",
		"HDG-FIN-01.md": thaiDoc,
		"HDG-FIN-02.md": "# HDG-FIN-02 อำนาจอนุมัติวงเงินจัดซื้อ\n\n- หมวด: การเงินและบัญชี\n- หน่วยงาน: ฝ่ายการเงินและบัญชี\n- แท็ก: HDG-FIN-02\n\nเกินวงเงินให้ผู้อำนวยการพิจารณา\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	store := NewStore(safeTempDir(t))
	t.Cleanup(func() { _ = store.Close() })
	confirmTestPipelineRoots(t, ctx, store, dir)
	return store, dir, func(sum func(context.Context, string, string) (string, error)) {
		t.Helper()
		opts := PipelineOptions{HomeDir: safeTempDir(t), Roots: []string{dir}, IncludeDisk: true, SummarizeFunc: sum}
		if sum != nil {
			opts.SummarizeTopN = 6
		}
		if r, err := store.RunWorkflowPipeline(ViewAs(ctx, false), opts); err != nil || r.Status != "completed" {
			t.Fatalf("run: status=%s err=%v %s", r.Status, err, r.Error)
		}
	}
}

func aiSummaries(t *testing.T, store *Store) map[string]string {
	t.Helper()
	db, err := store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	rows, err := db.Query(`SELECT id, summary FROM gv_nodes WHERE kind = 'community' AND owner_legacy = 0 AND summary LIKE '[AI] %'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, s string
		if err := rows.Scan(&id, &s); err != nil {
			t.Fatal(err)
		}
		out[id] = s
	}
	return out
}
