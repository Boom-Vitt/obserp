package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/Boom-Vitt/obserp/internal/erpcore"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
)

type stubLeaveDBError struct {
	state    string
	business string
	cause    error
}

func (e *stubLeaveDBError) Error() string           { return "stub database error" }
func (e *stubLeaveDBError) SQLState() string        { return e.state }
func (e *stubLeaveDBError) BusinessMessage() string { return e.business }
func (e *stubLeaveDBError) Unwrap() error           { return e.cause }

type leaveRefusalStubStore struct {
	commandErr error
	statement  map[string]any
	rows       []erpwire.Row
	lastSelect erpwire.Select
	readErr    error
}

type leaveRefusalStubTx struct {
	store *leaveRefusalStubStore
}

func (s *leaveRefusalStubStore) Read(ctx context.Context, _ erpwire.Actor, fn func(erpwire.ReadTx) error) error {
	if s.readErr != nil {
		return s.readErr
	}
	return fn(&leaveRefusalStubTx{store: s})
}

func (s *leaveRefusalStubStore) Write(ctx context.Context, _ erpwire.Actor, fn func(erpwire.WriteTx) error) error {
	return fn(&leaveRefusalStubTx{store: s})
}

func (tx *leaveRefusalStubTx) Select(_ context.Context, q erpwire.Select) (erpwire.Selection, error) {
	tx.store.lastSelect = q
	if len(tx.store.rows) > 0 {
		matched := make([]erpwire.Row, 0, len(tx.store.rows))
		for _, row := range tx.store.rows {
			ok := true
			for _, p := range q.Where {
				if p.Op == erpwire.Equal && row[p.Column] != p.Value {
					ok = false
					break
				}
			}
			if ok {
				matched = append(matched, row)
				if q.Limit > 0 && len(matched) == q.Limit {
					break
				}
			}
		}
		return erpwire.Selection{Rows: matched}, nil
	}
	if tx.store.statement == nil {
		return erpwire.Selection{}, nil
	}
	return erpwire.Selection{
		Rows: []erpwire.Row{{"statement": tx.store.statement}},
	}, nil
}

func (tx *leaveRefusalStubTx) ReadRPC(context.Context, string, erpwire.Row) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}

func (tx *leaveRefusalStubTx) Command(context.Context, string, erpwire.Row) (json.RawMessage, error) {
	return nil, tx.store.commandErr
}

func (tx *leaveRefusalStubTx) Insert(context.Context, erpwire.Insert) ([]erpwire.Row, error) {
	return nil, nil
}

func (tx *leaveRefusalStubTx) Update(context.Context, string, erpwire.Row, []erpwire.Predicate, []string) ([]erpwire.Row, error) {
	return nil, nil
}

func (tx *leaveRefusalStubTx) Delete(context.Context, string, []erpwire.Predicate, []string) ([]erpwire.Row, error) {
	return nil, nil
}

func assertPlainThaiRefusal(t *testing.T, body []byte, wantStatus int, gotStatus int, wantErrCode string, wantSubstrings ...string) {
	t.Helper()
	if gotStatus != wantStatus {
		t.Fatalf("status = %d, want %d; body=%s", gotStatus, wantStatus, body)
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("invalid JSON %q: %v", body, err)
	}
	if payload["error"] != wantErrCode {
		t.Fatalf("error = %v, want %q; body=%s", payload["error"], wantErrCode, body)
	}
	msg, ok := payload["message"].(string)
	if !ok || strings.TrimSpace(msg) == "" {
		t.Fatalf("missing non-empty message in body=%s", body)
	}
	if strings.ContainsAny(msg, "\r\n") {
		t.Fatalf("message must be a single line, got %q", msg)
	}
	hasThai := false
	for _, r := range msg {
		if unicode.In(r, unicode.Thai) {
			hasThai = true
			break
		}
	}
	if !hasThai {
		t.Fatalf("message must be plain Thai, got %q", msg)
	}
	lower := strings.ToLower(msg)
	for _, leaked := range []string{
		"select ", "insert ", "update ", "delete ", "sqlstate", "check constraint",
		"hr_submit_leave", "erp_ess_submit", "hr_leave_", "auth.users",
		"p0001", "p0002", "23514", "22007", "22008", "22p02", "obl01", "obl02", "obl03",
		"annual", "leave quota", "invalid leave", "working date", "employment period",
	} {
		if strings.Contains(lower, leaked) {
			t.Fatalf("message leaked internal/English token %q: %q", leaked, msg)
		}
	}
	for _, sub := range wantSubstrings {
		if !strings.Contains(msg, sub) {
			t.Fatalf("message %q missing expected substring %q", msg, sub)
		}
	}
}

func TestESSLeaveRefusalDirectMappings(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 1, 9, 0, 0, 0, time.UTC)
	actor, err := erpwire.BindActor(
		erpwire.VerifiedIdentity{
			UserID:           "11111111-1111-4111-8111-111111111111",
			Assurance:        erpwire.AAL2,
			ExpiresAt:        now.Add(time.Hour),
			FactorStateKnown: true,
		},
		erpwire.Membership{
			UserID:      "11111111-1111-4111-8111-111111111111",
			OrgID:       "22222222-2222-4222-8222-222222222222",
			Role:        erpwire.Member,
			Permissions: []string{"leave:access", "leave:create", "expenses:access", "expenses:create"},
		},
		false,
		now,
	)
	if err != nil {
		t.Fatal(err)
	}

	apiFor := func(store erpwire.Store) *erpParityAPI {
		return &erpParityAPI{rt: &daemonRuntime{
			erpStore: store,
			actorResolver: func(r *http.Request) (context.Context, erpwire.Actor, error) {
				return r.Context(), actor, nil
			},
			now: func() time.Time { return now },
		}}
	}
	callLeave := func(store erpwire.Store, payload string) (int, []byte) {
		req := httptest.NewRequest(http.MethodPost, "/api/v2/erp/ess/requests", strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		apiFor(store).employeeRequest(rec, req)
		return rec.Code, rec.Body.Bytes()
	}

	t.Run("filing_does_not_grant_approval", func(t *testing.T) {
		api := apiFor(&leaveRefusalStubStore{})
		for _, kind := range []string{"leave", "ot"} {
			for status, want := range map[string]int{"approved": 403, "rejected": 403, "cancelled": 200} {
				payload := fmt.Sprintf(`{"kind":%q,"id":%q,"status":%q,"note":"Synthetic"}`, kind, uuid.NewString(), status)
				req := httptest.NewRequest(http.MethodPost, "/api/v2/erp/ess/decisions", strings.NewReader(payload))
				req.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()
				api.employeeDecision(rec, req)
				if rec.Code != want {
					t.Errorf("%s %s without approve = %d, want %d", kind, status, rec.Code, want)
				}
			}
		}
	})

	t.Run("missing_approver_names_the_request", func(t *testing.T) {
		for kind, phrase := range map[string]string{"leave": "ลา", "ot": "โอที", "expense": "เบิกค่าใช้จ่าย"} {
			code, body := callLeave(&leaveRefusalStubStore{commandErr: &erpcore.DatabaseError{State: "OBL02"}},
				fmt.Sprintf(`{"kind":%q,"date":"2026-08-10"}`, kind))
			assertPlainThaiRefusal(t, body, 422, code, "approver_not_assigned", phrase, "ผู้อนุมัติ")
		}
	})

	cases := []struct {
		name     string
		store    *leaveRefusalStubStore
		payload  string
		status   int
		errCode  string
		contains []string
	}{
		{
			name: "obl01_unlinked_employee",
			store: &leaveRefusalStubStore{
				commandErr: &erpcore.DatabaseError{State: "OBL01"},
			},
			payload:  `{"kind":"leave","date":"2026-08-10","days":1}`,
			status:   422,
			errCode:  "employee_record_not_linked",
			contains: []string{"ยังไม่ได้ผูกกับข้อมูลพนักงาน"},
		},
		{
			name: "obl03_allowance_not_set",
			store: &leaveRefusalStubStore{
				commandErr: &erpcore.DatabaseError{State: "OBL03"},
			},
			payload:  `{"kind":"leave","date":"2026-08-10","days":1}`,
			status:   422,
			errCode:  "leave_allowance_not_set",
			contains: []string{"ยังไม่ได้ตั้งวันลาและผู้อนุมัติ"},
		},
		{
			name:    "expense_refused_by_database_was_not_saved",
			store:   &leaveRefusalStubStore{commandErr: &erpcore.DatabaseError{State: "XX000"}},
			payload: `{"kind":"expense","date":"2026-08-10","amount_satang":100}`,
			status:  500, errCode: "not_saved",
		},
		{
			name:    "expense_without_a_chosen_branch",
			store:   &leaveRefusalStubStore{commandErr: &stubLeaveDBError{state: "22023", business: "Choose an operating site before creating this record"}},
			payload: `{"kind":"expense","date":"2026-08-10","amount_satang":100}`,
			status:  422, errCode: "choose_operating_site",
			contains: []string{"ยังไม่ได้บันทึก"},
		},
		{
			name: "leave_type_unavailable",
			store: &leaveRefusalStubStore{
				commandErr: &stubLeaveDBError{state: "P0001", business: "Leave type unavailable"},
			},
			payload:  `{"kind":"leave","date":"2026-08-10","days":1}`,
			status:   422,
			errCode:  "request_rejected",
			contains: []string{"ประเภทการลานี้ยังไม่เปิดใช้งาน"},
		},
		{
			name: "leave_request_retry_conflict",
			store: &leaveRefusalStubStore{
				commandErr: &stubLeaveDBError{state: "P0001", business: "Leave request retry conflict"},
			},
			payload:  `{"kind":"leave","date":"2026-08-10","days":1}`,
			status:   422,
			errCode:  "request_rejected",
			contains: []string{"ซ้ำกับคำขอเดิม"},
		},
		{
			name: "record_conflict",
			store: &leaveRefusalStubStore{
				commandErr: erpcore.ErrConflict,
			},
			payload:  `{"kind":"leave","date":"2026-08-10","days":1}`,
			status:   409,
			errCode:  "record_conflict",
			contains: []string{"ขัดแย้งกับรายการล่าสุด"},
		},
		{
			name: "unallowlisted_p0001_redacted",
			store: &leaveRefusalStubStore{
				commandErr: &stubLeaveDBError{state: "P0001", business: "SELECT * FROM auth.users; hr_submit_leave SQLSTATE 42000"},
			},
			payload:  `{"kind":"leave","date":"2026-08-10","days":1}`,
			status:   422,
			errCode:  "request_rejected",
			contains: []string{"ระบบปฏิเสธคำขอลานี้"},
		},
		{
			name: "nonfinite_date_23514",
			store: &leaveRefusalStubStore{
				commandErr: &stubLeaveDBError{state: "23514", cause: erpcore.ErrInvalidInput},
			},
			payload:  `{"kind":"leave","date":"infinity","days":1}`,
			status:   422,
			errCode:  "request_rejected",
			contains: []string{"วันที่เริ่มลาไม่ถูกต้อง"},
		},
		{
			name: "over_quota_custom_thai_leave_type",
			store: &leaveRefusalStubStore{
				commandErr: &stubLeaveDBError{state: "P0001", business: "No leave quota remaining"},
				statement: map[string]any{
					"leave_balances": []map[string]any{
						{"year": 2026, "leave_type": "ลาหยุดพักผ่อนพิเศษ", "remaining_days": 1.5},
					},
				},
			},
			payload:  `{"kind":"leave","date":"2026-08-10","days":3}`,
			status:   422,
			errCode:  "request_rejected",
			contains: []string{"ลาหยุดพักผ่อนพิเศษ", "1.5", "วัน"},
		},
		{
			name: "over_quota_english_annual_translated",
			store: &leaveRefusalStubStore{
				commandErr: &stubLeaveDBError{state: "P0001", business: "No leave quota remaining"},
				statement: map[string]any{
					"leave_balances": []map[string]any{
						{"year": 2026, "leave_type": "annual", "remaining_days": 4.0},
					},
				},
			},
			payload:  `{"kind":"leave","date":"2026-08-10","days":6}`,
			status:   422,
			errCode:  "request_rejected",
			contains: []string{"ลาพักร้อน", "4", "วัน"},
		},
		{
			name: "over_quota_missing_balance_fallback",
			store: &leaveRefusalStubStore{
				commandErr: &stubLeaveDBError{state: "P0001", business: "No leave quota remaining"},
				readErr:    errors.New("statement unavailable"),
			},
			payload:  `{"kind":"leave","date":"2026-08-10","days":2}`,
			status:   422,
			errCode:  "request_rejected",
			contains: []string{"วันลาคงเหลือไม่เพียงพอ"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, body := callLeave(tc.store, tc.payload)
			assertPlainThaiRefusal(t, body, tc.status, code, tc.errCode, tc.contains...)
		})
	}

	t.Run("over_quota_pins_balance_read_to_current_org", func(t *testing.T) {
		store := &leaveRefusalStubStore{
			commandErr: &stubLeaveDBError{state: "P0001", business: "No leave quota remaining"},
			rows: []erpwire.Row{
				{
					"org_id": "00000000-0000-4000-8000-000000000001",
					"statement": map[string]any{
						"leave_balances": []map[string]any{
							{"year": 2026, "leave_type": "ลาพักร้อน", "remaining_days": 19.0},
						},
					},
				},
				{
					"org_id": actor.OrgID(),
					"statement": map[string]any{
						"leave_balances": []map[string]any{
							{"year": 2026, "leave_type": "ลาพักร้อน", "remaining_days": 1.0},
						},
					},
				},
			},
		}
		code, body := callLeave(store, `{"kind":"leave","date":"2026-08-10","days":3}`)
		assertPlainThaiRefusal(t, body, 422, code, "request_rejected", "ลาพักร้อน", "1", "วัน")
		if strings.Contains(string(body), "19") {
			t.Fatalf("message leaked balance from other org: %s", body)
		}
		wantPred := erpwire.Predicate{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()}
		if !slices.Contains(store.lastSelect.Where, wantPred) {
			t.Fatalf("select Where = %+v, want %+v", store.lastSelect.Where, wantPred)
		}
	})

	t.Run("manual_expense_fields", func(t *testing.T) {
		reviewed := strings.Repeat("ab", 32)
		for _, tc := range []struct {
			body string
			want int
		}{
			{`{"kind":"expense","date":"2026-08-10","amount_satang":1234,"expense":{"vendor":"City cab","document_no":"S-112","category":"Taxi"}}`, 200},
			{`{"kind":"expense","date":"2026-08-10","amount_satang":1234,"expense":{"document_no":"HN 12000031"}}`, 422},
			{`{"kind":"expense","date":"2026-08-10","amount_satang":1234,"expense":{"reviewed":["not-a-uuid"]}}`, 400},
			{`{"kind":"expense","date":"2026-08-10","amount_satang":1234,"expense":{"reviewed":"short"}}`, 400},
			{`{"kind":"expense","date":"2026-08-10","amount_satang":1234,"expense":{"reviewed":"` + reviewed + `","category":"inventory"}}`, 200},
			{`{"kind":"expense","date":"2026-08-10","amount_satang":1234,"receipt_ref":"11111111-1111-4111-8111-111111111111","expense":{"reviewed":"` + reviewed + `"}}`, 200},
			{`{"kind":"expense","date":"2026-08-10","amount_satang":1234,"receipt_ref":"11111111-1111-4111-8111-111111111111","expense":{"reviewed":"` + reviewed + `","vendor":"Cab"}}`, 400},
			{`{"kind":"expense","date":"2026-08-10","amount_satang":1234,"receipt_ref":"11111111-1111-4111-8111-111111111111","expense":{"category":"Taxi"}}`, 400},
			{`{"kind":"leave","date":"2026-08-10","days":1,"expense":{"category":"Taxi"}}`, 400},
		} {
			if code, _ := callLeave(&leaveRefusalStubStore{}, tc.body); code != tc.want {
				t.Errorf("manual expense HTTP %d expected %d", code, tc.want)
			}
		}
	})

	t.Run("expense_race_requests_current_review", func(t *testing.T) {
		store := &leaveRefusalStubStore{commandErr: &stubLeaveDBError{state: "40001", cause: erpcore.ErrConflict}}
		code, body := callLeave(store, `{"kind":"expense","date":"2026-08-10","amount_satang":1234}`)
		if code != 422 || !bytes.Contains(body, []byte("expense_review_required")) {
			t.Fatalf("unexpected receipt race response %d %s", code, body)
		}
	})

	t.Run("expense_exact_duplicate", func(t *testing.T) {
		store := &leaveRefusalStubStore{commandErr: &erpcore.DatabaseError{State: "OBE02"}}
		code, body := callLeave(store, `{"kind":"expense","date":"2026-08-10","amount_satang":1234}`)
		if code != 422 || strings.TrimSpace(string(body)) != `{"error":"expense_receipt_exists"}` {
			t.Fatalf("unexpected duplicate receipt response %d %s", code, body)
		}
	})

	t.Run("ot_refusal_unchanged", func(t *testing.T) {
		store := &leaveRefusalStubStore{
			commandErr: &stubLeaveDBError{state: "23514", cause: erpcore.ErrInvalidInput},
		}
		code, body := callLeave(store, `{"kind":"ot","date":"2026-08-10","minutes":0}`)
		if code != 422 {
			t.Fatalf("status = %d, want 422; body=%s", code, body)
		}
		var payload map[string]string
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatal(err)
		}
		if payload["error"] != "request_rejected" || payload["message"] != "" {
			t.Fatalf("ot refusal altered unexpectedly: %s", body)
		}
	})
}

// A manager stays assigned and logged in when their only approval grant becomes inactive.
func TestESSInactiveApproverNative(t *testing.T) {
	t.Parallel()
	rig := expenseServer(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := rig.db.Exec(rig.ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	org, manager := expenseID(1), expenseID(13)
	exec("delete from public.user_roles where org_id=$1 and user_id=$2 and role_key='dept_manager'", org, manager)
	exec("insert into public.org_sites(org_id,site_code,name) values ($1,'00001','BKK')", org)
	exec("insert into public.roles(key,org_id,base_role,position,name_en,name_th) values ('custom_c09400000002',$1,'member',99,'View leave','ดูวันลา')", org)
	exec("insert into public.role_permissions(role_key,permission_key) values ('custom_c09400000002','leave:access')")
	accessOnly := func(user string) {
		t.Helper()
		exec("insert into public.user_roles(org_id,user_id,role_key) values ($1,$2,'custom_c09400000002')", org, user)
		exec(`insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,requested_by)
			values ($1,$2,'member','{00001}',set_config('request.jwt.claim.sub',$3,true)::uuid)`, org, user, expenseID(10))
	}
	year := time.Now().In(time.FixedZone("ICT", 7*3600)).Year() + 1
	exec(`insert into public.hr_overtime_windows(org_id,id,name,starts_on,ends_on,max_minutes)
		values ($1,$2,'Synthetic OT',make_date($3,3,1),make_date($3,3,31),240)`, org, expenseID(70), year)

	call := func(who, path string, body any, want int) []byte {
		t.Helper()
		method := http.MethodPost
		if body == nil {
			method = http.MethodGet
		}
		res := doSameOriginReq(t, rig.server.Client(), method, rig.server.URL, "/api/v2/erp/ess/"+path, body, rig.cookie[who])
		raw := readAllClose(t, res)
		if res.StatusCode != want {
			t.Errorf("%s %s %v = %d %s, want %d", who, path, body, res.StatusCode, raw, want)
		}
		return raw
	}
	submit := func(kind string, day, want int) string {
		t.Helper()
		body := map[string]any{"kind": kind, "date": fmt.Sprintf("%d-03-%02d", year, day)}
		if kind == "leave" {
			body["days"] = 1
		} else {
			body["minutes"] = 30
		}
		raw := call("member", "requests", body, want)
		var out struct{ ID, Status, Error, Message string }
		if json.Unmarshal(raw, &out) != nil || want == 200 && (out.Status != "PENDING" || out.ID == "") {
			t.Fatalf("%s submission = %s", kind, raw)
		}
		if want == 422 && (out.Error != "approver_not_assigned" || !strings.Contains(out.Message, "ผู้อนุมัติ") || strings.Contains(out.Message, "เบิก")) {
			t.Errorf("%s missing approver message = %s", kind, raw)
		}
		return out.ID
	}
	ids := map[string]string{"leave": submit("leave", 2, 200), "ot": submit("ot", 3, 200)}
	decide := func(who, kind, status string, want int) {
		t.Helper()
		call(who, "decisions", map[string]string{"id": ids[kind], "kind": kind, "status": status, "note": "Synthetic"}, want)
	}
	waiting := func(allowed bool) {
		t.Helper()
		raw := call("manager", "me", nil, 200)
		type decision struct{ ID, Kind string }
		var me struct{ Decisions []decision }
		if json.Unmarshal(raw, &me) != nil || me.Decisions == nil {
			t.Fatalf("no decisions array in manager statement")
		}
		if !allowed && (len(me.Decisions) != 0 || bytes.Contains(raw, []byte("Made Up Filer"))) {
			t.Errorf("access-only manager saw %d decisions", len(me.Decisions))
		}
		for kind, id := range ids {
			if slices.Contains(me.Decisions, decision{id, kind}) != allowed {
				t.Errorf("manager statement for %s, want visible=%t", kind, allowed)
			}
		}
	}
	waiting(true)
	accessOnly(manager)
	waiting(false)
	submit("leave", 9, 422)
	submit("ot", 10, 422)
	for _, kind := range []string{"leave", "ot"} {
		decide("manager", kind, "approved", 403)
		decide("manager", kind, "rejected", 403)
	}
	exec("delete from public.staff_role_bindings where org_id=$1 and user_id=$2 and role_key='member'", org, manager)
	waiting(true)
	decide("manager", "leave", "approved", 200)
	decide("manager", "ot", "rejected", 200)
	ids["leave"] = submit("leave", 16, 200)
	ids["ot"] = submit("ot", 17, 200)
	accessOnly(expenseID(11)) // A filer who lost approval rights can still cancel their own requests.
	decide("member", "leave", "cancelled", 200)
	decide("member", "ot", "cancelled", 200)
}

func TestESSLeaveRefusalReasonsPostgres(t *testing.T) {
	t.Parallel()
	ctx, tdb, db := startCRMTestPostgres(t)

	orgA := "e5500000-0000-4000-8000-000000000001"
	ownerA := "e5500000-0000-4000-8000-000000000010"
	makerA := "e5500000-0000-4000-8000-000000000011"
	empA := "e5500000-0000-4000-8000-000000000012"
	annualTypeID := "e5500000-0000-4000-8000-000000000201"
	sickTypeID := "e5500000-0000-4000-8000-000000000202"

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
	exec(`INSERT INTO public.organizations(id, name, slug) VALUES($1::uuid, 'ESS Leave Refusal Org', $1)`, orgA)
	for _, u := range []struct{ id, email, role string }{
		{ownerA, "ess-owner@synthetic.invalid", "owner"},
		{makerA, "ess-maker@synthetic.invalid", "member"},
		{empA, "ess-emp@synthetic.invalid", "member"},
	} {
		exec(`INSERT INTO auth.users(id, email, encrypted_password, email_confirmed_at, raw_user_meta_data)
			VALUES($1::uuid, $2, $3, now(), '{"segment":"individual"}'::jsonb)`, u.id, u.email, passHash)
		exec(`INSERT INTO public.memberships(org_id, user_id, role) VALUES($1::uuid, $2::uuid, $3::public.role_enum)`, orgA, u.id, u.role)
	}
	exec(`INSERT INTO public.org_sites(org_id, site_code, name) VALUES($1::uuid, 'HQ', 'Headquarters')`, orgA)
	exec(`INSERT INTO public.hospital_department_catalog(org_id, department_code, name) VALUES($1::uuid, 'OPS', 'Operations')`, orgA)
	exec(`DELETE FROM public.user_roles WHERE org_id=$1::uuid AND user_id=$2::uuid`, orgA, empA)
	exec(`INSERT INTO public.user_roles(org_id, user_id, role_key) VALUES($1::uuid, $2::uuid, 'dept_requester')`, orgA, empA)

	execAs := func(actorID, q string, args ...any) {
		t.Helper()
		tx, err := db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, `SELECT set_config('request.jwt.claims', $1, true)`,
			fmt.Sprintf(`{"sub":%q,"role":"authenticated","aal":"aal2"}`, actorID)); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}
	execAs(makerA, `INSERT INTO public.staff_role_bindings(org_id, user_id, role_key, site_codes, department_codes, approval_limit_satang)
		VALUES($1::uuid, $2::uuid, 'dept_requester', '{HQ}', '{OPS}', 0)`, orgA, empA)
	execAs(ownerA, `UPDATE public.staff_role_bindings SET active=true, approved_by=$3::uuid
		WHERE org_id=$1::uuid AND user_id=$2::uuid AND role_key='dept_requester'`, orgA, empA, ownerA)

	exec(`INSERT INTO public.hr_ssf_employees(id, org_id, member_id, employee_code, full_name, ssf_number, hire_date)
		VALUES('e5500000-0000-4000-8000-000000000301'::uuid, $1::uuid, $2::uuid, 'EMP-ESS-1', 'Employee Synthetic', '1234567890123', '2026-03-01')`, orgA, empA)

	execAuth := func(actorID, q string, args ...any) {
		t.Helper()
		tx, err := db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, `SET LOCAL ROLE authenticated`); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `SELECT set_config('request.jwt.claims', $1, true)`,
			fmt.Sprintf(`{"sub":%q,"role":"authenticated","aal":"aal2"}`, actorID)); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}
	execAuth(ownerA, `SELECT public.hr_leave_policy_command($1::uuid, 'save_leave_policy', '{"year":2026,"exclude_weekends":true,"monthly_half_days":0,"carry_limit_half_days":0}'::jsonb)`, orgA)
	execAuth(ownerA, `SELECT public.hr_leave_policy_command($1::uuid, 'save_leave_type', jsonb_build_object('id', $2::uuid, 'name', 'ลาพักร้อน', 'active', true))`, orgA, annualTypeID)
	execAuth(ownerA, `SELECT public.hr_leave_policy_command($1::uuid, 'save_leave_type', jsonb_build_object('id', $2::uuid, 'name', 'ลาป่วย', 'active', true, 'quota_days', 30))`, orgA, sickTypeID)
	execAuth(ownerA, `SELECT public.hr_set_leave_allowance($1::uuid, $2::uuid, 2026, $3::uuid, 3)`, orgA, empA, ownerA)

	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{CookieMasterKey: testDaemonKey(64)}), "")
	if err != nil {
		t.Fatalf("buildDaemon: %v", err)
	}
	defer rt.Close()
	ts := httptest.NewServer(rt.server)
	defer ts.Close()
	client := &http.Client{Timeout: 10 * time.Second}

	loginRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{
		"email":    "ess-emp@synthetic.invalid",
		"password": password,
	}, nil)
	_ = readAllClose(t, loginRes)
	cookie := findSessionCookie(loginRes, rt.vault.Name())
	if loginRes.StatusCode != http.StatusOK || cookie == nil {
		t.Fatalf("employee login failed: %d", loginRes.StatusCode)
	}

	postLeave := func(body any) (int, []byte) {
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/erp/ess/requests", body, cookie)
		return res.StatusCode, readAllClose(t, res)
	}

	t.Run("allowance_not_set_for_year", func(t *testing.T) {
		code, body := postLeave(map[string]any{"kind": "leave", "date": "2027-06-01", "days": 1})
		var payload struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("invalid JSON %q: %v", body, err)
		}
		// shortcut: accepts request_rejected or leave_allowance_not_set until #1008 is on main, then only leave_allowance_not_set.
		if payload.Error != "request_rejected" && payload.Error != "leave_allowance_not_set" {
			t.Fatalf("error = %q, want request_rejected or leave_allowance_not_set; body=%s", payload.Error, body)
		}
		assertPlainThaiRefusal(t, body, 422, code, payload.Error, "ยังไม่ได้ตั้งวันลาและผู้อนุมัติของคุณสำหรับปีนี้")
	})

	t.Run("cross_year_invalid_leave_request", func(t *testing.T) {
		code, body := postLeave(map[string]any{"kind": "leave", "date": "2026-12-30", "days": 4})
		assertPlainThaiRefusal(t, body, 422, code, "request_rejected", "ห้ามยื่นลาข้ามปีปฏิทิน")
	})

	t.Run("outside_employment_period", func(t *testing.T) {
		code, body := postLeave(map[string]any{"kind": "leave", "date": "2026-02-10", "days": 1})
		assertPlainThaiRefusal(t, body, 422, code, "request_rejected", "นอกช่วงเวลาการทำงานของคุณ")
	})

	t.Run("non_working_dates_only", func(t *testing.T) {
		code, body := postLeave(map[string]any{"kind": "leave", "date": "2026-08-08", "days": 2})
		assertPlainThaiRefusal(t, body, 422, code, "request_rejected", "ไม่มีวันทำงาน")
	})

	// Submit 1 working day (2026-08-10 Monday) -> 2.0 days remain in 2026.
	codeOK, bodyOK := postLeave(map[string]any{"kind": "leave", "date": "2026-08-10", "days": 1})
	if codeOK != http.StatusOK {
		t.Fatalf("baseline leave submit failed: %d %s", codeOK, bodyOK)
	}

	t.Run("overlap_existing_request", func(t *testing.T) {
		code, body := postLeave(map[string]any{"kind": "leave", "date": "2026-08-10", "days": 1})
		assertPlainThaiRefusal(t, body, 422, code, "request_rejected", "ซ้ำซ้อนกับคำขอลาที่มีอยู่แล้ว")
	})

	t.Run("over_quota_whole_days_remaining", func(t *testing.T) {
		code, body := postLeave(map[string]any{"kind": "leave", "date": "2026-08-17", "days": 3})
		assertPlainThaiRefusal(t, body, 422, code, "request_rejected", "ลาพักร้อน", "2", "วัน")
	})

	// Grant +1 accrued half-day -> 2.5 days remaining in 2026.
	exec(`UPDATE public.hr_leave_allowances SET accrued_half_days=1 WHERE org_id=$1::uuid AND employee_id=$2::uuid AND year=2026`, orgA, empA)

	t.Run("over_quota_half_days_remaining", func(t *testing.T) {
		code, body := postLeave(map[string]any{"kind": "leave", "date": "2026-08-17", "days": 3})
		assertPlainThaiRefusal(t, body, 422, code, "request_rejected", "ลาพักร้อน", "2.5", "วัน")
	})

	// Reset accrued half-day to 0 and submit 2 working days -> 0.0 days remaining in 2026.
	exec(`UPDATE public.hr_leave_allowances SET accrued_half_days=0 WHERE org_id=$1::uuid AND employee_id=$2::uuid AND year=2026`, orgA, empA)
	codeTwo, bodyTwo := postLeave(map[string]any{"kind": "leave", "date": "2026-08-25", "days": 2})
	if codeTwo != http.StatusOK {
		t.Fatalf("drain 2 days failed: %d %s", codeTwo, bodyTwo)
	}

	t.Run("over_quota_zero_days_remaining", func(t *testing.T) {
		code, body := postLeave(map[string]any{"kind": "leave", "date": "2026-09-07", "days": 1})
		assertPlainThaiRefusal(t, body, 422, code, "request_rejected", "ลาพักร้อน", "0", "วัน")
	})

	// Rename annual leave type to English 'annual' to verify server never leaks English type label.
	execAuth(ownerA, `SELECT public.hr_leave_policy_command($1::uuid, 'save_leave_type', jsonb_build_object('id', $2::uuid, 'name', 'annual', 'active', true))`, orgA, annualTypeID)

	t.Run("over_quota_annual_label_translated_from_live_statement", func(t *testing.T) {
		code, body := postLeave(map[string]any{"kind": "leave", "date": "2026-09-08", "days": 1})
		assertPlainThaiRefusal(t, body, 422, code, "request_rejected", "ลาพักร้อน", "0", "วัน")
	})

	t.Run("missing_date", func(t *testing.T) {
		code, body := postLeave(map[string]any{"kind": "leave", "date": "", "days": 1})
		assertPlainThaiRefusal(t, body, 422, code, "request_rejected", "กรุณาระบุวันที่เริ่มลา")
	})

	t.Run("invalid_calendar_date", func(t *testing.T) {
		code, body := postLeave(map[string]any{"kind": "leave", "date": "2026-02-30", "days": 1})
		assertPlainThaiRefusal(t, body, 422, code, "request_rejected", "วันที่เริ่มลาไม่ถูกต้อง")
	})

	t.Run("days_out_of_range", func(t *testing.T) {
		code, body := postLeave(map[string]any{"kind": "leave", "date": "2026-09-14", "days": 0})
		assertPlainThaiRefusal(t, body, 422, code, "request_rejected", "1 ถึง 366 วัน")
	})

	t.Run("extra_ot_minutes", func(t *testing.T) {
		code, body := postLeave(map[string]any{"kind": "leave", "date": "2026-09-14", "days": 1, "minutes": 30})
		assertPlainThaiRefusal(t, body, 422, code, "request_rejected", "นาทีโอที")
	})

	t.Run("extra_expense_amount", func(t *testing.T) {
		code, body := postLeave(map[string]any{"kind": "leave", "date": "2026-09-14", "days": 1, "amount_satang": 500})
		assertPlainThaiRefusal(t, body, 422, code, "request_rejected", "จำนวนเงิน")
	})

	t.Run("invalid_receipt_ref", func(t *testing.T) {
		code, body := postLeave(map[string]any{"kind": "leave", "date": "2026-09-14", "days": 1, "receipt_ref": "not-a-uuid"})
		assertPlainThaiRefusal(t, body, 422, code, "request_rejected", "ไฟล์ใบเสร็จ")
	})

	t.Run("multi_membership_shows_current_org_balance_only", func(t *testing.T) {
		execAuth(ownerA, `SELECT public.hr_leave_policy_command($1::uuid, 'save_leave_type', jsonb_build_object('id', $2::uuid, 'name', 'ลาพักร้อน', 'active', true))`, orgA, annualTypeID)

		orgOther := "00000000-0000-4000-8000-000000000001"
		ownerOther := "00000000-0000-4000-8000-000000000010"
		makerOther := "00000000-0000-4000-8000-000000000011"
		otherAnnualTypeID := "00000000-0000-4000-8000-000000000201"

		exec(`INSERT INTO public.organizations(id, name, slug) VALUES($1::uuid, 'ESS Other Org', $1)`, orgOther)
		for _, u := range []struct{ id, email, role string }{
			{ownerOther, "ess-other-owner@synthetic.invalid", "owner"},
			{makerOther, "ess-other-maker@synthetic.invalid", "member"},
		} {
			exec(`INSERT INTO auth.users(id, email, encrypted_password, email_confirmed_at, raw_user_meta_data)
				VALUES($1::uuid, $2, $3, now(), '{"segment":"individual"}'::jsonb)`, u.id, u.email, passHash)
			exec(`INSERT INTO public.memberships(org_id, user_id, role) VALUES($1::uuid, $2::uuid, $3::public.role_enum)`, orgOther, u.id, u.role)
		}
		exec(`INSERT INTO public.memberships(org_id, user_id, role) VALUES($1::uuid, $2::uuid, 'member'::public.role_enum)`, orgOther, empA)
		exec(`INSERT INTO public.org_sites(org_id, site_code, name) VALUES($1::uuid, 'HQ', 'Headquarters')`, orgOther)
		exec(`INSERT INTO public.hospital_department_catalog(org_id, department_code, name) VALUES($1::uuid, 'OPS', 'Operations')`, orgOther)
		exec(`DELETE FROM public.user_roles WHERE org_id=$1::uuid AND user_id=$2::uuid`, orgOther, empA)
		exec(`INSERT INTO public.user_roles(org_id, user_id, role_key) VALUES($1::uuid, $2::uuid, 'dept_requester')`, orgOther, empA)
		execAs(makerOther, `INSERT INTO public.staff_role_bindings(org_id, user_id, role_key, site_codes, department_codes, approval_limit_satang)
			VALUES($1::uuid, $2::uuid, 'dept_requester', '{HQ}', '{OPS}', 0)`, orgOther, empA)
		execAs(ownerOther, `UPDATE public.staff_role_bindings SET active=true, approved_by=$3::uuid
			WHERE org_id=$1::uuid AND user_id=$2::uuid AND role_key='dept_requester'`, orgOther, empA, ownerOther)

		execAuth(ownerOther, `SELECT public.hr_leave_policy_command($1::uuid, 'save_leave_policy', '{"year":2026,"exclude_weekends":true,"monthly_half_days":0,"carry_limit_half_days":0}'::jsonb)`, orgOther)
		execAuth(ownerOther, `SELECT public.hr_leave_policy_command($1::uuid, 'save_leave_type', jsonb_build_object('id', $2::uuid, 'name', 'ลาพักร้อน', 'active', true))`, orgOther, otherAnnualTypeID)
		execAuth(ownerOther, `SELECT public.hr_set_leave_allowance($1::uuid, $2::uuid, 2026, $3::uuid, 19)`, orgOther, empA, ownerOther)

		postLeaveForOrg := func(activeOrg string, body any) (int, []byte) {
			raw, mErr := json.Marshal(body)
			if mErr != nil {
				t.Fatal(mErr)
			}
			req, rErr := http.NewRequest(http.MethodPost, ts.URL+"/api/v2/erp/ess/requests", bytes.NewReader(raw))
			if rErr != nil {
				t.Fatal(rErr)
			}
			req.Header.Set("Origin", ts.URL)
			req.Header.Set("Sec-Fetch-Site", "same-origin")
			req.Header.Set("Content-Type", "application/json")
			req.AddCookie(cookie)
			req.AddCookie(&http.Cookie{Name: "active_org", Value: activeOrg})
			res, dErr := client.Do(req)
			if dErr != nil {
				t.Fatalf("POST /api/v2/erp/ess/requests failed: %v", dErr)
			}
			return res.StatusCode, readAllClose(t, res)
		}

		codeA, bodyA := postLeaveForOrg(orgA, map[string]any{"kind": "leave", "date": "2026-09-09", "days": 1})
		assertPlainThaiRefusal(t, bodyA, 422, codeA, "request_rejected", "ลาพักร้อน", "0", "วัน")
		if strings.Contains(string(bodyA), "19") {
			t.Fatalf("orgA refusal leaked orgOther remaining balance: %s", bodyA)
		}

		codeOther, bodyOther := postLeaveForOrg(orgOther, map[string]any{"kind": "leave", "date": "2026-09-09", "days": 30})
		assertPlainThaiRefusal(t, bodyOther, 422, codeOther, "request_rejected", "ลาพักร้อน", "19", "วัน")
	})
}

// A lost connection may have committed, so it is never reported as "not saved".
func TestRefusedByDatabase(t *testing.T) {
	for state, want := range map[string]bool{"XX000": true, "55000": true, "57P01": false, "08006": false, "": false} {
		if got := refusedByDatabase(&erpcore.DatabaseError{State: state}); got != want {
			t.Errorf("state %q = %v", state, got)
		}
	}
}
