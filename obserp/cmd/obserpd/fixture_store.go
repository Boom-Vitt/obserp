package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpcore"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/kernel"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/money"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
)

const (
	fixtureOrgID  = "22222222-2222-4222-8222-222222222222"
	fixtureUserID = "11111111-1111-4111-8111-111111111111"
	fixtureEmail  = "owner@creamledger.local"

	fixtureAccountantID = "11111111-1111-4111-8111-111111111112"
	fixtureClerkID      = "11111111-1111-4111-8111-111111111113"
	fixtureOrgName      = "Cream Ledger Sovereign"
)

type fixtureMembership = erpwire.Membership

// Only the pre-seeded demo account gets this assignment. The module/action
// pairs mirror the built-in owner catalog, scoped to the synthetic books.
// It differs from production on clinic: the demo owner holds it so the clinic
// screens show synthetic patients, while the production owner role does not,
// because under PDPA and JCI/HA only clinical roles get patient data
// (db/tests/builtin_role_matrix.sql).
func demoOwnerMembership() fixtureMembership {
	modules := strings.Fields(`dashboard clients crm_inbox deals telesale quotes inventory purchases vendors products projects timesheets
		finance expenses reports calendar templates assistant documents intake automation audit company_world company_games
		organization blueprint network import meetings chat drive clinic okrs tickets work notifications hr notes payroll records
		appointments requisitions hospital_finance doctor_fees mixed_vat claims longstay subscriptions pharmacy_stock manufacturing
		cmms fleet rosters credentialing dms leave pos learn privacy workflows`)
	var permissions []string
	for _, module := range modules {
		for _, action := range []string{"access", "create", "edit", "approve", "delete"} {
			permissions = append(permissions, module+":"+action)
		}
	}
	grant := erpwire.RoleGrant{
		RoleKey: string(erpwire.Owner), Permissions: permissions,
		SiteCodes: strings.Fields("DGH9 DGH1 DGH3 DGH8 DGH-RIVERSIDE2 DGH-SEASIDE PARKSIDE LONGSTAY DGH-NEW 00000 00001 00002"),
		DepartmentCodes: strings.Fields(`OPD OPD-MED IPD-MED ER LAB XRAY PHARMACY PHARMACY-OPD PHARMACY-IPD WARD-5A WARD5 ICU OR
			COSMETIC-CLINIC RETAIL-OTC CAFETERIA-1F PARKING-B1 LONGSTAY SUPPORT FLEET QUALITY BIOMED`),
		ApprovalLimitSatang: int64(money.MaxSafeSatang),
	}
	return fixtureMembership{UserID: fixtureUserID, OrgID: fixtureOrgID, OrgName: fixtureOrgName, Role: erpwire.Owner, Permissions: permissions, RoleGrants: []erpwire.RoleGrant{grant}}
}

// newWorkspaceOwnerPermissions is the production owner role: every owner
// module except clinic, which stays with clinical roles.
func newWorkspaceOwnerPermissions() []string {
	return slices.DeleteFunc(demoOwnerMembership().Permissions, func(p string) bool { return strings.HasPrefix(p, "clinic:") })
}

// memoryAuthStore is a thread-safe in-memory nativeauth.AuthStore for -memory-fixture mode and tests.
type memoryAuthStore struct {
	mu           sync.RWMutex
	users        map[string]nativeauth.UserRecord
	sessions     map[string]nativeauth.SessionRecord
	factors      map[string][]nativeauth.MFAFactorRecord
	identities   map[string]nativeauth.IdentityRecord
	memberships  map[string]fixtureMembership
	refresh      map[string]memoryRefreshToken // keyed by token hash
	signupClosed bool
	totpRequired bool
	accountNames map[string]string
	invites      map[string]fixtureInvite
	recovery     map[string][]string // userID -> unused recovery code hashes
}

type memoryRefreshToken struct {
	sessionID string
	revoked   bool
}

func newMemoryAuthStore(defaultPassHash string) *memoryAuthStore {
	s := &memoryAuthStore{
		users:        make(map[string]nativeauth.UserRecord),
		sessions:     make(map[string]nativeauth.SessionRecord),
		factors:      make(map[string][]nativeauth.MFAFactorRecord),
		identities:   make(map[string]nativeauth.IdentityRecord),
		memberships:  make(map[string]fixtureMembership),
		refresh:      make(map[string]memoryRefreshToken),
		accountNames: map[string]string{}, invites: map[string]fixtureInvite{}, recovery: make(map[string][]string),
	}
	if defaultPassHash != "" {
		s.users[fixtureUserID] = nativeauth.UserRecord{
			ID:            fixtureUserID,
			Email:         fixtureEmail,
			EncryptedPass: defaultPassHash,
		}
		s.memberships[fixtureUserID] = demoOwnerMembership()
		// Staff accounts for role checks: an accountant who prepares the month-end
		// close, and a clerk with no finance grant.
		for _, staff := range []struct {
			id, email, roleKey string
			role               erpwire.Role
			perms, sites       string
		}{
			{fixtureAccountantID, "accountant@creamledger.local", "accountant", erpwire.Accountant,
				"finance:access finance:create finance:edit", "00000 00001 00002"},
			{fixtureClerkID, "staff@creamledger.local", "dept_requester", erpwire.Member,
				"requisitions:access requisitions:create expenses:access expenses:create", "00001"},
		} {
			perms := strings.Fields(staff.perms)
			s.users[staff.id] = nativeauth.UserRecord{ID: staff.id, Email: staff.email, EncryptedPass: defaultPassHash}
			s.memberships[staff.id] = fixtureMembership{UserID: staff.id, OrgID: fixtureOrgID, OrgName: fixtureOrgName,
				Role: staff.role, Permissions: perms, RoleGrants: []erpwire.RoleGrant{{RoleKey: staff.roleKey, Permissions: perms,
					SiteCodes: strings.Fields(staff.sites), DepartmentCodes: []string{"OPD"}}}}
		}
	}
	return s
}

func (m *memoryAuthStore) AddUser(u nativeauth.UserRecord, mem fixtureMembership, factors []nativeauth.MFAFactorRecord, idents []nativeauth.IdentityRecord) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u.Email = strings.ToLower(strings.TrimSpace(u.Email))
	m.users[u.ID] = u
	m.memberships[u.ID] = mem
	if len(factors) > 0 {
		m.factors[u.ID] = append([]nativeauth.MFAFactorRecord(nil), factors...)
	}
	for _, id := range idents {
		m.identities[u.ID+":"+id.Provider] = id
	}
}

func (m *memoryAuthStore) GetUserByEmail(_ context.Context, email string) (nativeauth.UserRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	norm := strings.ToLower(strings.TrimSpace(email))
	for _, u := range m.users {
		if strings.EqualFold(u.Email, norm) {
			return m.effectiveMFALocked(u), nil
		}
	}
	return nativeauth.UserRecord{}, nativeauth.ErrInvalidCredentials
}

func (m *memoryAuthStore) GetUserByID(_ context.Context, userID string) (nativeauth.UserRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	u, ok := m.users[userID]
	if !ok {
		return nativeauth.UserRecord{}, nativeauth.ErrInvalidCredentials
	}
	return m.effectiveMFALocked(u), nil
}

func (m *memoryAuthStore) GetSession(_ context.Context, sessionID string) (nativeauth.SessionRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.sessions[sessionID]
	if !ok {
		return nativeauth.SessionRecord{}, nativeauth.ErrSessionRevoked
	}
	return s, nil
}

func (m *memoryAuthStore) CreateSession(_ context.Context, sess nativeauth.SessionRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions[sess.ID] = sess
	return nil
}

func (m *memoryAuthStore) UpdateSessionAAL(_ context.Context, sessionID string, aal erpwire.Assurance) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[sessionID]
	if !ok {
		return nativeauth.ErrSessionRevoked
	}
	s.AAL = aal
	m.sessions[sessionID] = s
	return nil
}

func (m *memoryAuthStore) RevokeSession(_ context.Context, sessionID string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[sessionID]
	if !ok {
		return nativeauth.ErrSessionRevoked
	}
	s.RevokedAt = &at
	s.NotAfter = &at
	m.sessions[sessionID] = s
	return nil
}

func (m *memoryAuthStore) ReplaceRefreshToken(_ context.Context, sessionID, _ string, newHash string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for h, t := range m.refresh {
		if t.sessionID == sessionID {
			t.revoked = true
			m.refresh[h] = t
		}
	}
	m.refresh[newHash] = memoryRefreshToken{sessionID: sessionID}
	return nil
}

func (m *memoryAuthStore) RotateRefreshToken(_ context.Context, sessionID, _ string, oldHash, newHash string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.refresh[oldHash]
	if !ok || t.sessionID != sessionID {
		return nativeauth.ErrRefreshTokenInvalid
	}
	if t.revoked {
		return nativeauth.ErrRefreshTokenReused
	}
	t.revoked = true
	m.refresh[oldHash] = t
	m.refresh[newHash] = memoryRefreshToken{sessionID: sessionID}
	return nil
}

func (m *memoryAuthStore) ListVerifiedFactors(_ context.Context, userID string) ([]nativeauth.MFAFactorRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []nativeauth.MFAFactorRecord
	for _, f := range m.factors[userID] {
		if f.Status == "verified" {
			out = append(out, f)
		}
	}
	return out, nil
}

func (m *memoryAuthStore) UpdateWebAuthnSignCount(_ context.Context, factorID string, signCount uint32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for uid, list := range m.factors {
		for i := range list {
			if list[i].ID == factorID {
				list[i].SignCount = signCount
				m.factors[uid] = list
				return nil
			}
		}
	}
	return nativeauth.ErrFactorNotFound
}

func (m *memoryAuthStore) GetVerifiedEmailIdentity(_ context.Context, userID, provider string) (nativeauth.IdentityRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	rec, ok := m.identities[userID+":"+provider]
	if !ok {
		return nativeauth.IdentityRecord{}, errors.New("identity not found")
	}
	return rec, nil
}

func (m *memoryAuthStore) membership(userID string) (fixtureMembership, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	mem, ok := m.memberships[userID]
	return mem, ok
}

func (m *memoryAuthStore) SetTOTPRequired(required bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.totpRequired = required
}

func (m *memoryAuthStore) TOTPRequired(context.Context) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.totpRequired, nil
}

func (m *memoryAuthStore) SetSignupClosed(closed bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.signupClosed = closed
}

func (m *memoryAuthStore) IsSignupOpen(_ context.Context) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return !m.signupClosed, nil
}

func (m *memoryAuthStore) CreateUser(_ context.Context, email, encryptedPassword, segment, orgName string) (nativeauth.UserRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.signupClosed {
		return nativeauth.UserRecord{}, errSignupClosed
	}
	norm := strings.ToLower(strings.TrimSpace(email))
	if norm == "" || strings.TrimSpace(encryptedPassword) == "" {
		return nativeauth.UserRecord{}, errors.New("email and password hash required")
	}
	for _, existing := range m.users {
		if strings.EqualFold(existing.Email, norm) {
			return nativeauth.UserRecord{}, errEmailAlreadyExists
		}
	}
	uid := uuid.NewString()
	u := nativeauth.UserRecord{
		ID:               uid,
		Email:            norm,
		EncryptedPass:    encryptedPassword,
		PendingWorkspace: orgName,
	}
	// A pristine profile reserves first-owner signup before MFA enrollment.
	// Pre-seeded multi-user test fixtures retain their configured signup policy.
	if len(m.users) == 0 {
		m.signupClosed = true
	}
	m.users[uid] = u
	m.identities[uid+":email"] = nativeauth.IdentityRecord{
		ID:            uuid.NewString(),
		UserID:        uid,
		Provider:      "email",
		Email:         norm,
		EmailVerified: true,
	}
	_ = segment
	return u, nil
}

func (m *memoryAuthStore) SetMembership(mem fixtureMembership) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.memberships[mem.UserID] = mem
}

func (m *memoryAuthStore) UpdateOrgName(orgID, name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for uid, mem := range m.memberships {
		if mem.OrgID == orgID {
			mem.OrgName = name
			m.memberships[uid] = mem
		}
	}
}

// memoryActorResolver resolves an authenticated erpwire.Actor from either the verified
// kernel.CookieVault session or a valid Bearer JWT, re-checking live session and MFA state.
func newMemoryActorResolver(auth *erpcore.Authenticator, authStore *memoryAuthStore, nowFn func() time.Time) func(*http.Request) (context.Context, erpwire.Actor, error) {
	return func(r *http.Request) (context.Context, erpwire.Actor, error) {
		now := nowFn()
		req := r
		if sess, ok := kernel.SessionFromContext(r.Context()); ok {
			reqCopy := *r
			reqCopy.Header = r.Header.Clone()
			reqCopy.Header.Set("Authorization", "Bearer "+sess.AccessToken)
			req = &reqCopy
		}
		_, id, err := auth.RequestIdentity(req)
		if err != nil {
			return r.Context(), erpwire.Actor{}, err
		}
		if id.SessionID == "" {
			return r.Context(), erpwire.Actor{}, erpwire.ErrUnauthenticated
		}
		liveSess, err := authStore.GetSession(r.Context(), id.SessionID)
		if err != nil || liveSess.UserID != id.UserID || liveSess.RevokedAt != nil || (liveSess.NotAfter != nil && !now.Before(*liveSess.NotAfter)) {
			return r.Context(), erpwire.Actor{}, erpwire.ErrUnauthenticated
		}
		user, err := authStore.GetUserByID(r.Context(), id.UserID)
		if err != nil || (user.BannedUntil != nil && now.Before(*user.BannedUntil)) {
			return r.Context(), erpwire.Actor{}, erpwire.ErrUnauthenticated
		}
		if user.MustChangePassword {
			return r.Context(), erpwire.Actor{}, erpwire.ErrForbidden
		}
		factors, err := authStore.ListVerifiedFactors(r.Context(), id.UserID)
		if err != nil {
			return r.Context(), erpwire.Actor{}, erpwire.ErrAuthUnavailable
		}
		mem, ok := authStore.membership(id.UserID)
		if !ok {
			return r.Context(), erpwire.Actor{}, erpcore.ErrNoWorkspace
		}
		id.FactorStateKnown = true
		id.HasVerifiedFactor = len(factors) > 0
		// Mirrors private.session_assurance_allowed(): under the TOTP policy only an aal2 session with a factor passes.
		if required, _ := authStore.TOTPRequired(r.Context()); required && (!id.HasVerifiedFactor || id.Assurance != erpwire.AAL2) {
			return r.Context(), erpwire.Actor{}, erpwire.ErrStepUpRequired
		}
		// KB grants come from the role and kb_* fixture permissions; keep the site/department grants intact.
		withKB := mem
		withKB.Permissions = fixtureKBPermissions(mem)
		actor, err := erpwire.BindActor(id, withKB, false, now)
		if err != nil {
			return r.Context(), erpwire.Actor{}, err
		}
		return r.Context(), actor, nil
	}
}

// memoryERPStore is a race-safe in-memory erpwire.Store enforcing org_id isolation
// for -memory-fixture mode, mobile blank-local mode, and integration tests.
type memoryERPStore struct {
	auth        *memoryAuthStore
	blankMode   bool
	persistPath string
	mu          sync.RWMutex
	tables      map[string][]erpwire.Row
	nextID      int
}

var blankMemoryTableNames = []string{
	"chat_messages", "notes", "knowledge_note_links", "knowledge_document_acls", "agent_memories",
	"agent_memory_proposals", "agent_conversation_summaries", "agent_ocr_results",
	"knowledge_chunks", "drive_files", "meetings", "learn_modules",
	"agent_conversations", "network_peers", "clients", "deals", "telesale_calls",
	"pos_orders", "appointments", "clinic_encounters", "invoices", "quotes",
	"purchases", "vendors", "expenses", "inventory_items", "products",
	"warehouses", "requisitions", "employees", "payroll_runs", "org_units",
	"finance_ledger", "organizations",
	"kb_articles", "kb_conversations", "kb_messages", "kb_message_feedback",
	"ai_bots", "ai_bot_acl", "ai_bot_memories", "ai_bot_user_prefs", "ocr_templates", "stored_attachments", "workspace_it_policies", "account_invites", "it_governance_audit", roleTable, assignmentTable,
}

func newBlankMemoryERPStore(auth *memoryAuthStore, persistPath string) *memoryERPStore {
	tables := make(map[string][]erpwire.Row, len(blankMemoryTableNames))
	for _, name := range blankMemoryTableNames {
		tables[name] = []erpwire.Row{}
	}
	tables["organizations"] = []erpwire.Row{
		{"id": fixtureOrgID, "name": "obserp Workspace", "slug": "obserp"},
	}
	s := &memoryERPStore{
		auth:        auth,
		blankMode:   true,
		persistPath: strings.TrimSpace(persistPath),
		nextID:      1,
		tables:      tables,
	}
	s.loadPersistedTables()
	return s
}

var fixtureFactoryTables = []string{"data_factory_ingest_queue", "data_factory_connectors", "ai_bot_versions", "ai_bot_eval_cases", "ai_bot_benchmark_runs", "ai_bot_benchmark_results", "workflow_baselines", "workflow_telemetry_events", "ai_micro_feedback", "user_satisfaction_surveys", "optimization_backlog_items"}

func (s *memoryERPStore) loadPersistedTables() {
	s.seedITPolicyLocked(fixtureOrgID)
	for _, table := range fixtureFactoryTables {
		s.tables[table] = []erpwire.Row{}
	}
	for _, b := range defaultWorkflows() {
		b["org_id"] = fixtureOrgID
		b["id"] = uuid.NewString()
		s.tables[baselineTable] = append(s.tables[baselineTable], b)
	}
	if s.persistPath == "" {
		return
	}
	raw, err := os.ReadFile(s.persistPath)
	if err != nil || len(raw) == 0 {
		return
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	var loaded map[string][]erpwire.Row
	if dec.Decode(&loaded) != nil || len(loaded) == 0 {
		return
	}
	for k, rows := range loaded {
		if rows == nil {
			rows = []erpwire.Row{}
		}
		s.tables[k] = rows
	}
}

func (s *memoryERPStore) persistLocked() {
	if s.persistPath == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.persistPath), 0o700); err != nil {
		return
	}
	tables := s.tables
	if !s.blankMode {
		tables = map[string][]erpwire.Row{
			"agent_memories":         s.tables["agent_memories"],
			"agent_conversations":    s.tables["agent_conversations"],
			"operating_site_choices": s.tables["operating_site_choices"],
			"ai_bots":                s.tables["ai_bots"],
			"workspace_it_policies":  s.tables["workspace_it_policies"],
			roleTable:                s.tables[roleTable],
			assignmentTable:          s.tables[assignmentTable],
			"it_governance_audit":    s.tables["it_governance_audit"],
			"ocr_templates":          s.tables["ocr_templates"],
			"stored_attachments":     s.tables["stored_attachments"],
			"ai_bot_acl":             s.tables["ai_bot_acl"],
			"ai_bot_memories":        s.tables["ai_bot_memories"],
			"ai_bot_user_prefs":      s.tables["ai_bot_user_prefs"],
		}
		for _, t := range fixtureFactoryTables {
			tables[t] = s.tables[t]
		}
		for _, t := range fixtureKBTables {
			tables[t] = s.tables[t]
		}
	}
	encoded, err := json.Marshal(tables)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.persistPath), "erp_data-*.tmp")
	if err != nil {
		return
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(encoded); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return
	}
	_ = tmp.Chmod(0o600)
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return
	}
	if err := os.Rename(tmpPath, s.persistPath); err != nil {
		_ = os.Remove(tmpPath)
	}
}

// fixtureInvoices spreads synthetic invoices over the fixture's three operating
// sites (00000 head office, 00001 Chiang Mai, 00002 Phuket) with due dates
// relative to now, so the open, overdue, draft and paid tabs stay populated.
func fixtureInvoices(now time.Time) []erpwire.Row {
	day := func(offset int) string { return now.AddDate(0, 0, offset).Format(time.DateOnly) }
	rows := []erpwire.Row{}
	for _, f := range []struct {
		id, no, client, status, site string
		issued, due                  int
		subtotal, whtBps             int64
	}{
		{"inv1", "INV-2026-0142", "Siam Artisan Coffee Co.", "posted", "00000", -20, 10, 10000000, 300},
		{"inv2", "INV-00001-2026-000004", "Lanna EdTech Academy", "sent", "00001", -6, 24, 4250000, 300},
		{"inv3", "INV-00002-2026-000003", "Siam Property Hub", "sent", "00002", -38, -8, 8600000, 300},
		{"inv4", "INV-00002-2026-000002", "GreenLeaf Organic", "sent", "00002", -25, 5, 1875000, 0},
		{"inv5", "INV-00000-2026-000011", "Krua Thai Delight Co.", "paid", "00000", -40, -10, 3120000, 0},
		{"inv6", "INV-00001-2026-000005", "Doi Chang Origin Coffee", "draft", "00001", 0, 30, 960000, 0},
		{"inv7", "INV-00002-2026-000001", "Siam Property Hub", "paid", "00002", -70, -40, 5400000, 300},
		{"inv8", "INV-00001-2026-000003", "Chiang Mai Roasters", "overdue", "00001", -45, -15, 2380000, 300},
		{"inv9", "INV-00000-2026-000012", "Bangkok Dental Studio", "partially_paid", "00000", -12, 18, 6700000, 300},
		{"inv10", "INV-00000-2026-000013", "Thonglor Wellness", "draft", "00000", 0, 30, 1540000, 0},
	} {
		vat := f.subtotal * 7 / 100
		wht := f.subtotal * f.whtBps / 10000
		net := f.subtotal + vat - wht
		outstanding := net
		if f.status == "paid" || f.status == "draft" {
			outstanding = 0
		} else if f.status == "partially_paid" {
			outstanding = net / 2
		}
		rows = append(rows, erpwire.Row{
			"id": f.id, "org_id": fixtureOrgID, "doc_no": f.no, "client_name": f.client, "status": f.status,
			"branch_code": f.site, "operating_site_code": f.site, "issue_date": day(f.issued), "due_date": day(f.due),
			"subtotal_satang": f.subtotal, "vat_satang": vat, "wht_satang": wht,
			"total_satang": f.subtotal + vat, "net_satang": net, "outstanding_satang": outstanding,
		})
	}
	return rows
}

func newMemoryERPStore(auth *memoryAuthStore, persistPath string) *memoryERPStore {
	return newMemoryERPStoreForPack(auth, persistPath, fixturePackTrading)
}

// newMemoryERPStoreForPack seeds the trading fixture, then swaps in the hospital pack's rows when asked, before the
// persisted tables load over them.
func newMemoryERPStoreForPack(auth *memoryAuthStore, persistPath, pack string) *memoryERPStore {
	s := &memoryERPStore{
		auth:        auth,
		persistPath: persistPath,
		nextID:      10,
		tables: map[string][]erpwire.Row{
			"chat_messages": {
				{"id": "m1", "org_id": fixtureOrgID, "channel": "finance-close", "author_name": "Pim", "body": "Q4 withholding slips verified", "created_at": "2026-11-25T02:10:00Z"},
				{"id": "m2", "org_id": fixtureOrgID, "channel": "pos-ops", "author_name": "Ton", "body": "Sukhumvit counter settled ฿48,250.00", "created_at": "2026-11-25T02:35:00Z"},
			},
			"notes": {
				{"id": "n1", "org_id": fixtureOrgID, "title": "Close Nov 2026 VAT Book", "tags": "Verify PND53 withholding slips, input VAT 7%, and branch 02 cash settlement before monthly close.", "updated_at": "2026-11-25"},
				{"id": "n2", "org_id": fixtureOrgID, "title": "Branch 02 POS SOP", "tags": "PromptPay QR reconciliation procedure and shift variance tolerance for Sukhumvit counter.", "updated_at": "2026-11-24"},
			},
			"knowledge_note_links": {
				{"id": "knl1", "org_id": fixtureOrgID, "source_note_id": "n1", "target_kind": "note", "target_id": "n2", "target_ref": "n2", "display_label": "Branch 02 POS SOP"},
			},
			"agent_memories": {
				{"id": "mem1", "org_id": fixtureOrgID, "user_id": fixtureUserID, "content": "Default VAT rate is 7% and standard service withholding tax (PND53) is 3% in THB.", "kind": "fact", "confidence": json.Number("0.95"), "revision": int64(1), "source_conversation_id": "ac1", "created_at": "2026-11-25T08:00:00Z", "updated_at": "2026-11-25T08:00:00Z"},
				{"id": "mem2", "org_id": fixtureOrgID, "user_id": fixtureUserID, "content": "Prefer concise bilingual Thai/English financial summaries with exact satang/Baht alignment.", "kind": "preference", "confidence": json.Number("0.90"), "revision": int64(1), "source_conversation_id": "ac1", "created_at": "2026-11-25T08:05:00Z", "updated_at": "2026-11-25T08:05:00Z"},
			},
			"agent_memory_proposals":       {},
			"agent_conversation_summaries": {},
			"agent_ocr_results":            {},
			"knowledge_chunks":             {},
			"knowledge_document_acls":      {},
			"drive_files": {
				{"id": "df1", "org_id": fixtureOrgID, "name": "PND53-Nov2026.pdf", "mime_type": "application/pdf", "size_bytes": 184320, "updated_at": "2026-11-25"},
			},
			"meetings": {
				{"id": "mt1", "org_id": fixtureOrgID, "title": "Weekly Cashflow & Inventory", "starts_at": "2026-11-25T10:00:00+07:00", "room": "Sathorn-A", "attendees_count": 6},
			},
			"learn_modules": {
				{
					"id":             "lr1",
					"org_id":         fixtureOrgID,
					"title":          "PDPA & #662 Clinical Confidentiality",
					"title_th":       "หลักสูตร PDPA และการรักษาความลับทางคลินิก (#662)",
					"title_en":       "PDPA & #662 Clinical Confidentiality",
					"summary":        "Thai ERP sovereign compliance, clinical privacy controls, and tax ID masking (#773).",
					"track":          "Compliance",
					"completion_pct": 67,
					"lesson_count":   3,
					"lessons": []map[string]any{
						{"id": "ls1", "sort": 1, "kind": "article", "title_th": "หลักการแยกข้อมูลองค์กร (RLS)", "title_en": "Row-Level Tenant Isolation", "duration_s": 240, "status": "completed"},
						{"id": "ls2", "sort": 2, "kind": "article", "title_th": "ความลับเวชระเบียน #662", "title_en": "Clinical Record Secrecy #662", "duration_s": 300, "status": "completed"},
						{"id": "ls3", "sort": 3, "kind": "quiz", "title_th": "แบบทดสอบจริยธรรมข้อมูล", "title_en": "Data Ethics Assessment", "duration_s": 180, "question_count": 5, "status": "in_progress"},
					},
				},
			},
			"agent_conversations": {
				{
					"id":         "ac1",
					"org_id":     fixtureOrgID,
					"user_id":    fixtureUserID,
					"title":      "ภาพรวมการเงิน Q4 & สภาพคล่อง",
					"revision":   int64(2),
					"updated_at": "2026-11-25T10:00:00Z",
					"messages": []map[string]any{
						{"role": "user", "content": "ช่วยสรุปภาพรวมรายรับค้างรับและกระแสเงินสดของบริษัท"},
						{"role": "assistant", "content": "จากข้อมูลล่าสุด ใบแจ้งหนี้ INV-2026-0142 ยอดสุทธิ ฿104,000.00 และไปป์ไลน์ดีลรวม ฿185,000.00 พร้อมคำขอเบิกจ่ายรออนุมัติเรียบร้อยครับ"},
					},
				},
			},
			"network_peers": {
				{"id": "np1", "org_id": fixtureOrgID, "label": "bkk-hq-gateway", "transport": "pq-tls1.3", "latency_ms": 2, "status": "connected"},
			},
			"clients": {
				{"id": "c0000000-0000-0000-0000-000000000001", "org_id": fixtureOrgID, "name": "Siam Artisan Coffee Co.", "email": "ap@siamcoffee.co.th", "phone": "02-555-0101", "period": "this_month", "lifetime_satang": int64(48500000)},
				{"id": "c0000000-0000-0000-0000-000000000002", "org_id": fixtureOrgID, "name": "Lanna Wellness Clinic", "email": "billing@lannaclinic.th", "phone": "053-220-112", "period": "last_month", "lifetime_satang": int64(92100000)},
			},
			"deals": {
				{"id": "d1", "org_id": fixtureOrgID, "title": "Multi-branch POS Rollout", "stage": "proposal", "value_satang": int64(18500000), "owner_name": "Kanya"},
			},
			"telesale_calls": {
				{"id": "ts1", "org_id": fixtureOrgID, "lead_name": "Chiang Mai Roasters", "outcome": "demo_booked", "duration_sec": 312},
			},
			"pos_orders": {
				{"id": "po1", "org_id": fixtureOrgID, "receipt_no": "POS-20261125-0081", "total_satang": int64(142500), "payment_method": "PromptPay", "status": "settled"},
			},
			"appointments": {
				{"id": "ap1", "org_id": fixtureOrgID, "client_name": "Somchai Prasert", "scheduled_at": "2026-11-25T14:00:00+07:00", "branch_name": "Thonglor", "status": "confirmed"},
			},
			"clinic_encounters": {
				{"id": "cl1", "org_id": fixtureOrgID, "patient_name": "Somchai Prasert", "visit_date": "2026-11-25", "status": "completed", "soap_note": "S/O/A/P documented in chart"},
			},
			"invoices": fixtureInvoices(time.Now()),
			"quotes": {
				{"id": "qt1", "org_id": fixtureOrgID, "quote_no": "QT-2026-0088", "client_name": "Lanna Wellness Clinic", "status": "sent", "subtotal_satang": int64(5000000), "vat_satang": int64(350000), "total_satang": int64(5350000)},
			},
			"purchases": {
				{"id": "pu1", "org_id": fixtureOrgID, "po_no": "PO-2026-0031", "branch_code": "00000", "vendor_name": "Bangkok Thermal Paper Ltd.", "status": "received", "subtotal_satang": int64(2400000), "vat_satang": int64(168000), "wht_satang": int64(0), "total_satang": int64(2568000), "net_satang": int64(2568000)},
			},
			"vendors": {
				{"id": "v1", "org_id": fixtureOrgID, "name": "Bangkok Thermal Paper Ltd.", "tax_id_masked": "****1234", "payment_terms_days": 30, "home_branch": "00000", "total_satang": int64(18200000)},
			},
			"expenses": {
				{"id": "ex1", "org_id": fixtureOrgID, "claim_no": "EXP-2026-019", "branch_code": "00000", "category": "Utilities", "status": "approved", "subtotal_satang": int64(450000), "vat_satang": int64(31500), "wht_satang": int64(0), "net_satang": int64(481500)},
			},
			"inventory_items": {
				{"id": "iv1", "org_id": fixtureOrgID, "sku": "SKU-TH-001", "name": "Arabica Beans 1kg", "qty_on_hand": 240, "warehouse_code": "BKK-01", "branch_code": "00000"},
			},
			"products": {
				{"id": "pr1", "org_id": fixtureOrgID, "sku": "SKU-TH-001", "name": "Arabica Beans 1kg", "unit_price_satang": int64(68000), "unit": "bag", "home_branch": "00000"},
			},
			"warehouses": {
				{"id": "wh1", "org_id": fixtureOrgID, "code": "BKK-01", "name": "Bangkok Central Cold Room", "city": "Bangkok", "capacity_pct": 74, "home_branch": "00000"},
			},
			"requisitions": {
				{"id": "rq1", "org_id": fixtureOrgID, "req_no": "REQ-2026-051", "department": "Roastery", "status": "pending", "requested_by": "Ton"},
			},
			"employees": {
				{"id": "em1", "org_id": fixtureOrgID, "employee_code": "EMP-0001", "full_name": "Pimchanok S.", "department": "Finance", "title": "Chief Accountant", "home_branch": "00001", "hire_date": "2021-04-01", "termination_date": nil, "contract_ended": false},
			},
			"payroll_runs": {
				{"id": "py1", "org_id": fixtureOrgID, "period": "2026-11", "headcount": 28, "gross_satang": int64(98000000), "wht_satang": int64(3920000), "net_satang": int64(94080000), "status": "ready"},
			},
			"organizations": {
				{"id": fixtureOrgID, "name": fixtureOrgName, "slug": "cream-ledger"},
			},
			"org_units": {
				{"id": "ou1", "org_id": fixtureOrgID, "name": "Executive & Sovereign Ops", "parent_id": "", "manager_name": "Founder", "headcount": 28},
			},
			// The branch picker's demo company: a main branch and two sub-branches. org_branches
			// holds the tax-invoice branch with the same 5-digit code and its address.
			"org_sites": {
				{"org_id": fixtureOrgID, "site_code": "00000", "name": "สำนักงานใหญ่", "parent_site_code": nil},
				{"org_id": fixtureOrgID, "site_code": "00001", "name": "สาขาเชียงใหม่", "parent_site_code": "00000"},
				{"org_id": fixtureOrgID, "site_code": "00002", "name": "สาขาภูเก็ต", "parent_site_code": "00000"},
			},
			"org_branches": {
				{"org_id": fixtureOrgID, "branch_code": "00000", "name": "สำนักงานใหญ่", "address": "99 ถนนสุขุมวิท เขตวัฒนา กรุงเทพฯ", "active": true},
				{"org_id": fixtureOrgID, "branch_code": "00001", "name": "สาขาเชียงใหม่", "address": "12 ถนนนิมมานเหมินท์ อ.เมือง เชียงใหม่", "active": true},
				{"org_id": fixtureOrgID, "branch_code": "00002", "name": "สาขาภูเก็ต", "address": "45 ถนนถลาง อ.เมือง ภูเก็ต", "active": true},
			},
			"operating_site_choices": {},
		},
	}
	ledger := make([]erpwire.Row, 0, 120)
	for i := 1; i <= 120; i++ {
		sub := int64(10000 * i)
		vat := sub * 7 / 100
		total := sub + vat
		ledger = append(ledger, erpwire.Row{
			"id":              fmt.Sprintf("led-%05d", i),
			"org_id":          fixtureOrgID,
			"doc_no":          fmt.Sprintf("JV-2026-%05d", i),
			"posted_at":       "2026-11-25",
			"account_code":    "4100-REV",
			"description":     fmt.Sprintf("Ledger Entry #%05d", i),
			"subtotal_satang": sub,
			"vat_satang":      vat,
			"wht_satang":      int64(0),
			"total_satang":    total,
			"net_satang":      total,
		})
	}
	s.tables["finance_ledger"] = ledger
	s.tables["kb_articles"] = fixtureKBArticles()
	for _, t := range fixtureKBTables[1:] {
		s.tables[t] = []erpwire.Row{}
	}
	for _, t := range []string{"ai_bots", "ai_bot_acl", "ai_bot_memories", "ai_bot_user_prefs", "ocr_templates", "stored_attachments", "workspace_it_policies", "account_invites", "it_governance_audit", roleTable, assignmentTable} {
		s.tables[t] = []erpwire.Row{}
	}
	seedFixtureKBRBAC(s)
	if pack == fixturePackHospital {
		if err := s.applyHospitalPack(time.Now()); err != nil {
			panic(err) // the embedded pack is checked by tests; a bad copy must not start a half-trading demo
		}
	}
	s.loadPersistedTables()
	s.applySiteChoices()
	return s
}

// applySiteChoices restores saved operating sites into the memberships after a restart,
// as the database rereads private.operating_site_choices on every request.
func (s *memoryERPStore) applySiteChoices() {
	for _, row := range s.tables["operating_site_choices"] {
		userID := stringValue(row["user_id"])
		if mem, ok := s.auth.membership(userID); ok && mem.OrgID == stringValue(row["org_id"]) {
			mem.OperatingSite = stringValue(row["site_code"])
			s.auth.SetMembership(mem)
		}
	}
}

// selectOperatingSiteLocked mirrors public.select_operating_site: a null site is the
// all-branches view and a null remember keeps the saved flag.
func (tx *memoryERPTx) selectOperatingSiteLocked(args erpwire.Row) (json.RawMessage, error) {
	mem, ok := tx.store.auth.membership(tx.actorUserID)
	if !ok || mem.OrgID != tx.actorOrgID || stringValue(args["p_org_id"]) != tx.actorOrgID {
		return nil, erpwire.ErrForbidden
	}
	site, _ := args["p_site_code"].(string)
	choices := tx.store.tables["operating_site_choices"]
	index := slices.IndexFunc(choices, func(row erpwire.Row) bool {
		return stringValue(row["org_id"]) == tx.actorOrgID && stringValue(row["user_id"]) == tx.actorUserID
	})
	if index < 0 {
		choices = append(choices, erpwire.Row{"org_id": tx.actorOrgID, "user_id": tx.actorUserID, "remembered": false})
		index = len(choices) - 1
	}
	choices[index]["site_code"] = site
	if remember, ok := args["p_remember"].(bool); ok {
		choices[index]["remembered"] = remember
	}
	tx.store.tables["operating_site_choices"] = choices
	mem.OperatingSite = site
	tx.store.auth.SetMembership(mem)
	tx.store.persistLocked()
	return json.Marshal(site)
}

func (s *memoryERPStore) Read(_ context.Context, actor erpwire.Actor, fn func(erpwire.ReadTx) error) error {
	if actor.OrgID() == "" {
		return erpwire.ErrUnauthenticated
	}
	return fn(&memoryERPTx{store: s, actor: actor, actorOrgID: actor.OrgID(), actorUserID: actor.UserID()})
}

func (s *memoryERPStore) Write(_ context.Context, actor erpwire.Actor, fn func(erpwire.WriteTx) error) error {
	if actor.OrgID() == "" {
		return erpwire.ErrUnauthenticated
	}
	return fn(&memoryERPTx{store: s, actor: actor, actorOrgID: actor.OrgID(), actorUserID: actor.UserID()})
}

type memoryERPTx struct {
	store           *memoryERPStore
	actor           erpwire.Actor // the caller, for reads that filter by module grant (recent_flows)
	actorOrgID      string
	actorUserID     string
	feedbackTrigger bool // internal vote tally, like private.feedback_vote
	kbIndexer       bool // the server's KB indexer (kb_indexer on Postgres): every published article of the org
}

func (s *memoryERPStore) seedITPolicyLocked(orgID string) {
	p := defaultITPolicy()
	p["org_id"] = orgID
	s.tables["workspace_it_policies"] = append(s.tables["workspace_it_policies"], p)
}

func (s *memoryERPStore) EnsureOrg(orgID, orgName string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, row := range s.tables["organizations"] {
		if fmt.Sprint(row["id"]) == orgID {
			row["name"] = orgName
			return
		}
	}
	s.tables["organizations"] = append(s.tables["organizations"], erpwire.Row{
		"id":   orgID,
		"name": orgName,
		"slug": "workspace-" + orgID,
	})
	s.seedITPolicyLocked(orgID)
}

func matchesOrgScope(table string, row erpwire.Row, actorOrgID string) bool {
	if table == "organizations" {
		return fmt.Sprint(row["id"]) == actorOrgID
	}
	return fmt.Sprint(row["org_id"]) == actorOrgID
}

func (tx *memoryERPTx) Select(_ context.Context, q erpwire.Select) (erpwire.Selection, error) {
	tx.store.mu.RLock()
	defer tx.store.mu.RUnlock()
	all := tx.store.tables[q.Table]
	filtered := make([]erpwire.Row, 0, len(all))
	for _, row := range all {
		scoped := matchesOrgScope(q.Table, row, tx.actorOrgID)
		if q.Table == "profiles" {
			scoped = fmt.Sprint(row["id"]) == tx.actorUserID
		}
		if !scoped || !tx.fixtureRowVisible(q.Table, row) || !tx.fixtureBotRowVisible(q.Table, row) {
			continue
		}
		if matchesWhere(row, q.Where) && matchesAny(row, q.Any) {
			result := cloneRow(row)
			if q.Table == "expenses" && row["receipt_client_key"] != nil && !slices.Contains(q.Columns, "employee") {
				delete(result, "employee") // internal retry scope, not part of the expense list
			}
			filtered = append(filtered, result)
		}
	}
	total := int64(len(filtered))
	start := min(max(q.Offset, 0), len(filtered))
	end := len(filtered)
	if q.Limit > 0 && start+q.Limit < end {
		end = start + q.Limit
	}
	return erpwire.Selection{
		Rows:    filtered[start:end],
		Total:   &total,
		HasMore: end < len(filtered),
	}, nil
}

func (tx *memoryERPTx) ReadRPC(ctx context.Context, name string, args erpwire.Row) (json.RawMessage, error) {
	switch name {
	case "hospital_desk_queue":
		// Memory workspaces have no signed hospital shift assignments.
		return nil, erpwire.ErrForbidden
	case "workspace_acl":
		tx.store.mu.RLock()
		profileNames := make(map[string]string, len(tx.store.tables["profiles"]))
		for _, row := range tx.store.tables["profiles"] {
			if uid := stringValue(row["id"]); uid != "" {
				if fullName := strings.TrimSpace(stringValue(row["full_name"])); fullName != "" {
					profileNames[uid] = fullName
				}
			}
		}
		tx.store.mu.RUnlock()

		auth := tx.store.auth
		auth.mu.RLock()
		defer auth.mu.RUnlock()
		members := []erpwire.Row{}
		for id, membership := range auth.memberships {
			if membership.OrgID == tx.actorOrgID {
				name := auth.users[id].Email
				if fullName := profileNames[id]; fullName != "" {
					name = fullName
				}
				members = append(members, erpwire.Row{
					"id": id, "name": name, "base_role": membership.Role,
					"active": true, "roles": []erpwire.Role{membership.Role},
				})
			}
		}
		roles := []erpwire.Row{
			{"key": "owner", "th": "เจ้าของ", "en": "Owner"},
			{"key": "admin", "th": "ผู้ดูแลระบบ", "en": "Admin"},
			{"key": "technology_ops", "th": "ฝ่ายเทคโนโลยี", "en": "Technology Operations"},
			{"key": "accountant", "th": "นักบัญชี", "en": "Accountant"},
			{"key": "member", "th": "พนักงาน", "en": "Staff"},
		}
		return json.Marshal(erpwire.Row{"roles": roles, "members": members})
	case "ai_bot_acl_subjects":
		orgID := stringValue(args["p_org_id"])
		if orgID == "" {
			orgID = tx.actorOrgID
		}
		if orgID != tx.actorOrgID ||
			(tx.actor.Role() != erpwire.Owner && tx.actor.Role() != erpwire.Admin && governanceRole(tx.actor) != "technology_ops") {
			return nil, erpwire.ErrForbidden
		}
		userSet := map[string]bool{}
		roleSet := map[string]bool{
			"owner": true, "admin": true, "technology_ops": true, "accountant": true, "member": true,
		}
		branchSet := map[string]bool{}
		deptSet := map[string]bool{}

		auth := tx.store.auth
		auth.mu.RLock()
		for id, membership := range auth.memberships {
			if membership.OrgID != tx.actorOrgID {
				continue
			}
			if id != "" {
				userSet[id] = true
			}
			if membership.Role != "" {
				roleSet[string(membership.Role)] = true
			}
			for _, g := range membership.RoleGrants {
				if g.Inactive {
					continue
				}
				if g.RoleKey != "" {
					roleSet[g.RoleKey] = true
				}
				for _, sc := range g.SiteCodes {
					if sc != "" {
						branchSet[sc] = true
					}
				}
				for _, dc := range g.DepartmentCodes {
					if dc != "" {
						deptSet[dc] = true
					}
				}
			}
		}
		auth.mu.RUnlock()

		tx.store.mu.RLock()
		for _, r := range tx.store.tables["roles"] {
			rOrg := stringValue(r["org_id"])
			if rOrg == "" || rOrg == tx.actorOrgID {
				if k := stringValue(r["key"]); k != "" {
					roleSet[k] = true
				}
			}
		}
		for _, b := range tx.store.tables["org_branches"] {
			if stringValue(b["org_id"]) == tx.actorOrgID {
				if code := strings.TrimSpace(stringValue(b["branch_code"])); code != "" {
					branchSet[code] = true
				}
			}
		}
		for _, s := range tx.store.tables["org_sites"] {
			if stringValue(s["org_id"]) == tx.actorOrgID {
				if code := strings.TrimSpace(stringValue(s["site_code"])); code != "" {
					branchSet[code] = true
				}
			}
		}
		for _, d := range tx.store.tables["org_departments"] {
			if stringValue(d["org_id"]) == tx.actorOrgID {
				if id := strings.TrimSpace(stringValue(d["id"])); id != "" {
					deptSet[id] = true
				}
			}
		}
		for _, hdc := range tx.store.tables["hospital_department_catalog"] {
			if stringValue(hdc["org_id"]) == tx.actorOrgID {
				if code := strings.TrimSpace(stringValue(hdc["department_code"])); code != "" {
					deptSet[code] = true
				}
			}
		}
		for _, sb := range tx.store.tables["staff_role_bindings"] {
			if stringValue(sb["org_id"]) != tx.actorOrgID || sb["active"] == false {
				continue
			}
			for _, sc := range parseStringSlice(sb["site_codes"]) {
				if sc = strings.TrimSpace(sc); sc != "" {
					branchSet[sc] = true
				}
			}
			for _, dc := range parseStringSlice(sb["department_codes"]) {
				if dc = strings.TrimSpace(dc); dc != "" {
					deptSet[dc] = true
				}
			}
		}
		tx.store.mu.RUnlock()

		toSorted := func(m map[string]bool) []string {
			out := make([]string, 0, len(m))
			for k := range m {
				out = append(out, k)
			}
			slices.Sort(out)
			return out
		}
		return json.Marshal(erpwire.Row{
			"users":       toSorted(userSet),
			"roles":       toSorted(roleSet),
			"branches":    toSorted(branchSet),
			"departments": toSorted(deptSet),
		})
	case "my_reminders", "ai_inbox", "my_ai_routines":
		// Memory workspaces keep no reminder schedules; the SQL function answers an empty list.
		return json.RawMessage(`[]`), nil
	case "assistant_workspace_profiles":
		return json.RawMessage(`{"model":"qwen3.5:9b-q4_k_m","profiles":["Finance Close","Clinic Intake","Inventory Replenish"]}`), nil
	case "company_arcade_snapshot":
		if tx.store.blankMode {
			return json.RawMessage(`{"zones":[]}`), nil
		}
		return json.RawMessage(`{"zones":[{"id":"hq","name":"Bangkok HQ","active_agents":4}]}`), nil
	case "customer_segments_overview":
		if tx.store.blankMode {
			return json.RawMessage(`{"segments":[]}`), nil
		}
		return json.RawMessage(`{"segments":[{"name":"VIP Recurring","count":48,"revenue_baht":"1480000.00"}]}`), nil
	case "assistant_finance_snapshot":
		if tx.store.blankMode {
			return tx.readBlankFinanceSnapshot()
		}
		// Same shape as the SQL function: satang and counts as text, no Baht fields.
		// unpaid_invoice_count: the issued invoices above not yet paid (inv1-inv4, inv8, inv9).
		// pending_claims: pending payment claims; pending_expense_claims: submitted, unarchived expense claims (merge
		// decision 20261231099000). The seeded expense is approved, so no expense claim waits.
		return json.RawMessage(`{"cash_balance_known":true,"cash_balance_satang":"85000000","unpaid_satang":"24850000","unpaid_invoice_count":"6","pending_claims_satang":"0","pending_expense_claims_count":"0","pending_expense_claims_satang":"0","monthly_burn_satang":"1250000"}`), nil
	case "read_financial_settings":
		return json.RawMessage(`{"vat_rate_bps":700,"wht_default_bps":300,"currency":"THB"}`), nil
	case "ops_health_snapshot":
		return json.RawMessage(`{"sqlite_aead":"healthy","pqtls":"X25519MLKEM768","osjail":"active"}`), nil
	case "recent_flows":
		return tx.fixtureFlows()
	case "scene_counts":
		return tx.fixtureSceneCounts()
	case "knowledge_vector_available":
		return json.RawMessage(`false`), nil
	case "hr_approvers":
		// Memory workspaces have no staff accounts to choose from.
		return json.RawMessage(`{"people":[],"approvers":[],"every_branch":true,"branches":[],"elsewhere":[]}`), nil
	case "my_expense_approver":
		return json.RawMessage(`{"assigned":false,"name":null,"ask":[]}`), nil
	case "expense_seen_before":
		return json.RawMessage(`{"seen":false,"same_picture":false,"numbers":[]}`), nil
	case "operating_site_remembered":
		tx.store.mu.RLock()
		defer tx.store.mu.RUnlock()
		for _, row := range tx.store.tables["operating_site_choices"] {
			if stringValue(row["org_id"]) == tx.actorOrgID && stringValue(row["user_id"]) == tx.actorUserID {
				return json.Marshal(row["remembered"] == true)
			}
		}
		return json.RawMessage(`false`), nil
	case "erp_hr_leave_request_ids":
		// As 20261231100000: directory ids to their member (user) ids, then that org's leave rows naming them.
		tx.store.mu.RLock()
		defer tx.store.mu.RUnlock()
		asked, _ := args["p_employees"].([]string)
		members := []string{}
		for _, row := range tx.store.tables["employees"] {
			if stringValue(row["org_id"]) == tx.actorOrgID && slices.Contains(asked, stringValue(row["id"])) {
				if id := stringValue(row["member_id"]); id != "" {
					members = append(members, id)
				}
			}
		}
		ids := []string{}
		for _, row := range tx.store.tables["leave_requests"] {
			if stringValue(row["org_id"]) == tx.actorOrgID && slices.Contains(members, stringValue(row["employee_id"])) {
				ids = append(ids, stringValue(row["id"]))
			}
		}
		return json.Marshal(ids)
	case "crm_assigned_client_ids":
		tx.store.mu.RLock()
		defer tx.store.mu.RUnlock()
		ids := []string{}
		for _, table := range []string{"deals", "quotes"} {
			for _, row := range tx.store.tables[table] {
				if stringValue(row["org_id"]) == tx.actorOrgID && stringValue(row["owner_user_id"]) == tx.actorUserID {
					if id := stringValue(row["client_id"]); id != "" && !slices.Contains(ids, id) {
						ids = append(ids, id)
					}
				}
			}
		}
		return json.Marshal(ids)
	case "knowledge_index_candidates":
		return tx.readKnowledgeIndexCandidates(args)
	case "knowledge_search":
		return tx.readKnowledgeSearch(args)
	case "kb_suggestions":
		return tx.readKBSuggestions(args)
	case "kb_manage_context":
		return tx.readKBManageContext()
	case "kb_article_history":
		return tx.readKBArticleHistory(args)
	case "kb_audit_feed":
		return tx.readKBAuditFeed()
	case "kb_article_neighbours":
		return tx.readKBArticleNeighbours(args)
	default:
		return json.RawMessage(`{}`), nil
	}
}

func (tx *memoryERPTx) readBlankFinanceSnapshot() (json.RawMessage, error) {
	tx.store.mu.RLock()
	defer tx.store.mu.RUnlock()
	// pending_claims means pending payment claims (merge decision 20261231099000); the fixture has no payment claims.
	var cashSatang, receivableSatang, payableSatang, invoicedSatang, pipelineSatang int64
	var unpaidCount, expenseClaimCount int
	var expenseClaimSatang int64
	for _, inv := range tx.store.tables["invoices"] {
		if fmt.Sprint(inv["org_id"]) != tx.actorOrgID {
			continue
		}
		st := strings.ToLower(stringValue(inv["status"]))
		net := int64Value(inv["net_satang"])
		if net <= 0 {
			net = int64Value(inv["total_satang"])
		}
		if st == "paid" {
			cashSatang += net
			invoicedSatang += net
		} else if st != "cancelled" && st != "draft" && st != "void" {
			outstanding := net
			if _, has := inv["outstanding_satang"]; has {
				outstanding = int64Value(inv["outstanding_satang"])
			}
			if outstanding > 0 {
				unpaidCount++
			}
			receivableSatang += outstanding
			invoicedSatang += net
		}
	}
	for _, pos := range tx.store.tables["pos_orders"] {
		if fmt.Sprint(pos["org_id"]) == tx.actorOrgID && strings.ToLower(stringValue(pos["status"])) == "settled" {
			amt := int64Value(pos["total_satang"])
			cashSatang += amt
			invoicedSatang += amt
		}
	}
	for _, exp := range tx.store.tables["expenses"] {
		if fmt.Sprint(exp["org_id"]) != tx.actorOrgID {
			continue
		}
		if !matchesWhere(exp, rpcutil.UnarchivedPredicates("expenses")) {
			continue
		}
		if strings.ToLower(stringValue(exp["status"])) == "submitted" {
			expenseClaimCount++
			expenseClaimSatang += int64Value(exp["net_satang"])
		}
	}
	for _, deal := range tx.store.tables["deals"] {
		if fmt.Sprint(deal["org_id"]) != tx.actorOrgID {
			continue
		}
		st := strings.ToLower(stringValue(deal["stage"]))
		if st != "lost" && st != "won" {
			pipelineSatang += int64Value(deal["value_satang"])
		}
	}
	return json.Marshal(map[string]any{
		"cash_balance_satang":           cashSatang,
		"invoiced_total_satang":         invoicedSatang,
		"pending_claims_satang":         payableSatang,
		"pending_expense_claims_count":  strconv.Itoa(expenseClaimCount),
		"pending_expense_claims_satang": strconv.FormatInt(expenseClaimSatang, 10),
		"pending_expense_claims_baht":   money.FormatBaht(money.Satang(expenseClaimSatang)),
		"pipeline_satang":               pipelineSatang,
		"unpaid_satang":                 strconv.FormatInt(receivableSatang, 10),
		"unpaid_invoice_count":          strconv.Itoa(unpaidCount),
		"cash_baht":                     money.FormatBaht(money.Satang(cashSatang)),
		"receivable_baht":               money.FormatBaht(money.Satang(receivableSatang)),
		"payable_baht":                  money.FormatBaht(money.Satang(payableSatang)),
	})
}

// Personal memory and OCR sources have the same owner boundary as their SQL RLS policies.
func (tx *memoryERPTx) ownsPrivateRow(row erpwire.Row) bool {
	return stringValue(row["org_id"]) == tx.actorOrgID && stringValue(row["user_id"]) == tx.actorUserID
}

func (tx *memoryERPTx) readKnowledgeIndexCandidates(args erpwire.Row) (json.RawMessage, error) {
	lim := int(int64Value(args["p_limit"]))
	if lim <= 0 || lim > 50 {
		lim = 20
	}
	tx.store.mu.RLock()
	defer tx.store.mu.RUnlock()

	indexed := make(map[string]bool)
	for _, c := range tx.store.tables["knowledge_chunks"] {
		if fmt.Sprint(c["org_id"]) == tx.actorOrgID {
			indexed[fmt.Sprint(c["source_kind"])+":"+fmt.Sprint(c["source_id"])] = true
		}
	}

	var out []ragIndexCandidate
	kinds := kbSourceKindsArg(args)
	addCand := func(kind, id, body string) {
		body = strings.TrimSpace(body)
		if id == "" || body == "" || indexed[kind+":"+id] || len(out) >= lim || !kbKindWanted(kinds, kind) {
			return
		}
		out = append(out, ragIndexCandidate{
			SourceKind:   kind,
			SourceID:     id,
			SourceSHA256: sha256Hex(body),
			Body:         body,
		})
	}
	for _, r := range tx.store.tables["notes"] {
		if fmt.Sprint(r["org_id"]) == tx.actorOrgID && (tx.kbIndexer || tx.noteReadable(r)) {
			addCand("note", stringValue(r["id"]), stringValue(r["title"])+"\n\n"+stringValue(r["tags"]))
		}
	}
	for _, r := range tx.store.tables["agent_memories"] {
		if tx.ownsPrivateRow(r) && r["agent_id"] == nil {
			addCand("memory", stringValue(r["id"]), stringValue(r["content"]))
		}
	}
	// SQL indexes ocr_documents here, never the assistant's private scans.
	for _, r := range tx.store.tables["invoices"] {
		if fmt.Sprint(r["org_id"]) == tx.actorOrgID {
			addCand("invoice", stringValue(r["id"]), "Invoice "+stringValue(r["doc_no"])+" · "+stringValue(r["client_name"])+" · "+stringValue(r["status"]))
		}
	}
	for _, r := range tx.store.tables["quotes"] {
		if fmt.Sprint(r["org_id"]) == tx.actorOrgID {
			addCand("quote", stringValue(r["id"]), "Quotation "+stringValue(r["quote_no"])+" · "+stringValue(r["client_name"]))
		}
	}
	for _, r := range tx.store.tables["purchases"] {
		if fmt.Sprint(r["org_id"]) == tx.actorOrgID {
			addCand("purchase_order", stringValue(r["id"]), "Purchase Order "+stringValue(r["po_no"])+" · "+stringValue(r["vendor_name"]))
		}
	}
	// Newest first, as kb_index_pending orders them: a just-published article is indexed before older ones.
	articles := slices.Clone(tx.store.tables["kb_articles"])
	slices.SortStableFunc(articles, func(a, b erpwire.Row) int {
		return strings.Compare(stringValue(b["updated_at"]), stringValue(a["updated_at"]))
	})
	for _, r := range articles {
		if _, body, ok := tx.kbArticleSource(stringValue(r["id"])); ok {
			addCand(kbSourceKind, stringValue(r["id"]), body)
		}
	}
	return json.Marshal(out)
}

func (tx *memoryERPTx) fixtureSourceMetadata(kind, id string) (module, title, href, body string) {
	switch kind {
	case "note":
		for _, r := range tx.store.tables["notes"] {
			if fmt.Sprint(r["org_id"]) == tx.actorOrgID && stringValue(r["id"]) == id && (tx.kbIndexer || tx.noteReadable(r)) {
				t := stringValue(r["title"])
				return "notes", t, "/notes", t + "\n\n" + stringValue(r["tags"])
			}
		}
	case "memory":
		for _, r := range tx.store.tables["agent_memories"] {
			if tx.ownsPrivateRow(r) && r["agent_id"] == nil && stringValue(r["id"]) == id {
				k := stringValue(r["kind"])
				return "assistant", "Memory (" + k + ")", "/assistant", stringValue(r["content"])
			}
		}
	case "invoice":
		for _, r := range tx.store.tables["invoices"] {
			if fmt.Sprint(r["org_id"]) == tx.actorOrgID && stringValue(r["id"]) == id {
				d := stringValue(r["doc_no"])
				return "finance", d, "/finance", "Invoice " + d + " · " + stringValue(r["client_name"]) + " · " + stringValue(r["status"])
			}
		}
	case "quote":
		for _, r := range tx.store.tables["quotes"] {
			if fmt.Sprint(r["org_id"]) == tx.actorOrgID && stringValue(r["id"]) == id {
				q := stringValue(r["quote_no"])
				return "quotes", q, "/quotes", "Quotation " + q + " · " + stringValue(r["client_name"])
			}
		}
	case kbSourceKind:
		if title, body, ok := tx.kbArticleSource(id); ok {
			return "assistant", title, kbArticleURL(id), body
		}
	case "purchase_order":
		for _, r := range tx.store.tables["purchases"] {
			if fmt.Sprint(r["org_id"]) == tx.actorOrgID && stringValue(r["id"]) == id {
				p := stringValue(r["po_no"])
				return "purchases", p, "/purchases", "Purchase Order " + p + " · " + stringValue(r["vendor_name"])
			}
		}
	}
	return "", "", "", ""
}

func (tx *memoryERPTx) readKnowledgeSearch(args erpwire.Row) (json.RawMessage, error) {
	lim := int(int64Value(args["p_limit"]))
	if lim <= 0 || lim > 50 {
		lim = 24
	}
	rawTerms := parseStringSlice(args["p_terms"])
	terms := make([]string, 0, len(rawTerms))
	for _, t := range rawTerms {
		normTerm := strings.ToLower(composeThaiNormalized(strings.TrimSpace(t)))
		if normTerm != "" {
			terms = append(terms, normTerm)
		}
	}
	queryVec, _ := args["p_embedding"].([]float32)
	embedModel := stringValue(args["p_embedding_model"])
	kinds := kbSourceKindsArg(args)

	tx.store.mu.RLock()
	defer tx.store.mu.RUnlock()

	type hitRow struct {
		Leg        string  `json:"leg"`
		Rank       int     `json:"rank"`
		Score      float64 `json:"score"`
		ChunkID    string  `json:"chunk_id"`
		SourceKind string  `json:"source_kind"`
		SourceID   string  `json:"source_id"`
		Module     string  `json:"module"`
		Ordinal    int     `json:"ordinal"`
		Title      string  `json:"title"`
		Href       string  `json:"href"`
		Content    string  `json:"content"`
		CreatedAt  string  `json:"created_at"`
	}

	var lexHits []hitRow
	var vecHits []hitRow
	for _, chunk := range tx.store.tables["knowledge_chunks"] {
		if fmt.Sprint(chunk["org_id"]) != tx.actorOrgID {
			continue
		}
		kind := stringValue(chunk["source_kind"])
		if !kbKindWanted(kinds, kind) {
			continue
		}
		if kind == "memory" || kind == "ocr" || kind == "note" || kind == kbSourceKind {
			// Recheck the source even for chunks indexed by an earlier session.
			module, _, _, _ := tx.fixtureSourceMetadata(kind, stringValue(chunk["source_id"]))
			if module == "" {
				continue
			}
		}
		content := stringValue(chunk["content"])
		lower := strings.ToLower(composeThaiNormalized(content))
		if len(terms) > 0 {
			score := 0.0
			for _, term := range terms {
				if cnt := strings.Count(lower, term); cnt > 0 {
					score += 1.0 + 0.25*float64(min(cnt, 4)-1)
				}
			}
			if score > 0 {
				lexHits = append(lexHits, hitRow{
					Leg:        "lexical",
					Score:      score,
					ChunkID:    stringValue(chunk["id"]),
					SourceKind: stringValue(chunk["source_kind"]),
					SourceID:   stringValue(chunk["source_id"]),
					Module:     stringValue(chunk["module"]),
					Ordinal:    int(int64Value(chunk["ordinal"])),
					Title:      stringValue(chunk["title"]),
					Href:       stringValue(chunk["href"]),
					Content:    content,
					CreatedAt:  stringValue(chunk["created_at"]),
				})
			}
		}
		if len(queryVec) >= 16 && embedModel != "" && stringValue(chunk["embedding_model"]) == embedModel {
			if cVec, ok := chunk["embedding"].([]float32); ok && len(cVec) == len(queryVec) {
				sim := cosineSimilarity32(queryVec, cVec)
				if sim > 0 {
					vecHits = append(vecHits, hitRow{
						Leg:        "vector",
						Score:      sim,
						ChunkID:    stringValue(chunk["id"]),
						SourceKind: stringValue(chunk["source_kind"]),
						SourceID:   stringValue(chunk["source_id"]),
						Module:     stringValue(chunk["module"]),
						Ordinal:    int(int64Value(chunk["ordinal"])),
						Title:      stringValue(chunk["title"]),
						Href:       stringValue(chunk["href"]),
						Content:    content,
						CreatedAt:  stringValue(chunk["created_at"]),
					})
				}
			}
		}
	}

	sort.SliceStable(lexHits, func(i, j int) bool { return lexHits[i].Score > lexHits[j].Score })
	if len(lexHits) > lim {
		lexHits = lexHits[:lim]
	}
	for i := range lexHits {
		lexHits[i].Rank = i + 1
	}

	sort.SliceStable(vecHits, func(i, j int) bool { return vecHits[i].Score > vecHits[j].Score })
	if len(vecHits) > lim {
		vecHits = vecHits[:lim]
	}
	for i := range vecHits {
		vecHits[i].Rank = i + 1
	}

	out := append(lexHits, vecHits...)
	return json.Marshal(out)
}

func (tx *memoryERPTx) Command(_ context.Context, name string, args erpwire.Row) (json.RawMessage, error) {
	tx.store.mu.Lock()
	defer tx.store.mu.Unlock()
	nowStr := time.Now().UTC().Format(time.RFC3339)

	switch name {
	case "kb_article_command":
		return tx.kbArticleCommandLocked(args)
	case "kb_set_author_departments":
		return tx.kbSetAuthorDepartmentsLocked(args)
	case "kb_record_ask_audit":
		return tx.kbRecordAskAuditLocked(args)
	case "select_operating_site":
		return tx.selectOperatingSiteLocked(args)
	case "seed_default_ai_bots":
		return tx.seedDefaultAIBotsLocked(args, nowStr)
	case "confirm_agent_memory":
		propID := stringValue(args["p_proposal_id"])
		for i, prop := range tx.store.tables["agent_memory_proposals"] {
			if tx.ownsPrivateRow(prop) && stringValue(prop["id"]) == propID {
				tx.store.tables["agent_memory_proposals"][i]["confirmed_at"] = nowStr
				memRow := erpwire.Row{
					"id":                     propID,
					"org_id":                 tx.actorOrgID,
					"user_id":                prop["user_id"],
					"content":                prop["content"],
					"kind":                   "preference",
					"confidence":             json.Number("1"),
					"revision":               int64(0),
					"source_conversation_id": prop["conversation_id"],
					"created_at":             nowStr,
					"updated_at":             nowStr,
				}
				if site := tx.actor.SiteSelection().Site; site != "" {
					memRow["site_codes"] = []string{site}
				}
				tx.store.tables["agent_memories"] = append([]erpwire.Row{memRow}, tx.store.tables["agent_memories"]...)
				tx.store.persistLocked()
				return json.Marshal(propID)
			}
		}
		return nil, erpwire.ErrNotFound

	case "edit_agent_memory":
		memID := stringValue(args["p_memory_id"])
		wantRev := int64Value(args["p_revision"])
		for i, m := range tx.store.tables["agent_memories"] {
			if tx.ownsPrivateRow(m) && stringValue(m["id"]) == memID {
				if int64Value(m["revision"]) != wantRev {
					return nil, errors.New("memory revision conflict")
				}
				if c := strings.TrimSpace(stringValue(args["p_content"])); c != "" {
					tx.store.tables["agent_memories"][i]["content"] = c
				}
				if k := stringValue(args["p_kind"]); k != "" {
					tx.store.tables["agent_memories"][i]["kind"] = k
				}
				if conf, exists := args["p_confidence"]; exists && conf != nil {
					tx.store.tables["agent_memories"][i]["confidence"] = conf
				}
				tx.store.tables["agent_memories"][i]["revision"] = wantRev + 1
				tx.store.tables["agent_memories"][i]["updated_at"] = nowStr
				// Mirror PG knowledge_chunks_stale trigger by clearing chunks for edited memory.
				tx.dropFixtureChunksLocked("memory", memID)
				tx.store.persistLocked()
				return json.Marshal(memID)
			}
		}
		return nil, erpwire.ErrNotFound
	default:
		return json.RawMessage(`{}`), nil
	}
}

func (tx *memoryERPTx) dropFixtureChunksLocked(sourceKind, sourceID string) {
	kept := make([]erpwire.Row, 0, len(tx.store.tables["knowledge_chunks"]))
	for _, c := range tx.store.tables["knowledge_chunks"] {
		if fmt.Sprint(c["org_id"]) == tx.actorOrgID && stringValue(c["source_kind"]) == sourceKind && stringValue(c["source_id"]) == sourceID {
			continue
		}
		kept = append(kept, c)
	}
	tx.store.tables["knowledge_chunks"] = kept
}

func (tx *memoryERPTx) dropFixtureACLLocked(sourceKind, sourceID string) {
	kept := make([]erpwire.Row, 0, len(tx.store.tables["knowledge_document_acls"]))
	for _, a := range tx.store.tables["knowledge_document_acls"] {
		if fmt.Sprint(a["org_id"]) == tx.actorOrgID && stringValue(a["source_kind"]) == sourceKind && stringValue(a["source_id"]) == sourceID {
			continue
		}
		kept = append(kept, a)
	}
	tx.store.tables["knowledge_document_acls"] = kept
}

func (tx *memoryERPTx) Insert(_ context.Context, ins erpwire.Insert) ([]erpwire.Row, error) {
	tx.store.mu.Lock()
	defer tx.store.mu.Unlock()
	out := make([]erpwire.Row, 0, len(ins.Rows))
rows:
	for _, r := range ins.Rows {
		if supplied, hasOrg := r["org_id"]; hasOrg && fmt.Sprint(supplied) != tx.actorOrgID {
			return nil, erpwire.ErrForbidden
		}
		if err := tx.fixtureRowWritable(ins.Table); err != nil {
			return nil, err
		}
		if ins.Table == "it_governance_audit" {
			role := governanceRole(tx.actor)
			if r["actor_user_id"] != tx.actorUserID || r["actor_role"] != role || (role != "owner" && role != "admin" && role != "technology_ops") {
				return nil, erpwire.ErrForbidden
			}
		}
		if err := tx.fixtureBotTableWritable(ins.Table); err != nil {
			return nil, err
		}
		keyedExpense := ins.Table == "expenses" && stringValue(r["receipt_client_key"]) != ""
		if keyedExpense {
			// Match capture_expense_claim under the same lock as the insert.
			for _, old := range tx.store.tables["expenses"] {
				if old["org_id"] != tx.actorOrgID || !strings.EqualFold(stringValue(old["receipt_client_key"]), stringValue(r["receipt_client_key"])) {
					continue
				}
				if stringValue(old["employee"]) == "" {
					// An old fixture cannot prove who filed it. Don't disclose it or duplicate it.
					return nil, &rpcutil.Refusal{Status: http.StatusConflict, Code: "expense_retry_unknown"}
				}
				if old["employee"] == tx.actorUserID {
					out = append(out, expenseReplayReference(tx.actorOrgID, stringValue(old["id"]), stringValue(old["claim_no"]), ins.Returning))
					continue rows
				}
			}
		}
		tx.store.nextID++
		cloned := cloneRow(r)
		cloned["org_id"] = tx.actorOrgID
		if fixtureOwnRowTable(ins.Table) {
			cloned["user_id"] = tx.actorUserID
			if _, hasTS := cloned["created_at"]; !hasTS {
				cloned["created_at"] = fixtureNow()
			}
		}
		if _, hasID := cloned["id"]; !hasID {
			cloned["id"] = uuid.NewString()
		}
		switch ins.Table {
		case roleTable:
			if err := tx.checkFixtureRoleLocked(cloned); err != nil {
				return nil, err
			}
			cloned["created_at"], cloned["updated_at"] = fixtureNow(), fixtureNow()
			tx.store.auditRoleLocked(tx.actor, "create", stringValue(cloned["id"]), "")
		case "clients":
			if _, hasSatang := cloned["lifetime_satang"]; !hasSatang {
				cloned["lifetime_satang"] = int64(0)
			}
		case "quotes":
			if qNo, _ := cloned["quote_no"].(string); strings.TrimSpace(qNo) == "" {
				cloned["quote_no"] = fmt.Sprintf("QT-%s-%04d", time.Now().UTC().Format("2006"), tx.store.nextID)
			}
			if _, hasStatus := cloned["status"]; !hasStatus {
				cloned["status"] = "draft"
			}
		case "expenses":
			if keyedExpense {
				cloned["employee"] = tx.actorUserID
			}
			delete(cloned, "receipt_picture") // no claim page reads it here, and the store is one JSON file
			// The database numbers claims (EXP-<year>-<n>); the fixture does the same when none is given.
			if no, _ := cloned["claim_no"].(string); strings.TrimSpace(no) == "" {
				cloned["claim_no"] = fmt.Sprintf("EXP-%s-%03d", time.Now().UTC().Format("2006"), tx.store.nextID)
			}
		case "vendors":
			if rawTax, _ := cloned["tax_id_masked"].(string); strings.TrimSpace(rawTax) != "" {
				trimmed := strings.TrimSpace(rawTax)
				if len(trimmed) > 4 {
					cloned["tax_id_masked"] = "**********" + trimmed[len(trimmed)-3:]
				}
			}
			if _, hasTotal := cloned["total_satang"]; !hasTotal {
				cloned["total_satang"] = int64(0)
			}
		case "org_units":
			if _, hasHeadcount := cloned["headcount"]; !hasHeadcount {
				cloned["headcount"] = 1
			}
			if _, hasManager := cloned["manager_name"]; !hasManager {
				cloned["manager_name"] = "Department Lead"
			}
		case "chat_messages":
			if _, hasTS := cloned["created_at"]; !hasTS {
				cloned["created_at"] = time.Now().UTC().Format(time.RFC3339)
			}
		case "agent_conversations":
			cloned["updated_at"] = time.Now().UTC().Format(time.RFC3339)
		case "ai_bots":
			nowStr := time.Now().UTC().Format(time.RFC3339)
			if _, has := cloned["created_at"]; !has {
				cloned["created_at"] = nowStr
			}
			if _, has := cloned["updated_at"]; !has {
				cloned["updated_at"] = nowStr
			}
		case "ai_bot_memories":
			if stringValue(cloned["source"]) == "auto" && stringValue(cloned["scope"]) != "user_private" {
				return nil, erpwire.ErrBadArguments
			}
			nowStr := time.Now().UTC().Format(time.RFC3339)
			if _, has := cloned["created_at"]; !has {
				cloned["created_at"] = nowStr
			}
			if _, has := cloned["updated_at"]; !has {
				cloned["updated_at"] = nowStr
			}
		case "ai_bot_user_prefs":
			cloned["updated_at"] = time.Now().UTC().Format(time.RFC3339)
		case "agent_ocr_results", "stored_attachments":
			site := tx.actor.SiteSelection().Site
			if !tx.ownsPrivateRow(cloned) || cloned["site_code"] != site || tx.actor.AuthorizeScope("assistant", "create", site, "", time.Now()) != nil {
				return nil, erpwire.ErrForbidden
			}
			if ins.Table == "stored_attachments" && !tx.fixtureFileBindingLocked(cloned) {
				return nil, erpwire.ErrForbidden
			}
			if _, hasTS := cloned["created_at"]; !hasTS {
				cloned["created_at"] = time.Now().UTC().Format(time.RFC3339)
			}
		case "knowledge_chunks":
			srcKind := stringValue(cloned["source_kind"])
			srcID := stringValue(cloned["source_id"])
			ordinal := int64Value(cloned["ordinal"])
			duplicate := false
			for _, existing := range tx.store.tables["knowledge_chunks"] {
				if fmt.Sprint(existing["org_id"]) == tx.actorOrgID &&
					stringValue(existing["source_kind"]) == srcKind &&
					stringValue(existing["source_id"]) == srcID &&
					int64Value(existing["ordinal"]) == ordinal {
					duplicate = true
					break
				}
			}
			if duplicate && ins.IgnoreConflicts {
				continue
			}
			mod, title, href, body := tx.fixtureSourceMetadata(srcKind, srcID)
			runes := []rune(body)
			sStart := int(int64Value(cloned["span_start"]))
			sEnd := int(int64Value(cloned["span_end"]))
			if body == "" || sStart < 0 || sEnd <= sStart || sEnd > len(runes) {
				return nil, erpwire.ErrBadArguments
			}
			cloned["module"] = mod
			cloned["title"] = title
			cloned["href"] = href
			cloned["content"] = string(runes[sStart:sEnd])
			cloned["created_at"] = time.Now().UTC().Format(time.RFC3339)
		case "agent_conversation_summaries":
			convID := stringValue(cloned["conversation_id"])
			kept := make([]erpwire.Row, 0, len(tx.store.tables["agent_conversation_summaries"]))
			for _, existing := range tx.store.tables["agent_conversation_summaries"] {
				if fmt.Sprint(existing["org_id"]) == tx.actorOrgID && stringValue(existing["conversation_id"]) == convID {
					continue
				}
				kept = append(kept, existing)
			}
			tx.store.tables["agent_conversation_summaries"] = kept
			cloned["created_at"] = time.Now().UTC().Format(time.RFC3339)
		}
		tx.store.tables[ins.Table] = append([]erpwire.Row{cloned}, tx.store.tables[ins.Table]...)
		result := cloneRow(cloned)
		if keyedExpense {
			delete(result, "employee")
			result["receipt_replayed"] = false
		}
		out = append(out, result)
	}
	tx.store.persistLocked()
	return out, nil
}

func (tx *memoryERPTx) Update(_ context.Context, table string, values erpwire.Row, where []erpwire.Predicate, _ []string) ([]erpwire.Row, error) {
	tx.store.mu.Lock()
	defer tx.store.mu.Unlock()
	if err := tx.fixtureRowWritable(table); err != nil {
		return nil, err
	}
	if table == "it_governance_audit" {
		return nil, erpwire.ErrForbidden
	}
	if err := tx.fixtureBotTableWritable(table); err != nil {
		return nil, err
	}
	rows := tx.store.tables[table]
	var updated []erpwire.Row
	for i, row := range rows {
		if !matchesOrgScope(table, row, tx.actorOrgID) || !tx.fixtureRowVisible(table, row) || !tx.fixtureBotRowVisible(table, row) || !matchesWhere(row, where) {
			continue
		}
		if table == roleTable {
			if err := tx.checkFixtureRoleLocked(row); err != nil {
				return nil, err
			}
			next := cloneRow(row)
			for k, v := range values {
				next[k] = v
			}
			if err := tx.checkFixtureRoleLocked(next); err != nil {
				return nil, err
			}
			row["updated_at"] = fixtureNow()
			tx.store.auditRoleLocked(tx.actor, "update", stringValue(row["id"]), "")
		}
		if table == "kb_articles" && kbArticleChangeDropsChunks(values) {
			tx.dropFixtureChunksLocked(kbSourceKind, stringValue(row["id"]))
		}
		if next, ok := values["messages"]; ok && table == "agent_conversations" {
			tx.dropStaleFixtureSummariesLocked(row, next)
		}
		for k, v := range values {
			if k != "org_id" && k != "id" {
				rows[i][k] = v
			}
		}
		if table == "agent_conversations" || table == "ai_bots" || table == "ai_bot_memories" || table == "ai_bot_user_prefs" {
			rows[i]["updated_at"] = time.Now().UTC().Format(time.RFC3339)
		}
		if strings.HasPrefix(table, "kb_") {
			rows[i]["updated_at"] = fixtureNow()
		}
		updated = append(updated, cloneRow(rows[i]))
	}
	if len(updated) > 0 {
		tx.store.persistLocked()
	}
	return updated, nil
}

// dropStaleFixtureSummariesLocked mirrors the agent_summary_stale trigger: a conversation's summary goes once
// the messages it covers (indexes below through) are no longer stored unchanged.
func (tx *memoryERPTx) dropStaleFixtureSummariesLocked(conv erpwire.Row, next any) {
	before, after := conversationMessages(conv["messages"]), conversationMessages(next)
	stale := func(through int) bool {
		if through > len(after) {
			return true
		}
		for i := 0; i < through; i++ {
			var was []byte
			if i < len(before) {
				was, _ = json.Marshal(before[i])
			}
			now, _ := json.Marshal(after[i])
			if string(was) != string(now) {
				return true
			}
		}
		return false
	}
	all := tx.store.tables["agent_conversation_summaries"]
	kept := make([]erpwire.Row, 0, len(all))
	for _, s := range all {
		if stringValue(s["conversation_id"]) == stringValue(conv["id"]) && stale(int(int64Value(s["through"]))) {
			continue
		}
		kept = append(kept, s)
	}
	tx.store.tables["agent_conversation_summaries"] = kept
}

func (tx *memoryERPTx) Delete(_ context.Context, table string, where []erpwire.Predicate, _ []string) ([]erpwire.Row, error) {
	tx.store.mu.Lock()
	defer tx.store.mu.Unlock()
	if err := tx.fixtureRowWritable(table); err != nil {
		return nil, err
	}
	if table == "it_governance_audit" {
		return nil, erpwire.ErrForbidden
	}
	if err := tx.fixtureBotTableWritable(table); err != nil {
		return nil, err
	}
	rows := tx.store.tables[table]
	var kept, deleted []erpwire.Row
	for _, row := range rows {
		if matchesOrgScope(table, row, tx.actorOrgID) && tx.fixtureRowVisible(table, row) && tx.fixtureBotRowVisible(table, row) && matchesWhere(row, where) {
			if table == "agent_ocr_results" && tx.actor.AuthorizeScope("assistant", "delete", stringValue(row["site_code"]), "", time.Now()) != nil {
				kept = append(kept, row)
				continue
			}
			if table == roleTable {
				if err := tx.checkFixtureRoleLocked(row); err != nil {
					return nil, err
				}
				tx.store.auditRoleLocked(tx.actor, "delete", stringValue(row["id"]), "")
			}
			deleted = append(deleted, cloneRow(row))
			switch table {
			case "notes":
				tx.dropFixtureChunksLocked("note", stringValue(row["id"]))
				tx.dropFixtureACLLocked("note", stringValue(row["id"]))
			case "agent_memories":
				tx.dropFixtureChunksLocked("memory", stringValue(row["id"]))
			case "agent_ocr_results":
				tx.dropFixtureChunksLocked("ocr", stringValue(row["id"]))
			case "kb_articles":
				tx.dropFixtureChunksLocked(kbSourceKind, stringValue(row["id"]))
			}
			continue
		}
		kept = append(kept, row)
	}
	tx.store.tables[table] = kept
	if len(deleted) > 0 {
		if table == roleTable {
			for _, r := range tx.store.deleteChildrenLocked(assignmentTable, "custom_role_id", deleted) {
				tx.store.auditRoleLocked(tx.actor, "remove", stringValue(r["custom_role_id"]), stringValue(r["user_id"]))
			}
		}
		if table == "kb_conversations" {
			// Postgres cascades a thread to its messages and their feedback (20261231010000_kb_assistant.sql).
			tx.store.deleteChildrenLocked("kb_message_feedback", "message_id", tx.store.deleteChildrenLocked("kb_messages", "conversation_id", deleted))
		}
		if table == "ai_bots" {
			tx.store.deleteChildrenLocked("ai_bot_acl", "bot_id", deleted)
			tx.store.deleteChildrenLocked("ai_bot_memories", "bot_id", deleted)
			tx.store.deleteChildrenLocked("ai_bot_user_prefs", "bot_id", deleted)
			gone := make(map[string]bool, len(deleted))
			for _, d := range deleted {
				gone[stringValue(d["id"])] = true
			}
			for _, convTable := range []string{"agent_conversations", "kb_conversations", "stored_attachments"} {
				for _, cr := range tx.store.tables[convTable] {
					if gone[stringValue(cr["bot_id"])] {
						cr["bot_id"] = nil
						if convTable == "stored_attachments" {
							cr["bot_removed"] = true
						}
					}
				}
			}
		}
		tx.store.persistLocked()
	}
	return deleted, nil
}

// deleteChildrenLocked mirrors an "on delete cascade" foreign key: it drops and returns the rows of child
// whose column holds the id of a deleted parent row.
func (s *memoryERPStore) deleteChildrenLocked(child, column string, parents []erpwire.Row) []erpwire.Row {
	ids := make(map[string]bool, len(parents))
	for _, p := range parents {
		ids[stringValue(p["id"])] = true
	}
	var kept, gone []erpwire.Row
	for _, row := range s.tables[child] {
		if ids[stringValue(row[column])] {
			gone = append(gone, row)
			continue
		}
		kept = append(kept, row)
	}
	s.tables[child] = kept
	return gone
}

func matchesWhere(row erpwire.Row, preds []erpwire.Predicate) bool {
	for _, p := range preds {
		if !matchesPredicate(row, p) {
			return false
		}
	}
	return true
}

// matchesAny ANDs the OR groups of erpwire.Select.Any.
func matchesAny(row erpwire.Row, groups [][]erpwire.Predicate) bool {
	for _, group := range groups {
		if !slices.ContainsFunc(group, func(p erpwire.Predicate) bool { return matchesPredicate(row, p) }) {
			return false
		}
	}
	return true
}

func matchesPredicate(row erpwire.Row, p erpwire.Predicate) bool {
	raw, present := row[p.Column]
	if p.Op == erpwire.Is {
		if b, ok := p.Value.(bool); ok {
			// shortcut: missing/nil fixture bool matches true for unseeded active flags, upgrade to SQL-strict null handling if a nullable bool column uses Is
			if !present || raw == nil {
				return b
			}
			return raw == b
		}
	}
	if p.Op == erpwire.Is || p.Value == nil {
		isNull := !present || raw == nil || raw == ""
		return isNull == (p.Op != erpwire.NotEqual)
	}
	val := fmt.Sprint(raw)
	want := fmt.Sprint(p.Value)
	switch p.Op {
	case erpwire.Equal:
		return present && val == want
	case erpwire.NotEqual:
		return val != want
	case erpwire.Like:
		return likeMatch(val, want, false)
	case erpwire.ILike:
		return likeMatch(val, want, true)
	case erpwire.In:
		return present && inMatch(val, p.Value)
	// shortcut: fixture comparisons are lexical, right for RFC 3339 UTC times and equal-width codes only.
	case erpwire.Less:
		return present && raw != nil && val < want
	case erpwire.LessEqual:
		return present && raw != nil && val <= want
	case erpwire.Greater:
		return present && raw != nil && val > want
	case erpwire.GreaterEqual:
		return present && raw != nil && val >= want
	}
	return true
}

func likeMatch(val, pattern string, foldCase bool) bool {
	if foldCase {
		val = strings.ToLower(val)
		pattern = strings.ToLower(pattern)
	}
	if pattern == "" {
		return val == ""
	}
	if !strings.Contains(pattern, "%") {
		return val == pattern
	}
	parts := strings.Split(pattern, "%")
	if parts[0] != "" && !strings.HasPrefix(val, parts[0]) {
		return false
	}
	if last := parts[len(parts)-1]; last != "" && !strings.HasSuffix(val, last) {
		return false
	}
	pos := len(parts[0])
	endLimit := len(val) - len(parts[len(parts)-1])
	if pos > endLimit {
		return false
	}
	for _, seg := range parts[1 : len(parts)-1] {
		if seg == "" {
			continue
		}
		idx := strings.Index(val[pos:endLimit], seg)
		if idx < 0 {
			return false
		}
		pos += idx + len(seg)
	}
	return true
}

func inMatch(val string, raw any) bool {
	rv := reflect.ValueOf(raw)
	if !rv.IsValid() || (rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array) {
		return false
	}
	for i := range rv.Len() {
		if fmt.Sprint(rv.Index(i).Interface()) == val {
			return true
		}
	}
	return false
}

func cloneRow(row erpwire.Row) erpwire.Row {
	out := make(erpwire.Row, len(row))
	for k, v := range row {
		out[k] = v
	}
	return out
}

// fixtureFlowRows stand in for the memory workspace's audit trail: one recent record per hospital chain.
var fixtureFlowRows = []struct {
	module, kind, action string
	clinical             bool
	ago                  time.Duration
}{
	{"purchases", "purchase_order", "received", false, 4 * time.Minute},
	{"appointments", "clinic_appointment", "created", true, 9 * time.Minute},
	{"finance", "invoice", "invoice_issued", false, 14 * time.Minute},
	{"hr", "hr_leave_request", "submitted", false, 22 * time.Minute},
	{"expenses", "expense_claim", "ocr_confirmed", false, 31 * time.Minute},
	{"assistant", "agent_approval", "agent_ocr_draft_confirmed", false, 36 * time.Minute},
	{"purchases", "purchase_order", "bill_created", false, 48 * time.Minute},
	{"hr", "hr_leave_request", "approved", false, 55 * time.Minute},
	{"finance", "payment", "payment_verified", false, 70 * time.Minute},
	{"inventory", "stocktake", "stocktake_posted", false, 2 * time.Hour},
	{"inventory", "product", "stock_transferred", false, 150 * time.Minute},
	{"quotes", "quote", "quote_converted", false, 3 * time.Hour},
	{"payroll", "payroll_run", "posted", false, 26 * time.Hour},
}

// fixtureFlows mirrors public.recent_flows: audit rows carry no site, so a module's rows need an unbound grant that
// opens it (AuthorizeOrgWide), clinical kinds an unbound clinic grant, and HR desk kinds an HR role; hr_role says
// whether the caller holds one. The other kinds need a desk, manager or approver right: an unbound edit or approve
// grant from a role other than base staff ('member'), and on the assistant an owner or admin role. The fixture's rows
// have no actor, so a caller without that right, who would see only its own, gets none. The fixture owner is bound to
// its sites, so it gets no flows but holds an HR role.
func (tx *memoryERPTx) fixtureFlows() (json.RawMessage, error) {
	now := time.Now().UTC()
	roles := tx.actor.Access().Roles
	holds := func(keys ...string) bool {
		return slices.ContainsFunc(roles, func(r string) bool { return slices.Contains(keys, r) })
	}
	// shortcut: checks the HR role is held, not that its own grant is unbound; no fixture account mixes the two.
	hrRole := holds("owner", "admin", "hr_manager", "hr")
	// shortcut: checks an edit or approve grant and a role other than base staff, not that one grant holds both; no
	// fixture account mixes the two.
	desk := func(module string) bool {
		return (module != "assistant" || holds("owner", "admin")) && slices.ContainsFunc(roles, func(r string) bool { return r != "member" }) &&
			(tx.actor.AuthorizeOrgWide(module, "edit", "", now) == nil || tx.actor.AuthorizeOrgWide(module, "approve", "", now) == nil)
	}
	flows := []erpwire.Row{}
	for _, f := range fixtureFlowRows {
		if tx.store.blankMode || tx.actor.AuthorizeOrgWide(f.module, "access", "", now) != nil ||
			(f.clinical && tx.actor.AuthorizeOrgWide("clinic", "access", "", now) != nil) ||
			(f.module == "hr" && !hrRole) || (f.module != "hr" && !desk(f.module)) {
			continue
		}
		flows = append(flows, erpwire.Row{"module": f.module, "kind": f.kind, "action": f.action, "at": now.Add(-f.ago).Format(time.RFC3339)})
	}
	return json.Marshal(erpwire.Row{"window_days": 7, "cap": 24, "hr_role": hrRole, "flows": flows})
}

// fixtureSceneCounts mirrors public.scene_counts with fixed counts behind the same rights: organisation-wide counts
// need an unbound grant that opens the module (AuthorizeOrgWide), the caller's own counts the module grant, security
// events the workspace's owner or admin, and budget use a finance desk or an owner or admin. A count the caller may not
// see is absent, never zero. One of the six security events is a break-glass row, counted only with records access. The
// one live meeting's three people are seen only by its hosts, every owner or admin. Budget use counts the rows
// budget_read gives the caller: an owner or admin all three departments at head office, a desk the departments its
// binding lists there (AuthorizeScope, as private.erp_scope_allows), an unbound desk none.
func (tx *memoryERPTx) fixtureSceneCounts() (json.RawMessage, error) {
	now := time.Now().UTC()
	roles := tx.actor.Access().Roles
	orgWide := func(module string) bool { return tx.actor.AuthorizeOrgWide(module, "access", "", now) == nil }
	own := func(module string) bool { return tx.actor.AuthorizeModule(module, "access", now) == nil }
	admin := tx.actor.Role() == erpwire.Owner || tx.actor.Role() == erpwire.Admin
	// shortcut: checks an edit or approve finance grant and a role other than base staff, not that one grant holds both.
	finance := slices.ContainsFunc(roles, func(r string) bool { return r != "member" }) &&
		(tx.actor.AuthorizeModule("finance", "edit", now) == nil || tx.actor.AuthorizeModule("finance", "approve", now) == nil)
	n := func(v int) int {
		if tx.store.blankMode {
			return 0
		}
		return v
	}
	out := erpwire.Row{"holiday_today": false}
	if orgWide("meetings") {
		out["meetings_today"], out["meetings_live"] = n(2), n(1)
		// A blank workspace has no live meeting to be in.
		if admin && !tx.store.blankMode {
			out["meeting_people"] = 3
		}
	}
	if own("chat") {
		out["chat_unread"], out["reminders_today"] = n(4), n(1)
	}
	if admin {
		events := 5
		if own("records") {
			events++
		}
		out["security_events_24h"] = n(events)
	}
	if orgWide("clinic") {
		out["exam_rooms"], out["exam_rooms_booked"] = n(3), n(2)
	}
	if own("assistant") {
		out["ai_conversations_today"] = n(2)
	}
	if admin || finance {
		budget := []int{}
		for _, b := range []struct {
			department string
			used       int
		}{{"ER", 38}, {"LAB", 64}, {"OPD", 91}} {
			reads := func(module string) bool {
				return tx.actor.AuthorizeScope(module, "access", "00000", b.department, now) == nil
			}
			if !tx.store.blankMode && (admin || reads("finance") || reads("requisitions")) {
				budget = append(budget, b.used)
			}
		}
		out["budget_use"] = budget
	}
	return json.Marshal(out)
}

// readKBArticleNeighbours returns every published article the caller reads, so the fixture matches the full read;
// tag_df is left out and counted over those articles.
func (tx *memoryERPTx) readKBArticleNeighbours(args erpwire.Row) (json.RawMessage, error) {
	tx.store.mu.RLock()
	defer tx.store.mu.RUnlock()
	articles := []erpwire.Row{}
	corpus := []string{}
	for _, r := range tx.store.tables["kb_articles"] {
		if matchesOrgScope("kb_articles", r, tx.actorOrgID) && tx.fixtureRowVisible("kb_articles", r) && stringValue(r["status"]) == "published" {
			articles = append(articles, r)
			corpus = append(corpus, kbFold(stringValue(r["title"])+"\n"+stringValue(r["category"])+"\n"+stringValue(r["body"])))
		}
	}
	df := map[string]float64{}
	for _, t := range parseStringSlice(args["p_terms"]) {
		for _, a := range corpus {
			if strings.Contains(a, t) {
				df[t]++
			}
		}
	}
	return json.Marshal(map[string]any{"n": len(corpus), "df": df, "articles": articles})
}

func (tx *memoryERPTx) fixtureBotReadableLocked(bot erpwire.Row) bool {
	if stringValue(bot["org_id"]) != tx.actorOrgID {
		return false
	}
	if tx.actor.Role() == erpwire.Owner {
		return true
	}
	vis := stringValue(bot["visibility"])
	assigned, hasTabs, explicit := false, false, false
	for _, r := range tx.store.tables[roleTable] {
		if r["org_id"] == tx.actorOrgID && tx.hasCustomRoleLocked(r["id"]) {
			assigned = true
			hasTabs = hasTabs || len(parseJSONStringSlice(r["allowed_tabs"])) > 0
			explicit = explicit || slices.Contains(parseJSONStringSlice(r["assigned_bot_ids"]), stringValue(bot["id"]))
		}
	}
	only := assigned && !hasTabs && !hasRoleGovernance(tx.actor)
	if vis == "private" {
		return !only && bot["owner_user_id"] == tx.actorUserID
	}
	if explicit || !only && (bot["is_system_default"] == true || vis == "org") {
		return true
	}
	switch vis {
	case "roles", "branches", "org":
		if hasRoleGovernance(tx.actor) {
			return true
		}
		access := tx.actor.Access()
		roleSet := map[string]bool{string(tx.actor.Role()): true}
		for _, rKey := range access.Roles {
			if rKey != "" {
				roleSet[rKey] = true
			}
		}
		siteSet := map[string]bool{}
		for _, s := range access.AllowedSites {
			if s != "" {
				siteSet[s] = true
			}
		}
		for _, s := range tx.actor.SiteSelection().Eligible {
			if s != "" {
				siteSet[s] = true
			}
		}
		if s := tx.actor.SiteSelection().Site; s != "" {
			siteSet[s] = true
		}
		deptSet := map[string]bool{}
		for _, d := range access.AllowedDepartments {
			if d != "" {
				deptSet[d] = true
			}
		}
		for _, emp := range tx.store.tables["hr_ssf_employees"] {
			if stringValue(emp["org_id"]) == tx.actorOrgID && stringValue(emp["member_id"]) == tx.actorUserID {
				if hb := stringValue(emp["home_branch"]); hb != "" {
					siteSet[hb] = true
				}
			}
		}
		for _, pos := range tx.store.tables["org_positions"] {
			if stringValue(pos["org_id"]) == tx.actorOrgID && stringValue(pos["user_id"]) == tx.actorUserID {
				if did := stringValue(pos["department_id"]); did != "" {
					deptSet[did] = true
				}
			}
		}
		botID := stringValue(bot["id"])
		for _, a := range tx.store.tables["ai_bot_acl"] {
			if stringValue(a["org_id"]) != tx.actorOrgID || stringValue(a["bot_id"]) != botID {
				continue
			}
			st := stringValue(a["subject_type"])
			sid := stringValue(a["subject_id"])
			if (st == "user" && sid == tx.actorUserID) ||
				(st == "role" && roleSet[sid]) ||
				(st == "branch" && siteSet[sid]) ||
				(st == "department" && deptSet[sid]) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func (tx *memoryERPTx) fixtureBotByIDReadableLocked(botID string) bool {
	for _, b := range tx.store.tables["ai_bots"] {
		if stringValue(b["org_id"]) == tx.actorOrgID && stringValue(b["id"]) == botID {
			return tx.fixtureBotReadableLocked(b)
		}
	}
	return false
}

func (tx *memoryERPTx) fixtureFileBindingLocked(row erpwire.Row) bool {
	if row["bot_removed"] == true {
		return false
	}
	bot := stringValue(row["bot_id"])
	general := false
	if bot != "" {
		i := slices.IndexFunc(tx.store.tables["ai_bots"], func(b erpwire.Row) bool {
			return b["id"] == bot && stringValue(b["archived_at"]) == "" && tx.fixtureBotReadableLocked(b)
		})
		if i < 0 {
			return false
		}
		general = parseBotRow(tx.store.tables["ai_bots"][i]).generalDefault()
	}
	cid := stringValue(row["conversation_id"])
	if cid == "" {
		return true
	}
	for _, table := range []string{"agent_conversations", "kb_conversations"} {
		for _, c := range tx.store.tables[table] {
			if c["id"] == cid && tx.ownsPrivateRow(c) && c["user_id"] == row["user_id"] &&
				(stringValue(c["bot_id"]) == bot || general && stringValue(c["bot_id"]) == "") &&
				(table == "kb_conversations" || stringValue(c["site_code"]) == tx.actor.SiteSelection().Site) {
				return true
			}
		}
	}
	return false
}

// Private OCR fixtures support owner and site restrictions. Other ACL
// dimensions need a matching assignment in PostgreSQL and fail closed here.
func (tx *memoryERPTx) fixtureOCRReadableLocked(row erpwire.Row) bool {
	site := tx.actor.SiteSelection().Site
	if !tx.ownsPrivateRow(row) || row["site_code"] != nil && row["site_code"] != site ||
		tx.actor.AuthorizeScope("assistant", "access", stringValue(row["site_code"]), "", time.Now()) != nil {
		return false
	}
	for _, acl := range tx.store.tables["knowledge_document_acls"] {
		if acl["org_id"] != tx.actorOrgID || acl["source_kind"] != "ocr" || acl["source_id"] != row["id"] {
			continue
		}
		switch acl["visibility"] {
		case "owner_private":
			if acl["owner_user_id"] != tx.actorUserID {
				return false
			}
		case "org_public":
			if acl["owner_user_id"] != nil {
				return false
			}
		default:
			return false
		}
		for _, field := range []string{"site_codes", "department_codes", "allowed_modules"} {
			raw, exists := acl[field]
			if !exists {
				continue
			}
			codes := parseStringSlice(raw)
			if codes == nil || len(codes) != reflect.ValueOf(raw).Len() || slices.Contains(codes, "") ||
				len(codes) > 0 && (field != "site_codes" || !slices.Contains(codes, site)) {
				return false
			}
		}
	}
	return true
}

func (tx *memoryERPTx) fixtureBotRowVisible(table string, row erpwire.Row) bool {
	switch table {
	case "account_invites":
		return false
	case backlogTable:
		return tx.feedbackTrigger || !tx.actor.Auditor() && hasRoleGovernance(tx.actor)
	case baselineTable, surveyTable:
		return !tx.actor.Auditor() && (hasRoleGovernance(tx.actor) || execReader(tx.actor))
	case feedbackTable:
		return row["user_id"] == tx.actorUserID || !tx.actor.Auditor() && (hasRoleGovernance(tx.actor) || execReader(tx.actor))
	case versionTable, evalTable, runTable:
		return !tx.actor.Auditor() && hasRoleGovernance(tx.actor) && tx.fixtureBotByIDReadableLocked(stringValue(row["bot_id"]))
	case resultTable:
		for _, run := range tx.store.tables[runTable] {
			if run["org_id"] == tx.actorOrgID && run["id"] == row["run_id"] {
				return tx.fixtureBotRowVisible(runTable, run)
			}
		}
		return false
	case "data_factory_ingest_queue":
		if tx.actor.Role() == erpwire.Owner {
			return true
		}
		if !hasRoleGovernance(tx.actor) || tx.actor.Auditor() || row["is_owner_private"] == true {
			return false
		}
		if id := stringValue(row["bot_id"]); id != "" && !tx.fixtureBotByIDReadableLocked(id) {
			return false
		}
		if row["source_kind"] == "chat" || row["source_kind"] == "correction" {
			for _, p := range tx.store.tables["workspace_it_policies"] {
				if p["org_id"] == tx.actorOrgID {
					return p["it_can_train_bots"] == true && p["it_can_view_staff_chats_redacted"] == true
				}
			}
			return false
		}
		return true
	case "data_factory_connectors":
		return tx.actor.Role() == erpwire.Owner || tx.actor.Role() == erpwire.Admin || governanceRole(tx.actor) == "technology_ops" && stringValue(row["allowed_cidr_override"]) == ""
	case roleTable:
		return hasRoleGovernance(tx.actor) || tx.hasCustomRoleLocked(row["id"])
	case assignmentTable:
		return hasRoleGovernance(tx.actor) || row["user_id"] == tx.actorUserID
	case "it_governance_audit":
		return tx.actor.Role() == erpwire.Owner
	case "workspace_it_policies":
		return tx.actor.Role() == erpwire.Owner || tx.actor.Role() == erpwire.Admin || governanceRole(tx.actor) == "technology_ops"
	case "stored_attachments":
		return (tx.ownsPrivateRow(row) || tx.actor.Role() == erpwire.Owner || tx.actor.Role() == erpwire.Admin) &&
			(row["site_code"] == nil || row["site_code"] == tx.actor.SiteSelection().Site) &&
			tx.actor.AuthorizeScope("assistant", "access", stringValue(row["site_code"]), "", time.Now()) == nil &&
			tx.fixtureFileBindingLocked(row)
	case "ocr_templates":
		return stringValue(row["user_id"]) == tx.actorUserID || row["is_shared"] == true
	case "agent_ocr_results":
		return tx.fixtureOCRReadableLocked(row)
	case "knowledge_chunks":
		// Earlier fixtures indexed private scans as shared OCR chunks.
		return row["source_kind"] != "ocr"
	case "ai_bots":
		return tx.fixtureBotReadableLocked(row)
	case "ai_bot_acl":
		return tx.fixtureBotByIDReadableLocked(stringValue(row["bot_id"]))
	case "agent_memories":
		return memoryAtSite(row, tx.actor.SiteSelection().Site)
	case "ai_bot_memories":
		if !memoryAtSite(row, tx.actor.SiteSelection().Site) || !tx.fixtureBotByIDReadableLocked(stringValue(row["bot_id"])) {
			return false
		}
		if stringValue(row["scope"]) == "user_private" {
			return stringValue(row["user_id"]) == tx.actorUserID
		}
		return stringValue(row["scope"]) == "bot_shared"
	case "ai_bot_user_prefs":
		return stringValue(row["user_id"]) == tx.actorUserID
	default:
		return true
	}
}

func (tx *memoryERPTx) fixtureBotTableWritable(table string) error {
	switch table {
	case backlogTable:
		if !tx.feedbackTrigger && (tx.actor.Auditor() || !hasRoleGovernance(tx.actor)) {
			return erpwire.ErrForbidden
		}
	case baselineTable, versionTable, evalTable, runTable, resultTable, connectorTable:
		if tx.actor.Auditor() || !hasRoleGovernance(tx.actor) {
			return erpwire.ErrForbidden
		}
	case "account_invites", assignmentTable:
		return erpwire.ErrForbidden
	case "workspace_it_policies":
		if tx.actor.Role() != erpwire.Owner {
			return erpwire.ErrForbidden
		}
	case "ai_bots", "ai_bot_acl":
		switch governanceRole(tx.actor) {
		case "owner", "admin":
		case "technology_ops":
			for _, policy := range tx.store.tables["workspace_it_policies"] {
				if policy["org_id"] == tx.actorOrgID && policy["it_can_create_bots"] != true {
					return erpwire.ErrForbidden
				}
			}
		default:
			return erpwire.ErrForbidden
		}
		fallthrough
	case "ai_bot_memories", "ai_bot_user_prefs", "ocr_templates", "stored_attachments":
		if tx.actor.Auditor() {
			return erpwire.ErrForbidden
		}
	}
	return nil
}

func (tx *memoryERPTx) seedDefaultAIBotsLocked(args erpwire.Row, nowStr string) (json.RawMessage, error) {
	if tx.actor.Auditor() {
		return nil, erpwire.ErrForbidden
	}
	orgID := stringValue(args["p_org_id"])
	if orgID == "" {
		orgID = tx.actorOrgID
	}
	if orgID != tx.actorOrgID {
		return nil, erpwire.ErrForbidden
	}
	have := map[string]bool{}
	for _, b := range tx.store.tables["ai_bots"] {
		if stringValue(b["org_id"]) == orgID {
			if sl := stringValue(b["slug"]); sl != "" {
				have[sl] = true
			}
		}
	}
	defaults := []erpwire.Row{
		{
			"id":                uuid.NewString(),
			"org_id":            orgID,
			"slug":              "obserp-general",
			"avatar_key":        "orbi-eye",
			"name":              "ผู้ช่วยกลาง obserp",
			"description":       "ผู้ช่วย AI ประจำองค์กรสำหรับคำถามทั่วไป สรุปเอกสาร และค้นหาข้อมูลตามสิทธิ์ผู้ใช้",
			"icon_key":          "sparkles",
			"color_hex":         "#2563EB",
			"soul_md":           "ช่วยตอบคำถามทั่วไปขององค์กร สรุปเอกสาร และช่วยงานประจำวันอย่างกระชับ ชัดเจน และอ้างอิงเฉพาะข้อมูลที่ผู้ใช้มีสิทธิ์เข้าถึง",
			"visibility":        "org",
			"owner_user_id":     nil,
			"is_system_default": true,
			"tools_json":        json.RawMessage(`["search_knowledge_rag","recall_memory","save_memory","forget_memory","think","propose_reminder"]`),
			"rag_scope_json":    json.RawMessage(`{"include_kb":true,"include_erp":true,"include_graph_hops":1}`),
			"memory_enabled":    true,
			"revision":          int64(0),
			"created_at":        nowStr,
			"updated_at":        nowStr,
		},
		{
			"id":                uuid.NewString(),
			"org_id":            orgID,
			"slug":              "knowledge-sop",
			"avatar_key":        "luma-owl",
			"name":              "คลังความรู้ & SOP",
			"description":       "ผู้ช่วยค้นหาคู่มือ นโยบาย และ SOP ที่เผยแพร่ในองค์กรพร้อมอ้างอิงแหล่งที่มา",
			"icon_key":          "book-open",
			"color_hex":         "#0D9488",
			"soul_md":           "เน้นค้นหาและตอบคำถามจากคู่มือ นโยบาย และ SOP ที่เผยแพร่ในองค์กรเท่านั้น หากไม่พบข้อมูลในคลังความรู้ให้แจ้งอย่างตรงไปตรงมา",
			"visibility":        "org",
			"owner_user_id":     nil,
			"is_system_default": true,
			"tools_json":        json.RawMessage(`["search_knowledge_rag","search_hospital_sop","recall_memory","save_memory","forget_memory","think"]`),
			"rag_scope_json":    json.RawMessage(`{"include_kb":true,"include_erp":false,"p_source_kinds":["kb_article","note"],"include_graph_hops":0}`),
			"memory_enabled":    true,
			"revision":          int64(0),
			"created_at":        nowStr,
			"updated_at":        nowStr,
		},
		{
			"id":                uuid.NewString(),
			"org_id":            orgID,
			"slug":              "erp-assistant",
			"avatar_key":        "kora-fox",
			"name":              "ผู้ช่วยงาน ERP",
			"description":       "ผู้ช่วยตรวจสอบตัวเลขการเงิน คลังสินค้า การจัดซื้อ และงานประจำวันตามสิทธิ์ที่ได้รับ",
			"icon_key":          "briefcase",
			"color_hex":         "#4F46E5",
			"soul_md":           "ช่วยตรวจสอบตัวเลขและสถานะงาน ERP เช่น การเงิน ใบแจ้งหนี้ สต็อกสินค้า การจัดซื้อ และช่วยร่างรายการเพื่อรอผู้มีอำนาจยืนยันตามสิทธิ์ของผู้ใช้เท่านั้น",
			"visibility":        "org",
			"owner_user_id":     nil,
			"is_system_default": true,
			"tools_json":        json.RawMessage(`["get_finance_overview","list_invoices","list_expenses","list_purchase_orders","list_purchase_requisitions","list_vendors","list_leave_requests","observe_sales_team","observe_crm_inbox","list_team_activity","list_inventory_products","search_knowledge_rag","get_erp_suite_overview","get_dynamic_orm_overview","propose_erp_action","propose_reminder","recall_memory","save_memory","forget_memory","think"]`),
			"rag_scope_json":    json.RawMessage(`{"include_kb":true,"include_erp":true,"include_graph_hops":1}`),
			"memory_enabled":    true,
			"revision":          int64(0),
			"created_at":        nowStr,
			"updated_at":        nowStr,
		},
	}
	inserted := 0
	for _, d := range defaults {
		if have[stringValue(d["slug"])] {
			continue
		}
		tx.store.tables["ai_bots"] = append(tx.store.tables["ai_bots"], d)
		inserted++
	}
	if inserted > 0 {
		tx.store.persistLocked()
	}
	return json.Marshal(inserted)
}

type fixtureInvite struct {
	UserID  string
	Expires time.Time
}

func (m *memoryAuthStore) effectiveMFALocked(u nativeauth.UserRecord) nativeauth.UserRecord {
	u.MFAMode = "enroll_first_login"
	return u
}

func (m *memoryAuthStore) UpdateUserPasswordAndClearMustChange(_ context.Context, id, expected, hash, keepSessionID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[id]
	if !ok || u.EncryptedPass != expected || u.BannedUntil != nil {
		return nativeauth.ErrInvalidCredentials
	}
	now := time.Now()
	session, ok := m.sessions[keepSessionID]
	if !ok || session.UserID != id || session.RevokedAt != nil || session.NotAfter != nil && !now.Before(*session.NotAfter) {
		return nativeauth.ErrSessionRevoked
	}
	u.EncryptedPass, u.MustChangePassword = hash, false
	m.users[id] = u
	m.revokeUserSessionsLocked(id, keepSessionID, now)
	return nil
}

func (m *memoryAuthStore) revokeUserSessionsLocked(userID, keepSessionID string, now time.Time) int {
	count := 0
	for id, sess := range m.sessions {
		if sess.UserID == userID && id != keepSessionID && sess.RevokedAt == nil {
			sess.RevokedAt, sess.NotAfter = &now, &now
			m.sessions[id] = sess
			count++
		}
	}
	for key, token := range m.refresh {
		if token.sessionID != keepSessionID && m.sessions[token.sessionID].UserID == userID {
			delete(m.refresh, key)
		}
	}
	return count
}

func (m *memoryAuthStore) RedeemInvite(_ context.Context, digest, hash string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	inv, ok := m.invites[digest]
	u := m.users[inv.UserID]
	if !ok || !time.Now().Before(inv.Expires) || u.ID == "" || u.BannedUntil != nil {
		return "", nativeauth.ErrInvalidCredentials
	}
	delete(m.invites, digest)
	u.EncryptedPass, u.MustChangePassword = hash, false
	m.users[u.ID] = u
	return u.Email, nil
}

func (s *memoryERPStore) accountDirectory(a erpwire.Actor) accountDirectory {
	s.mu.RLock()
	defer s.mu.RUnlock()
	s.auth.mu.RLock()
	defer s.auth.mu.RUnlock()
	return s.directoryLocked(a)
}

func (s *memoryERPStore) directoryLocked(a erpwire.Actor) accountDirectory {
	d := accountDirectory{Members: []accountMember{}, Branches: []erpwire.Row{}, Bots: []erpwire.Row{}}
	for _, key := range strings.Fields("owner admin technology_ops member sales warehouse hr accountant telesale clinic_staff practitioner internal_audit") {
		base, en, th := "member", key, key
		if erpwire.Role(key).Valid() {
			base = key
		}
		if key == "technology_ops" {
			en, th = "IT Operations", "ฝ่ายปฏิบัติการ IT"
		}
		d.Roles = append(d.Roles, erpwire.Row{"key": key, "base_role": base, "en": en, "th": th})
	}
	for _, b := range s.tables["org_branches"] {
		if b["org_id"] == a.OrgID() && b["active"] != false {
			d.Branches = append(d.Branches, erpwire.Row{"code": b["branch_code"], "name": b["name"]})
		}
	}
	ids := map[string][]string{}
	for _, b := range s.tables["ai_bots"] {
		if b["org_id"] != a.OrgID() || b["visibility"] == "private" && a.Role() != erpwire.Owner && b["owner_user_id"] != a.UserID() {
			continue
		}
		count := 0
		for _, grant := range s.tables["ai_bot_acl"] {
			if grant["org_id"] == a.OrgID() && grant["bot_id"] == b["id"] {
				count++
				if grant["subject_type"] == "user" {
					uid := stringValue(grant["subject_id"])
					ids[uid] = append(ids[uid], stringValue(b["id"]))
				}
			}
		}
		if b["visibility"] == "org" {
			count = 0
			for uid, m := range s.auth.memberships {
				if m.OrgID == a.OrgID() {
					count++
					if !slices.Contains(ids[uid], stringValue(b["id"])) {
						ids[uid] = append(ids[uid], stringValue(b["id"]))
					}
				}
			}
		}
		d.Bots = append(d.Bots, erpwire.Row{"id": b["id"], "name": b["name"], "visibility": b["visibility"], "access_count": count})
	}
	for id, mem := range s.auth.memberships {
		if mem.OrgID != a.OrgID() {
			continue
		}
		u := s.auth.effectiveMFALocked(s.auth.users[id])
		member := accountMember{ID: id, Name: s.auth.accountNames[id], Email: u.Email, Base: string(mem.Role), Roles: []string{}, Branches: []string{}, Bots: append([]string{}, ids[id]...), Active: u.BannedUntil == nil && u.EncryptedPass != "", MustChange: u.MustChangePassword, MFA: u.MFAMode}
		member.CustomRoleIDs = s.fixtureRoleIDsLocked(a.OrgID(), id)
		if member.Name == "" {
			member.Name = u.Email
		}
		for _, g := range mem.RoleGrants {
			member.Roles = append(member.Roles, g.RoleKey)
			if g.Inactive {
				continue
			}
			for _, code := range g.SiteCodes {
				if !slices.Contains(member.Branches, code) {
					member.Branches = append(member.Branches, code)
				}
			}
		}
		member.SiteCodes = append([]string{}, member.Branches...)
		for _, sb := range s.tables["staff_role_bindings"] {
			if sb["org_id"] == a.OrgID() && sb["user_id"] == id && sb["active"] == true {
				for _, code := range parseJSONStringSlice(sb["site_codes"]) {
					if !slices.Contains(member.SiteCodes, code) {
						member.SiteCodes = append(member.SiteCodes, code)
					}
				}
			}
		}
		d.Members = append(d.Members, member)
	}
	return d
}

func (s *memoryERPStore) changeAccount(a erpwire.Actor, c accountChange) (accountMember, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.auth
	m.mu.Lock()
	defer m.mu.Unlock()
	var empty accountMember
	if err := c.validate(s.directoryLocked(a), governanceRole(a)); err != nil {
		return empty, 0, err
	}
	u := m.users[c.ID]
	mem := m.memberships[c.ID]
	if c.Action == "create" {
		for _, v := range m.users {
			if strings.EqualFold(v.Email, c.Email) {
				return empty, 0, ErrEmailExists
			}
		}
		if len(c.CustomRoleIDs) > 0 {
			if err := s.setFixtureRolesLocked(a, c.ID, c.CustomRoleIDs); err != nil {
				return empty, 0, err
			}
		}
		u = nativeauth.UserRecord{ID: c.ID, Email: c.Email, MFAMode: c.MFA}
		mem = fixtureMembership{UserID: c.ID, OrgID: a.OrgID(), OrgName: a.OrgName()}
		m.accountNames[c.ID] = c.Name
		for _, id := range c.Bots {
			s.tables["ai_bot_acl"] = append(s.tables["ai_bot_acl"], erpwire.Row{"id": uuid.NewString(), "org_id": a.OrgID(), "bot_id": id, "subject_type": "user", "subject_id": c.ID, "access_level": "use", "created_by": a.UserID()})
		}
	}
	if c.Action == "create" || c.Action == "roles" {
		if c.Branches == nil && len(mem.RoleGrants) > 0 {
			c.Branches = mem.RoleGrants[0].SiteCodes
		}
		mem.Role = erpwire.Role(c.Base)
		mem.Permissions = []string{"assistant:access", "assistant:create", "assistant:edit"}
		if c.Base == "owner" || c.Base == "admin" {
			mem.Permissions = newWorkspaceOwnerPermissions()
		}
		mem.RoleGrants = nil
		for _, k := range c.Roles {
			mem.RoleGrants = append(mem.RoleGrants, erpwire.RoleGrant{RoleKey: k, Permissions: mem.Permissions, SiteCodes: c.Branches})
		}
		if privileged(c.Base, c.Roles) || c.Base != "member" {
			u.MFAMode = "enroll_first_login"
		}
	}
	if c.Action == "status" {
		if *c.Active && u.EncryptedPass == "" {
			return empty, 0, errAccountInput
		}
		u.BannedUntil = nil
		if !*c.Active {
			until := time.Now().AddDate(100, 0, 0)
			u.BannedUntil = &until
		}
	}
	revoked := 0
	if c.Action == "reset-password" || c.Action == "status" && !*c.Active {
		revoked = m.revokeUserSessionsLocked(c.ID, "", time.Now())
		for key, inv := range m.invites {
			if inv.UserID == c.ID {
				delete(m.invites, key)
			}
		}
	}
	if c.Action == "create" || c.Action == "reset-password" {
		u.EncryptedPass, u.MustChangePassword = c.PasswordHash, true
		if c.InviteHash != "" {
			m.invites[c.InviteHash] = fixtureInvite{c.ID, c.Expires}
		}
	}
	m.users[c.ID], m.memberships[c.ID] = u, mem
	s.tables["it_governance_audit"] = append(s.tables["it_governance_audit"], auditRow(a, "account."+c.Action, "account", c.ID))
	for _, member := range s.directoryLocked(a).Members {
		if member.ID == c.ID {
			return member, revoked, nil
		}
	}
	return empty, 0, erpwire.ErrNotFound
}

func (s *memoryERPStore) factoryWebhook(id string, items []erpwire.Row) (erpwire.Row, error) {
	if s == nil {
		return nil, erpwire.ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.tables[connectorTable] {
		if c["id"] != id || c["enabled"] != true || c["kind"] != "webhook_push" {
			continue
		}
		if items != nil {
			for _, row := range items {
				row["org_id"] = c["org_id"]
				row["created_by"] = c["created_by"]
				row["bot_id"] = c["target_bot_id"]
				s.tables[queueTable] = append(s.tables[queueTable], row)
			}
			c["last_status"] = "ok"
			c["last_imported_count"] = len(items)
			c["last_sync_at"] = factoryTime()
			s.persistLocked()
		}
		return cloneRow(c), nil
	}
	return nil, erpwire.ErrNotFound
}

func fixtureFeedbackVote(ctx context.Context, tx erpwire.WriteTx, a erpwire.Actor, v erpwire.Row, delta int) error {
	if mem, ok := tx.(*memoryERPTx); ok {
		tally := *mem
		tally.feedbackTrigger = true
		tx = &tally
	}
	where := append(orgWhere(a), factoryEq("category", v["reason_tag"]), factoryEq("route", v["route"]), factoryEq("device", v["device"]))
	rows, err := factoryRows(ctx, tx, backlogTable, where)
	if err != nil {
		return err
	}
	if len(rows) > 0 {
		changes := erpwire.Row{"votes": max(0, intValue(rows[0]["votes"])+delta), "updated_at": factoryTime()}
		if delta > 0 && rows[0]["status"] == "resolved" {
			changes["status"] = "open"
		}
		_, err = factoryUpdate(ctx, tx, backlogTable, where, changes)
		return err
	}
	if delta < 0 {
		return nil
	}
	item := factoryNew(a)
	item["category"] = v["reason_tag"]
	item["route"] = v["route"]
	item["device"] = v["device"]
	item["summary"] = v["reason_tag"]
	item["votes"] = 1
	item["status"] = "open"
	item["linked_bot_version"] = v["bot_version"]
	item["updated_at"] = factoryTime()
	return factoryInsert(ctx, tx, backlogTable, item)
}

func (tx *memoryERPTx) hasCustomRoleLocked(id any) bool {
	return slices.ContainsFunc(tx.store.tables[assignmentTable], func(r erpwire.Row) bool {
		return r["org_id"] == tx.actorOrgID && r["user_id"] == tx.actorUserID && r["custom_role_id"] == id
	})
}

func (s *memoryERPStore) fixtureRoleIDsLocked(org, user string) []string {
	ids := []string{}
	for _, r := range s.tables[assignmentTable] {
		if r["org_id"] == org && r["user_id"] == user {
			ids = append(ids, stringValue(r["custom_role_id"]))
		}
	}
	return ids
}

func (s *memoryERPStore) auditRoleLocked(a erpwire.Actor, action, id, user string) {
	row := auditRow(a, "custom_role."+action, "custom_role", id)
	if user != "" {
		row["summary"] = "custom_role." + action + " " + user
	}
	s.tables["it_governance_audit"] = append(s.tables["it_governance_audit"], row)
}

func (tx *memoryERPTx) checkFixtureRoleLocked(row erpwire.Row) error {
	s := tx.store
	if tx.actor.Role() != erpwire.Owner {
		return erpwire.ErrForbidden
	}
	for _, r := range s.tables[roleTable] {
		if r["org_id"] == tx.actorOrgID && r["id"] != row["id"] && r["slug"] == row["slug"] {
			return erpwire.ErrBadArguments
		}
	}
	return nil
}

func (s *memoryERPStore) replaceCustomRoles(a erpwire.Actor, user string, ids []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.auth.mu.RLock()
	defer s.auth.mu.RUnlock()
	for _, m := range s.directoryLocked(a).Members {
		if m.ID != user {
			continue
		}
		if a.Role() != erpwire.Owner && (m.Base != "member" || privileged(m.Base, m.Roles)) {
			return erpwire.ErrForbidden
		}
		return s.setFixtureRolesLocked(a, user, ids)
	}
	return erpwire.ErrNotFound
}

func (s *memoryERPStore) setFixtureRolesLocked(a erpwire.Actor, user string, ids []string) error {
	if a.Role() != erpwire.Owner {
		return erpwire.ErrForbidden
	}
	old := s.fixtureRoleIDsLocked(a.OrgID(), user)
	for _, id := range append(slices.Clone(old), ids...) {
		if !slices.ContainsFunc(s.tables[roleTable], func(r erpwire.Row) bool {
			return r["org_id"] == a.OrgID() && r["id"] == id
		}) {
			return erpwire.ErrForbidden
		}
	}
	s.tables[assignmentTable] = slices.DeleteFunc(s.tables[assignmentTable], func(r erpwire.Row) bool {
		id := stringValue(r["custom_role_id"])
		if r["org_id"] != a.OrgID() || r["user_id"] != user || slices.Contains(ids, id) {
			return false
		}
		s.auditRoleLocked(a, "remove", id, user)
		return true
	})
	for _, id := range ids {
		if slices.Contains(old, id) {
			continue
		}
		s.tables[assignmentTable] = append(s.tables[assignmentTable], assignmentRow(a, user, id))
		s.auditRoleLocked(a, "assign", id, user)
	}
	s.persistLocked()
	return nil
}
