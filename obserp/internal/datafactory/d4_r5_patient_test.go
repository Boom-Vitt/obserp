package datafactory

import (
	"strings"
	"testing"
	"time"
)

// D4 r5 class P: every derived value the legacy HDG upgrade stores (title label, summary, category and
// department nodes, prose entities) passes the patient gate first; masking alone does not decide what is kept.
func TestD4R5LegacyHDGUpgradeHoldsPatientRows(t *testing.T) {
	const patient = "ชื่อผู้ป่วย สมชาย ใจดี"
	doc := func(title, cat, dept, body string) string {
		return "# HDG-MED-09 " + title + "\n\n- หมวด: " + cat + "\n- หน่วยงาน: " + dept + "\n- แท็ก: HDG-MED-09\n\n" + body
	}
	const title, cat, dept, body = "ระเบียบการส่งต่อเวชระเบียน", "เวชระเบียน", "ฝ่ายเวชระเบียน", "ให้ใช้แบบฟอร์ม MR-01 อนุมัติโดยหัวหน้าฝ่าย"
	rows := []struct {
		name    string
		content string
		held    bool
	}{
		{"breaks/patient in title", doc(title+" "+patient, cat, dept, body), true},
		{"breaks/patient in category", doc(title, patient, dept, body), true},
		{"breaks/patient in department", doc(title, cat, patient, body), true},
		{"breaks/patient in body", doc(title, cat, dept, body+" ส่งต่อ "+patient), true},
		{"breaks/citizen ID in body", doc(title, cat, dept, body+" เลขบัตร "+gatePatientID), true},
		{"holds/clean HDG doc keeps its Thai view", doc(title, cat, dept, body), false},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			s := NewStore(safeTempDir(t))
			defer func() { _ = s.Close() }()
			db, err := s.openGraphDB()
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC().Format(time.RFC3339)
			if _, err := db.Exec(`INSERT INTO gv_nodes(id, kind, label, path, summary, content, updated_at, owner_legacy) VALUES ('file:med09', 'file', 'HDG-MED-09.md', '/nonexistent/HDG-MED-09.md', '', ?, ?, 1)`, row.content, now); err != nil {
				t.Fatal(err)
			}
			root := safeTempDir(t)
			confirmTestPipelineRoots(t, t.Context(), s, root)
			if r, err := s.RunWorkflowPipeline(ViewAs(t.Context(), false), PipelineOptions{HomeDir: safeTempDir(t), Roots: []string{root}, IncludeDisk: true}); err != nil || r.Status != "completed" {
				t.Fatalf("run: status=%s err=%v %s", r.Status, err, r.Error)
			}
			var label, summary string
			if err := db.QueryRow(`SELECT label, summary FROM gv_nodes WHERE id='file:med09'`).Scan(&label, &summary); err != nil {
				t.Fatal(err)
			}
			var derived int
			_ = db.QueryRow(`SELECT COUNT(*) FROM gv_nodes WHERE id != 'file:med09' AND owner_legacy = 1`).Scan(&derived)
			if row.held {
				var leaked int
				_ = db.QueryRow(`SELECT COUNT(*) FROM gv_nodes WHERE id != 'file:med09' AND (label || summary || content) LIKE '%สมชาย%'`).Scan(&leaked)
				if label != "HDG-MED-09.md" || summary != "" || derived != 0 || leaked != 0 {
					t.Fatalf("patient row stored derived values: label=%q summary=%q derived=%d leaked=%d", label, summary, derived, leaked)
				}
				return
			}
			if !strings.HasPrefix(label, title) || derived == 0 {
				t.Fatalf("clean row lost its Thai view: label=%q summary=%q derived=%d", label, summary, derived)
			}
		})
	}
}
