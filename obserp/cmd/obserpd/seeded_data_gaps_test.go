package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
)

func TestDriveActiveVersionStaysUntrashed(t *testing.T) {
	spec := compatTableRegistry["drive_files"]
	for _, stamp := range []any{nil, "2026-12-04T08:00:00Z"} {
		row := projectRowFromPG("drive_files", spec, []string{"trashed_at"}, erpwire.Row{"trashed_at": stamp}, nil)
		if got, ok := row["trashed_at"]; !ok || got != stamp {
			t.Fatalf("trash state changed: %v -> %v", stamp, got)
		}
	}
}

func TestPGCompatDriveVersionAndMeetingParticipants(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	actor := compatTestActor(t, now)
	ctx := context.Background()

	rec := &recordingStore{
		selectRows: []erpwire.Row{{
			"id":         "d1",
			"org_id":     actor.OrgID(),
			"name":       "PND53-Nov2026.pdf",
			"created_at": "2026-11-25T01:00:00Z",
			"drive_file_versions": []any{
				map[string]any{"version": json.Number("1"), "content_type": "text/plain", "size_bytes": json.Number("128"), "created_at": "2026-11-25T01:00:00Z"},
				map[string]any{"version": json.Number("2"), "content_type": "application/pdf", "size_bytes": json.Number("184320"), "created_at": "2026-11-26T09:30:00Z"},
			},
		}},
	}
	var driveSel erpwire.Selection
	err := newPGCompatStore(rec).Read(ctx, actor, func(tx erpwire.ReadTx) error {
		var qErr error
		driveSel, qErr = tx.Select(ctx, erpwire.Select{
			Table:   "drive_files",
			Columns: compatTableRegistry["drive_files"].orderedLogical,
		})
		return qErr
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.lastSelect.Relations) != 1 || rec.lastSelect.Relations[0].Table != "drive_file_versions" {
		t.Fatalf("expected drive_file_versions relation, got %+v", rec.lastSelect.Relations)
	}
	if len(driveSel.Rows) != 1 || driveSel.Rows[0]["mime_type"] != "application/pdf" ||
		driveSel.Rows[0]["size_bytes"] != int64(184320) || driveSel.Rows[0]["updated_at"] != "2026-11-26T09:30:00Z" {
		t.Fatalf("unexpected drive_files projection: %+v", driveSel.Rows)
	}

	rec.selectRows = []erpwire.Row{{
		"id":              "m1",
		"org_id":          actor.OrgID(),
		"title":           "Morning Huddle",
		"scheduled_start": "2026-12-07T09:00:00+07:00",
		"status":          "scheduled",
		"video_meeting_participants": []any{
			map[string]any{"user_id": "u1"},
			map[string]any{"user_id": "u2"},
			map[string]any{"user_id": "u3"},
		},
	}}
	var meetSel erpwire.Selection
	err = newPGCompatStore(rec).Read(ctx, actor, func(tx erpwire.ReadTx) error {
		var qErr error
		meetSel, qErr = tx.Select(ctx, erpwire.Select{
			Table:   "meetings",
			Columns: compatTableRegistry["meetings"].orderedLogical,
		})
		return qErr
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.lastSelect.Relations) != 1 || rec.lastSelect.Relations[0].Table != "video_meeting_participants" {
		t.Fatalf("expected video_meeting_participants relation, got %+v", rec.lastSelect.Relations)
	}
	if len(meetSel.Rows) != 1 || meetSel.Rows[0]["attendees_count"] != 3 {
		t.Fatalf("unexpected meetings projection: %+v", meetSel.Rows)
	}
}

func TestSeededDataGapsNativePostgres(t *testing.T) {
	t.Parallel()
	ctx, tdb, db := startCRMTestPostgres(t)

	orgA := "d0a10000-0000-4000-8000-000000000001"
	orgB := "d0a10000-0000-4000-8000-000000000002"
	ownerA := "d0a10000-0000-4000-8000-000000000010"
	memberA := "d0a10000-0000-4000-8000-000000000011"
	reqA := "d0a10000-0000-4000-8000-000000000012"
	ownerB := "d0a10000-0000-4000-8000-000000000020"

	password := uuid.NewString()
	passHash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for _, o := range [][2]string{{orgA, "Seeded Gaps Alpha"}, {orgB, "Seeded Gaps Beta"}} {
		exec(`INSERT INTO public.organizations(id, name, slug) VALUES($1::uuid, $2, $1)`, o[0], o[1])
	}
	users := []struct{ id, email, org, role string }{
		{ownerA, "gaps-ownera@synthetic.invalid", orgA, "owner"},
		{memberA, "gaps-membera@synthetic.invalid", orgA, "member"},
		{reqA, "gaps-reqa@synthetic.invalid", orgA, "member"},
		{ownerB, "gaps-ownerb@synthetic.invalid", orgB, "owner"},
	}
	for _, u := range users {
		exec(`INSERT INTO auth.users(id, email, encrypted_password, email_confirmed_at, raw_user_meta_data)
			VALUES($1::uuid, $2, $3, now(), '{"segment":"individual"}'::jsonb)`, u.id, u.email, passHash)
		exec(`INSERT INTO public.memberships(org_id, user_id, role) VALUES($1::uuid, $2::uuid, $3::public.role_enum)`, u.org, u.id, u.role)
	}
	// reqA has dept_requester (leave:RC, no drive:access). memberA keeps built-in member (drive:access, unshared files hidden).
	exec(`INSERT INTO public.org_sites(org_id, site_code, name) VALUES($1::uuid, 'HQ', 'Headquarters')`, orgA)
	exec(`INSERT INTO public.hospital_department_catalog(org_id, department_code, name) VALUES($1::uuid, 'OPS', 'Operations')`, orgA)
	exec(`DELETE FROM public.user_roles WHERE org_id=$1::uuid AND user_id=$2::uuid`, orgA, reqA)
	exec(`INSERT INTO public.user_roles(org_id, user_id, role_key) VALUES($1::uuid, $2::uuid, 'dept_requester')`, orgA, reqA)
	draftTx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = draftTx.Rollback(ctx) }()
	if _, err := draftTx.Exec(ctx, `SELECT set_config('request.jwt.claim.sub', $1, true)`, memberA); err != nil {
		t.Fatal(err)
	}
	if _, err := draftTx.Exec(ctx, `INSERT INTO public.staff_role_bindings(org_id, user_id, role_key, site_codes, department_codes, approval_limit_satang)
		VALUES($1::uuid, $2::uuid, 'dept_requester', '{HQ}', '{OPS}', 0)`, orgA, reqA); err != nil {
		t.Fatal(err)
	}
	if err := draftTx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT set_config('request.jwt.claim.sub', $1, true)`, ownerA); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE public.staff_role_bindings SET active=true, approved_by=$3::uuid
		WHERE org_id=$1::uuid AND user_id=$2::uuid AND role_key='dept_requester'`, orgA, reqA, ownerA); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	// 1. Seed Drive files: private unshared file (2 versions) + shared file.
	privFolderID := "d0a10000-0000-4000-8000-000000000101"
	privFileID := "d0a10000-0000-4000-8000-000000000102"
	privV1ID := "d0a10000-0000-4000-8000-000000000103"
	privV2ID := "d0a10000-0000-4000-8000-000000000104"
	sharedFileID := "d0a10000-0000-4000-8000-000000000105"
	sharedVerID := "d0a10000-0000-4000-8000-000000000106"

	v1Bytes := []byte("draft v1 note")
	v2Bytes := []byte("%PDF-1.4\n1 0 obj\n<< /Title (Seeded Report) >>\nendobj\n")
	sharedBytes := []byte("shared,csv\n1,2\n")
	sumHex := func(b []byte) string {
		s := sha256.Sum256(b)
		return hex.EncodeToString(s[:])
	}
	attachDir := filepath.Join(tdb.dataDir, "attachments")
	if err := os.MkdirAll(attachDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for id, content := range map[string][]byte{privV1ID: v1Bytes, privV2ID: v2Bytes, sharedVerID: sharedBytes} {
		if err := os.WriteFile(filepath.Join(attachDir, id), content, 0o400); err != nil {
			t.Fatal(err)
		}
	}

	exec(`INSERT INTO public.drive_folders(id, org_id, name, created_by) VALUES($1::uuid, $2::uuid, 'Private Vault', $3::uuid)`, privFolderID, orgA, ownerA)
	exec(`INSERT INTO public.drive_files(id, org_id, folder_id, name, created_by) VALUES($1::uuid, $2::uuid, $3::uuid, 'Policy-v2.pdf', $4::uuid)`, privFileID, orgA, privFolderID, ownerA)
	exec(`INSERT INTO public.drive_files(id, org_id, folder_id, name, created_by) VALUES($1::uuid, $2::uuid, NULL, 'Shared.csv', $3::uuid)`, sharedFileID, orgA, ownerA)
	exec(`INSERT INTO public.drive_shares(org_id, file_id, user_id, permission, created_by) VALUES($1::uuid, $2::uuid, $3::uuid, 'view', $4::uuid)`, orgA, sharedFileID, memberA, ownerA)

	// Insert drive_file_versions with authenticated claims so guard_drive_version sets sequential versions cleanly.
	insertVersion := func(verID, fileID string, content []byte, ctype string) {
		t.Helper()
		vtx, err := db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = vtx.Rollback(ctx) }()
		if _, err := vtx.Exec(ctx, `SELECT set_config('request.jwt.claims', $1, true)`,
			fmt.Sprintf(`{"sub":%q,"role":"authenticated","aal":"aal2"}`, ownerA)); err != nil {
			t.Fatal(err)
		}
		if _, err := vtx.Exec(ctx, `INSERT INTO public.drive_file_versions(id, org_id, file_id, size_bytes, content_type, sha256, created_by)
			VALUES($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7::uuid)`,
			verID, orgA, fileID, len(content), ctype, sumHex(content), ownerA); err != nil {
			t.Fatalf("insert drive_file_version %s: %v", verID, err)
		}
		if err := vtx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}
	insertVersion(privV1ID, privFileID, v1Bytes, "text/plain")
	insertVersion(privV2ID, privFileID, v2Bytes, "application/pdf")
	insertVersion(sharedVerID, sharedFileID, sharedBytes, "text/csv")

	// 2. Seed video meeting with 3 participants.
	meetingID := "d0a10000-0000-4000-8000-000000000201"
	exec(`INSERT INTO public.video_meetings(id, org_id, title, scheduled_start, scheduled_end, scheduled_date, status, organizer_id)
		VALUES($1::uuid, $2::uuid, 'Daily Ops Standup', '2026-12-07T09:00:00+07:00', '2026-12-07T09:30:00+07:00', '2026-12-07', 'scheduled', $3::uuid)`,
		meetingID, orgA, ownerA)
	for _, u := range []struct{ id, role string }{{ownerA, "host"}, {memberA, "attendee"}, {reqA, "attendee"}} {
		exec(`INSERT INTO public.video_meeting_participants(org_id, meeting_id, user_id, role, invited, admission_status)
			VALUES($1::uuid, $2::uuid, $3::uuid, $4, true, 'admitted')`, orgA, meetingID, u.id, u.role)
	}

	// 3. Seed 5 Thai leave types, allowance (15d), approved/pending/rejected requests, and 1 approved payslip (for #982 parity).
	execAs := func(actorID, q string, args ...any) {
		t.Helper()
		ltx, err := db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ltx.Rollback(ctx) }()
		if _, err := ltx.Exec(ctx, `SET LOCAL ROLE authenticated`); err != nil {
			t.Fatal(err)
		}
		if _, err := ltx.Exec(ctx, `SELECT set_config('request.jwt.claims', $1, true)`,
			fmt.Sprintf(`{"sub":%q,"role":"authenticated","aal":"aal2"}`, actorID)); err != nil {
			t.Fatal(err)
		}
		if _, err := ltx.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		if err := ltx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}
	qPtr := func(n int) *int { return &n }
	typeRows := []struct {
		id, name string
		quota    *int
	}{
		{"d0a10000-0000-4000-8000-000000000301", "ลาพักร้อน", nil},
		{"d0a10000-0000-4000-8000-000000000302", "ลาป่วย", qPtr(30)},
		{"d0a10000-0000-4000-8000-000000000303", "ลากิจ", qPtr(6)},
		{"d0a10000-0000-4000-8000-000000000304", "ลาคลอดบุตร", qPtr(98)},
		{"d0a10000-0000-4000-8000-000000000305", "ลาอุปสมบท", qPtr(15)},
		{"d0a10000-0000-4000-8000-000000000306", "ลาเพื่อฝึกอบรม", nil},
	}
	for _, lt := range typeRows {
		execAs(ownerA, `SELECT public.hr_leave_policy_command($1::uuid, 'save_leave_type', jsonb_build_object('id', $2::uuid, 'name', $3::text, 'active', true, 'quota_days', $4::integer))`,
			orgA, lt.id, lt.name, lt.quota)
	}
	execAs(ownerA, `SELECT public.hr_set_leave_allowance($1::uuid, $2::uuid, 2026, $3::uuid, 15)`, orgA, reqA, ownerA)

	submitAndDecide := func(reqID, start, end, typeID, status string) {
		execAs(reqA, `SELECT public.hr_submit_leave($1::uuid, $2::uuid, $3::date, 'Test leave', $4::date, false, $5::uuid)`,
			orgA, reqID, start, end, typeID)
		if status != "pending" {
			var note any
			if status == "rejected" {
				note = "Coverage needed"
			}
			execAs(ownerA, `SELECT public.hr_transition_leave($1::uuid, $2::uuid, $3, $4)`, orgA, reqID, status, note)
		}
	}
	submitAndDecide("d0a10000-0000-4000-8000-000000000401", "2026-08-03", "2026-08-04", typeRows[0].id, "approved") // 2d annual
	submitAndDecide("d0a10000-0000-4000-8000-000000000402", "2026-09-07", "2026-09-07", typeRows[1].id, "approved") // 1d sick
	submitAndDecide("d0a10000-0000-4000-8000-000000000403", "2026-10-05", "2026-10-07", typeRows[2].id, "pending")  // 3d personal
	submitAndDecide("d0a10000-0000-4000-8000-000000000404", "2026-11-02", "2026-11-02", typeRows[1].id, "rejected") // rejected sick (must not count)

	// Approved payslip for reqA to verify #982 deductions list stays intact alongside per-type leave_balances.
	runID := "d0a10000-0000-4000-8000-000000000501"
	exec(`INSERT INTO public.payroll_runs(id, org_id, kind, period_month, pay_date, social_security_bps, social_security_cap_satang, created_by)
		VALUES($1::uuid, $2::uuid, 'regular', '2026-11-01', '2026-11-25', 500, 75000, $3::uuid)`, runID, orgA, ownerA)
	exec(`INSERT INTO public.payroll_payslips(org_id, run_id, employee_id, employee_name, lines, gross_satang, deduction_satang, net_satang, employer_satang)
		VALUES($1::uuid, $2::uuid, $3::uuid, 'Requester Staff',
		'[{"type":"earning","code":"salary","label":"","amountSatang":3000000},{"type":"deduction","code":"social_security","label":"","amountSatang":75000},{"type":"deduction","code":"withholding_tax","label":"","amountSatang":20000}]'::jsonb,
		3000000, 95000, 2905000, 75000)`, orgA, runID, reqA)
	exec(`UPDATE public.payroll_runs SET status='approved', approved_by=$2::uuid, approved_at=now() WHERE id=$1::uuid`, runID, ownerA)

	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{CookieMasterKey: testDaemonKey(64)}), "")
	if err != nil {
		t.Fatalf("buildDaemon: %v", err)
	}
	defer rt.Close()
	ts := httptest.NewServer(rt.server)
	defer ts.Close()
	client := &http.Client{Timeout: 10 * time.Second}

	cookies := map[string]*http.Cookie{}
	for _, u := range users {
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{"email": u.email, "password": password}, nil)
		_ = readAllClose(t, res)
		c := findSessionCookie(res, rt.vault.Name())
		if res.StatusCode != http.StatusOK || c == nil {
			t.Fatalf("login %s failed: %d", u.email, res.StatusCode)
		}
		cookies[u.id] = c
	}

	// Verify /api/v2/workspace/drive returns real current-version mime_type and size_bytes.
	driveRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/workspace/drive", nil, cookies[ownerA])
	driveBody := readAllClose(t, driveRes)
	var driveList struct {
		Items []struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			MimeType string `json:"mime_type"`
			Size     int64  `json:"size_bytes"`
		} `json:"items"`
	}
	if driveRes.StatusCode != http.StatusOK || json.Unmarshal(driveBody, &driveList) != nil || len(driveList.Items) != 2 {
		t.Fatalf("GET /api/v2/workspace/drive = (%d, %s)", driveRes.StatusCode, driveBody)
	}
	byID := map[string]struct {
		Mime string
		Size int64
	}{}
	for _, it := range driveList.Items {
		byID[it.ID] = struct {
			Mime string
			Size int64
		}{it.MimeType, it.Size}
	}
	if byID[privFileID].Mime != "application/pdf" || byID[privFileID].Size != int64(len(v2Bytes)) {
		t.Fatalf("private file projected %+v, want pdf/%d", byID[privFileID], len(v2Bytes))
	}
	if byID[sharedFileID].Mime != "text/csv" || byID[sharedFileID].Size != int64(len(sharedBytes)) {
		t.Fatalf("shared file projected %+v, want csv/%d", byID[sharedFileID], len(sharedBytes))
	}

	// Verify download allowed for ownerA (v2 PDF) and memberA (shared CSV), refused for unshared/unpermitted/cross-org.
	dlOwner := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/workspace/drive/"+privFileID, nil, cookies[ownerA])
	dlOwnerBytes := readAllClose(t, dlOwner)
	if dlOwner.StatusCode != http.StatusOK || !bytes.Equal(dlOwnerBytes, v2Bytes) ||
		dlOwner.Header.Get("Content-Type") != "application/pdf" ||
		dlOwner.Header.Get("X-Content-Type-Options") != "nosniff" ||
		!strings.Contains(dlOwner.Header.Get("Content-Disposition"), "Policy-v2.pdf") {
		t.Fatalf("owner download failed: code=%d ct=%q cd=%q nosniff=%q len=%d",
			dlOwner.StatusCode, dlOwner.Header.Get("Content-Type"), dlOwner.Header.Get("Content-Disposition"),
			dlOwner.Header.Get("X-Content-Type-Options"), len(dlOwnerBytes))
	}

	dlShared := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/workspace/drive/"+sharedFileID, nil, cookies[memberA])
	dlSharedBytes := readAllClose(t, dlShared)
	if dlShared.StatusCode != http.StatusOK || !bytes.Equal(dlSharedBytes, sharedBytes) ||
		!strings.HasPrefix(dlShared.Header.Get("Content-Type"), "text/csv") ||
		dlShared.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("shared member download failed: code=%d ct=%q len=%d", dlShared.StatusCode, dlShared.Header.Get("Content-Type"), len(dlSharedBytes))
	}

	for _, tc := range []struct {
		name string
		who  string
		id   string
		want int
	}{
		{"unshared_member_refused", memberA, privFileID, http.StatusNotFound},
		{"no_drive_grant_refused", reqA, sharedFileID, http.StatusForbidden},
		{"cross_org_refused", ownerB, sharedFileID, http.StatusNotFound},
	} {
		r := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/workspace/drive/"+tc.id, nil, cookies[tc.who])
		_ = readAllClose(t, r)
		if r.StatusCode != tc.want {
			t.Fatalf("%s: got %d, want %d", tc.name, r.StatusCode, tc.want)
		}
	}

	// Verify /api/v2/workspace/meetings returns attendees_count = 3.
	meetRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/workspace/meetings", nil, cookies[ownerA])
	meetBody := readAllClose(t, meetRes)
	var meetList struct {
		Items []struct {
			ID        string `json:"id"`
			Attendees int    `json:"attendees_count"`
		} `json:"items"`
	}
	if meetRes.StatusCode != http.StatusOK || json.Unmarshal(meetBody, &meetList) != nil || len(meetList.Items) != 1 || meetList.Items[0].Attendees != 3 {
		t.Fatalf("GET /api/v2/workspace/meetings = (%d, %s)", meetRes.StatusCode, meetBody)
	}

	// Verify /api/v2/erp/ess/me returns all 5 leave types with exact remaining_days AND preserves #982 payslip deductions.
	essRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/erp/ess/me", nil, cookies[reqA])
	essBody := readAllClose(t, essRes)
	var ess struct {
		Payslips []struct {
			Gross      int64 `json:"gross_satang"`
			Net        int64 `json:"net_pay_satang"`
			Deductions []struct {
				Code   string `json:"code"`
				Amount int64  `json:"amount_satang"`
			} `json:"deductions"`
		} `json:"payslips"`
		LeaveBalances []struct {
			Year      int     `json:"year"`
			LeaveType string  `json:"leave_type"`
			Remaining float64 `json:"remaining_days"`
		} `json:"leave_balances"`
	}
	if essRes.StatusCode != http.StatusOK || json.Unmarshal(essBody, &ess) != nil {
		t.Fatalf("GET /api/v2/erp/ess/me = (%d, %s)", essRes.StatusCode, essBody)
	}
	if len(ess.Payslips) != 1 || len(ess.Payslips[0].Deductions) != 2 || ess.Payslips[0].Gross-95000 != ess.Payslips[0].Net {
		t.Fatalf("expected #982 payslip deductions preserved, got %+v", ess.Payslips)
	}
	gotTypes := make([]string, 0, len(ess.LeaveBalances))
	for _, b := range ess.LeaveBalances {
		if b.Year != 2026 { // the year of this test's leave; the current year is listed too
			continue
		}
		gotTypes = append(gotTypes, fmt.Sprintf("%d:%s:%.1f", b.Year, b.LeaveType, b.Remaining))
	}
	wantTypes := []string{"2026:ลาพักร้อน:13.0", "2026:ลาป่วย:29.0", "2026:ลากิจ:3.0", "2026:ลาคลอดบุตร:98.0", "2026:ลาอุปสมบท:15.0"}
	if !slices.Equal(gotTypes, wantTypes) {
		t.Fatalf("leave_balances = %v, want %v", gotTypes, wantTypes)
	}

	policySQL, err := os.ReadFile(filepath.Join("..", "..", "..", "db", "tests", "hr_leave_policy.sql"))
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Conn().PgConn().Exec(ctx, string(policySQL)).ReadAll(); err != nil {
		t.Fatalf("hr_leave_policy.sql: %v", err)
	}
}
