package bundle

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestApplyMigrationsOnPortablePostgres(t *testing.T) {
	testPortableMigrations(t, false)
}

func TestPendingMigrationsOnPortablePostgres(t *testing.T) {
	testPortableMigrations(t, true)
}

const agentMigration = "20261111100300_assistant_agent.sql"

func testPortableMigrations(t *testing.T, upgrade bool) {
	t.Helper()
	bundle := os.Getenv("OBSERP_NATIVE_TEST_BUNDLE")
	if bundle == "" {
		t.Skip("set OBSERP_NATIVE_TEST_BUNDLE to a portable PostgreSQL/Auth/PostgREST bundle")
	}
	tree := filepath.Join(bundle, "postgres")
	root := t.TempDir()
	if _, _, err := copyTree(tree, root); err != nil {
		t.Fatal(err)
	}
	// A test bundle may link to a checkout's db/migrations, and the copy keeps links: removing files below would delete the source.
	if info, err := os.Lstat(filepath.Join(root, "migrations")); err != nil || !info.IsDir() {
		t.Fatalf("the test bundle needs a real postgres/migrations folder, not a link (%v)", err)
	}
	expected := sourceMigrations(t)
	if upgrade {
		for _, name := range expected {
			if name >= agentMigration {
				if err := os.Remove(filepath.Join(root, "migrations", name)); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	data, err := os.MkdirTemp("", "bbnpg spaced-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(data); _ = os.RemoveAll(secretsDir(data)) })
	if err := hardenCreated(data); err != nil {
		t.Fatal(err)
	}
	nativeTestPorts(t)
	t.Setenv("OBSERP_PUBLIC_ORIGIN", "")
	t.Setenv("OBSERP_ALLOW_SIGNUP", "1")
	obserpdPath := filepath.Join(bundle, exeName("obserpd"))
	authPath := filepath.Join(bundle, "auth", exeName("auth"))
	_, obserpdErr := os.Stat(obserpdPath)
	_, authErr := os.Stat(authPath)
	slim := authErr != nil && obserpdErr == nil
	layout := Layout{
		Postgres:  filepath.Join(root, "bin", exeName("postgres")),
		Auth:      authPath,
		PostgREST: filepath.Join(bundle, "postgrest", exeName("postgrest")),
	}
	if slim {
		layout.Obserpd = obserpdPath
		layout.Auth = ""
		layout.PostgREST = ""
	}
	t.Cleanup(func() { stopLocalAPI(); stopExtraPIDs(data); _ = StopPostgres(layout, data) })
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	ensureDB := func() error {
		if slim {
			return ensureSlimDatabase(ctx, layout, data)
		}
		return EnsureAuth(ctx, layout, data)
	}
	if err := EnsurePostgres(ctx, layout, data); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(data, "PG_VERSION")); err != nil {
		t.Fatal(err)
	}
	if _, err := queryAuthenticated(ctx, pgAddr(), "boombignose", "postgres", "", "select 1"); err == nil {
		t.Fatal("unauthenticated loopback user reached the private database")
	}
	if _, err := queryAuthenticated(ctx, pgAddr(), "boombignose", "postgres", "incorrect-private-password", "select 1"); err == nil {
		t.Fatal("incorrect password was accepted")
	}
	passwordRows, err := queryPostgres(ctx, pgAddr(), "boombignose", "postgres", "select rolpassword like 'SCRAM-SHA-256$%' from pg_authid where rolname = 'boombignose'")
	if err != nil || len(passwordRows) != 1 || passwordRows[0][0] != "t" {
		t.Fatal("native admin credential was not stored using PostgreSQL SCRAM")
	}
	var sessionsBefore int
	if slim && !upgrade {
		sessionsBefore = migrationSessions(t, ctx)
	}
	if err := ensureDB(); err != nil {
		t.Fatal(err)
	}
	if slim && !upgrade {
		delta := migrationSessions(t, ctx) - sessionsBefore
		t.Logf("ERP bootstrap opened %d database sessions", delta)
		if delta > 64 {
			t.Fatalf("ERP bootstrap opened %d database sessions, want at most 64 for %d migrations", delta, len(expected))
		}
	}
	if upgrade {
		pending := slices.Index(expected, agentMigration)
		assertMigrationJournal(t, ctx, expected[:pending])
		if _, err := queryPostgres(ctx, pgAddr(), "boombignose", "boombignose", "create table public.upgrade_fixture(value text); insert into public.upgrade_fixture values ('synthetic legacy row')"); err != nil {
			t.Fatal(err)
		}
		stopLocalAPI()
		stopExtraPIDs(data)
		if err := StopPostgres(layout, data); err != nil {
			t.Fatal(err)
		}
		for _, name := range expected[pending:] {
			if err := copyFile(filepath.Join(tree, "migrations", name), filepath.Join(root, "migrations", name)); err != nil {
				t.Fatal(err)
			}
		}
		if err := EnsurePostgres(ctx, layout, data); err != nil {
			t.Fatal(err)
		}
		if err := ensureDB(); err != nil {
			t.Fatal(err)
		}
		rows, err := queryPostgres(ctx, pgAddr(), "boombignose", "boombignose", "select value from public.upgrade_fixture")
		if err != nil || len(rows) != 1 || len(rows[0]) != 1 || rows[0][0] != "synthetic legacy row" {
			t.Fatal("upgrade did not preserve the synthetic legacy row")
		}
	}
	assertMigrationJournal(t, ctx, expected)
	assertAgentSchema(t, ctx)
	stopLocalAPI()
	stopExtraPIDs(data)
	if err := ensureDB(); err != nil {
		t.Fatal(err)
	}
	assertMigrationJournal(t, ctx, expected)
	rows, err := queryPostgres(ctx, pgAddr(), "boombignose", "boombignose", "select to_regclass('auth.mfa_factors')")
	if err != nil || len(rows) != 1 || len(rows[0]) != 1 || rows[0][0] == "" {
		t.Fatal("real Auth MFA schema was not initialized")
	}
	for _, user := range []string{"boombignose_auth", "boombignose_rest"} {
		rows, err := queryPostgres(ctx, pgAddr(), user, "boombignose", "select rolsuper, rolcreaterole from pg_roles where rolname = current_user")
		if err != nil || len(rows) != 1 || len(rows[0]) != 2 || rows[0][0] != "f" || rows[0][1] != "f" {
			t.Fatal("native service did not authenticate as a restricted database role")
		}
	}
	if slim {
		if !upgrade {
			t.Run("sessions reset between migrations", func(t *testing.T) {
				dir := filepath.Join(root, "migrations")
				first := "20990101000000_session_probe.sql"
				second := "20990101000001_session_probe.sql"
				if err := os.WriteFile(filepath.Join(dir, first), []byte(`
					create temp table migration_session_probe (id int);
					set search_path = pg_catalog;
				`), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, second), []byte(`
					do $$ begin
						if to_regclass('pg_temp.migration_session_probe') is not null
						   or current_setting('search_path') = 'pg_catalog' then
							raise exception 'migration session leaked';
						end if;
					end $$;
				`), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := applyMigrations(ctx, layout, pgAddr(), nil); err != nil {
					t.Fatal(err)
				}
			})
		}
		return
	}
	t.Run("consumer authorization through native gateway", func(t *testing.T) {
		testNativeConsumerAuthorization(t, ctx, data)
	})
	t.Run("offline localhost and private HTTPS passkey relying parties", func(t *testing.T) {
		stopLocalAPI()
		stopExtraPIDs(data)
		t.Setenv("OBSERP_ERP_URL", "http://localhost:55400")
		t.Setenv("OBSERP_PUBLIC_ORIGIN", "https://erp.example.test")
		if err := EnsureAuth(ctx, layout, data); err != nil {
			t.Fatal(err)
		}
		testNativePasskeyRelyingParties(t, ctx, data)
	})
}

func migrationSessions(t *testing.T, ctx context.Context) int {
	t.Helper()
	rows, err := queryPostgres(ctx, pgAddr(), "boombignose", "postgres", "select sessions from pg_stat_database where datname = 'boombignose'")
	if err != nil || len(rows) != 1 || len(rows[0]) != 1 {
		t.Fatalf("read native database session count: %v", err)
	}
	n, err := strconv.Atoi(rows[0][0])
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func nativeTestPorts(t *testing.T) {
	t.Helper()
	for _, key := range []string{"OBSERP_PG_PORT", "OBSERP_AUTH_PORT", "OBSERP_LOCAL_AUTH_PORT", "OBSERP_REST_PORT", "OBSERP_API_PORT"} {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		_, port, err := net.SplitHostPort(listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv(key, port)
	}
}

func sourceMigrations(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join("..", "..", "..", "db", "migrations"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() && stringsHasSQL(entry.Name()) {
			names = append(names, entry.Name())
		}
	}
	if !slices.Contains(names, agentMigration) {
		t.Fatal("assistant_agent migration is missing from the source tree")
	}
	return names
}

func assertMigrationJournal(t *testing.T, ctx context.Context, expected []string) {
	t.Helper()
	rows, err := queryPostgres(ctx, pgAddr(), "boombignose", "boombignose", "select filename from public.erp_schema_migrations order by filename")
	if err != nil {
		t.Fatal(err)
	}
	var applied []string
	for _, row := range rows {
		if len(row) != 1 {
			t.Fatal("invalid ERP migration journal row")
		}
		applied = append(applied, row[0])
	}
	if !slices.Equal(applied, expected) {
		for _, name := range expected {
			if !slices.Contains(applied, name) {
				t.Errorf("migration not applied: %s", name)
			}
		}
		t.Fatalf("ERP migration journal mismatch: applied %d, expected %d migrations", len(applied), len(expected))
	}
}

func assertAgentSchema(t *testing.T, ctx context.Context) {
	t.Helper()
	rows, err := queryPostgres(ctx, pgAddr(), "boombignose", "boombignose", "select relname, relrowsecurity, relforcerowsecurity from pg_class where relnamespace='public'::regnamespace and relname in ('agent_conversations','agent_ocr_results','agent_memory_proposals','agent_memories') order by relname")
	if err != nil || len(rows) != 4 {
		t.Fatalf("expected four agent tables with RLS: %v", err)
	}
	for _, row := range rows {
		if len(row) != 3 || row[1] != "t" || row[2] != "t" {
			t.Fatalf("agent table does not enable and force RLS: %v", row)
		}
	}
}

type actor struct {
	id, token, workspace, name string
	session                    []byte
}

func testNativeConsumerAuthorization(t *testing.T, ctx context.Context, data string) {
	t.Helper()
	keys, err := ensureLocalKeys(data)
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{Proxy: nil}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 10 * time.Second}
	baseURL := "http://" + localAPIListenAddr()
	var secrets []string
	diagnostic := func(body []byte) string {
		// Auth responses contain credentials even when an assertion fails.
		// Report only error fields, never complete signup/session responses.
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(body, &fields); err != nil {
			return "non-object response (body omitted)"
		}
		safe := make(map[string]json.RawMessage)
		for _, key := range []string{"code", "error_code", "message", "msg", "error", "error_description", "details", "hint"} {
			if value, ok := fields[key]; ok {
				safe[key] = value
			}
		}
		encoded, _ := json.Marshal(safe)
		text := string(encoded)
		for _, secret := range secrets {
			text = strings.ReplaceAll(text, secret, "[REDACTED]")
		}
		return text
	}
	request := func(method, path, token string, payload any) (int, []byte) {
		t.Helper()
		var body []byte
		if payload != nil {
			var err error
			body, err = json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
		}
		req, err := http.NewRequestWithContext(ctx, method, baseURL+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		body, err = io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("%s %s response: %v", method, path, err)
		}
		return resp.StatusCode, body
	}
	signIn := func(label string, publicSignup bool) actor {
		t.Helper()
		password := "Native-fixture-" + uuid.NewString()
		secrets = append(secrets, password)
		credentials := map[string]string{
			"email":    "native-" + uuid.NewString() + "@example.test",
			"password": password,
		}
		path, token := "/auth/v1/signup", ""
		payload := map[string]any{"email": credentials["email"], "password": credentials["password"]}
		if !publicSignup {
			status, _ := request(http.MethodPost, path, "", credentials)
			if status != http.StatusForbidden {
				t.Fatalf("subsequent public signup returned HTTP %d, want 403", status)
			}
			path, token = "/auth/v1/admin/users", keys.service
			payload["email_confirm"] = true
		}
		status, body := request(http.MethodPost, path, token, payload)
		if status != http.StatusOK && status != http.StatusCreated {
			t.Fatalf("%s signup: HTTP %d: %s", label, status, diagnostic(body))
		}
		var signup struct {
			ID   string `json:"id"`
			User struct {
				ID string `json:"id"`
			} `json:"user"`
		}
		if err := json.Unmarshal(body, &signup); err != nil {
			t.Fatalf("%s signup returned no user: HTTP %d: %s", label, status, diagnostic(body))
		}
		if !publicSignup {
			signup.User.ID = signup.ID
		}
		if _, err := uuid.Parse(signup.User.ID); err != nil {
			t.Fatalf("%s signup returned an invalid actor ID", label)
		}
		status, body = request(http.MethodPost, "/auth/v1/token?grant_type=password", "", credentials)
		if status != http.StatusOK {
			t.Fatalf("%s password sign-in: HTTP %d: %s", label, status, diagnostic(body))
		}
		var session struct {
			AccessToken  string `json:"access_token"`
			RefreshToken string `json:"refresh_token"`
			User         struct {
				ID   string `json:"id"`
				Role string `json:"role"`
			} `json:"user"`
		}
		if err := json.Unmarshal(body, &session); err != nil {
			t.Fatalf("%s password sign-in returned invalid JSON: %s", label, diagnostic(body))
		}
		if session.AccessToken == "" || session.User.ID != signup.User.ID || session.User.Role != "authenticated" {
			t.Fatalf("%s password sign-in did not return the ordinary signup actor: %s", label, diagnostic(body))
		}
		secrets = append(secrets, session.AccessToken)
		if session.RefreshToken != "" {
			secrets = append(secrets, session.RefreshToken)
		}
		return actor{id: session.User.ID, token: session.AccessToken, name: "Native fixture " + label, session: body}
	}
	provision := func(who *actor) {
		t.Helper()
		status, body := request(http.MethodPost, "/rest/v1/rpc/provision_workspace", who.token, map[string]string{
			"p_name": who.name,
			"p_key":  uuid.NewString(),
		})
		if status != http.StatusOK {
			t.Fatalf("%s onboarding: HTTP %d: %s", who.name, status, diagnostic(body))
		}
		if err := json.Unmarshal(body, &who.workspace); err != nil || who.workspace == "" {
			t.Fatalf("%s onboarding returned no workspace: HTTP %d: %s", who.name, status, diagnostic(body))
		}
		if _, err := uuid.Parse(who.workspace); err != nil {
			t.Fatalf("%s onboarding returned an invalid workspace ID", who.name)
		}
	}
	assertOwnWorkspace := func(who actor) {
		t.Helper()
		path := "/rest/v1/memberships?select=user_id,org_id,role&user_id=eq." + who.id
		status, body := request(http.MethodGet, path, who.token, nil)
		if status != http.StatusOK {
			t.Fatalf("%s own memberships: HTTP %d: %s", who.name, status, diagnostic(body))
		}
		var memberships []struct {
			UserID string `json:"user_id"`
			OrgID  string `json:"org_id"`
			Role   string `json:"role"`
		}
		if err := json.Unmarshal(body, &memberships); err != nil {
			t.Fatalf("%s memberships returned invalid JSON", who.name)
		}
		if len(memberships) != 1 || memberships[0].UserID != who.id || memberships[0].OrgID != who.workspace || memberships[0].Role != "owner" {
			t.Fatalf("%s memberships did not contain exactly the onboarded owner/workspace", who.name)
		}
		status, body = request(http.MethodGet, "/rest/v1/organizations?select=id,name", who.token, nil)
		if status != http.StatusOK {
			t.Fatalf("%s own organizations: HTTP %d: %s", who.name, status, diagnostic(body))
		}
		var organizations []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if err := json.Unmarshal(body, &organizations); err != nil {
			t.Fatalf("%s organizations returned invalid JSON", who.name)
		}
		if len(organizations) != 1 || organizations[0].ID != who.workspace || organizations[0].Name != who.name {
			t.Fatalf("%s organizations did not contain exactly the onboarded workspace", who.name)
		}
	}
	first, second := signIn("first owner", true), signIn("second owner", false)
	if first.id == second.id {
		t.Fatal("ordinary Auth signup did not create isolated actors")
	}
	for _, tc := range []struct {
		who  actor
		want string
	}{{first, "true"}, {second, "false"}} {
		status, body := request(http.MethodPost, "/rest/v1/rpc/current_machine_operator", tc.who.token, map[string]any{})
		if status != http.StatusOK || strings.TrimSpace(string(body)) != tc.want {
			t.Fatalf("%s did not receive the correct automatic operator status: HTTP %d", tc.who.name, status)
		}
	}
	// Enrollment precedes admission and every workspace read under the default policy.
	passwordOnly := first.token
	enrollOwnerAuthenticator(t, request, &first, &secrets, diagnostic)
	provision(&first)
	assertOwnWorkspace(first)
	assertAssistantModule(t, request, first, diagnostic)
	assertPasswordOnlyClosed(t, request, first, passwordOnly, diagnostic)
	testAgentStateEndpoint(t, ctx, data, first.session)
	enrollOwnerAuthenticator(t, request, &second, &secrets, diagnostic)
	status, body := request(http.MethodPost, "/rest/v1/rpc/provision_workspace", second.token, map[string]string{
		"p_name": second.name,
		"p_key":  uuid.NewString(),
	})
	var singletonError struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &singletonError); err != nil || status != http.StatusForbidden || singletonError.Code != "42501" || !strings.Contains(singletonError.Message, "Only the first account") {
		t.Fatalf("Community second workspace was not deliberately denied: HTTP %d: %s", status, diagnostic(body))
	}
	// Community onboarding permits only one workspace per installation. Seed
	// this foreign-workspace negative control only in the fixture's disposable
	// cluster; never replace the RPC, relax its singleton gate, or widen grants.
	second.workspace = uuid.NewString()
	if _, err := queryPostgres(ctx, pgAddr(), "boombignose", "boombignose",
		"begin; insert into public.organizations(id,name,slug) values('"+second.workspace+"','"+second.name+"','native-fixture-"+second.workspace+"'); "+
			"insert into public.memberships(org_id,user_id,role) values('"+second.workspace+"','"+second.id+"','owner'); "+
			"insert into public.org_settings(org_id) values('"+second.workspace+"'); commit;"); err != nil {
		t.Fatalf("seed disposable foreign workspace: %v", err)
	}
	assertOwnWorkspace(first)
	assertOwnWorkspace(second)
	assertInaccessible := func(label, path, token string, allowEmpty bool) {
		t.Helper()
		status, body := request(http.MethodGet, path, token, nil)
		if allowEmpty && status == http.StatusOK {
			var rows []json.RawMessage
			if err := json.Unmarshal(body, &rows); err == nil && strings.TrimSpace(string(body)) != "null" && len(rows) == 0 {
				return
			}
			t.Fatalf("%s exposed rows or returned an invalid row array", label)
		}
		var denied struct {
			Code string `json:"code"`
		}
		if err := json.Unmarshal(body, &denied); err != nil || (status != http.StatusForbidden && status != http.StatusUnauthorized) || denied.Code != "42501" {
			t.Fatalf("%s expected empty rows or deliberate permission denial: HTTP %d: %s", label, status, diagnostic(body))
		}
	}
	for _, pair := range [][2]actor{{first, second}, {second, first}} {
		own, foreign := pair[0], pair[1]
		assertInaccessible(own.name+" foreign membership",
			"/rest/v1/memberships?select=user_id,org_id&user_id=eq."+foreign.id+"&org_id=eq."+foreign.workspace,
			own.token, true)
		assertInaccessible(own.name+" foreign organization",
			"/rest/v1/organizations?select=id&id=eq."+foreign.workspace, own.token, true)
	}
	assertInaccessible("anonymous memberships", "/rest/v1/memberships?select=user_id,org_id", "", false)
	status, body = request(http.MethodPost, "/rest/v1/payments", first.token, map[string]any{
		"org_id":        first.workspace,
		"invoice_id":    uuid.NewString(),
		"amount_satang": 100,
	})
	var paymentError struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &paymentError); err != nil || status != http.StatusForbidden || paymentError.Code != "42501" || !strings.Contains(paymentError.Message, "permission denied for table payments") {
		t.Fatalf("direct command-only payment mutation was not denied by table privileges: HTTP %d: %s", status, diagnostic(body))
	}
}

func enrollOwnerAuthenticator(t *testing.T, request func(method, path, token string, payload any) (int, []byte), who *actor, secrets *[]string, diagnostic func([]byte) string) {
	t.Helper()
	status, body := request(http.MethodPost, "/auth/v1/factors", who.token, map[string]string{
		"factor_type":   "totp",
		"friendly_name": "native fixture authenticator",
	})
	if status != http.StatusOK {
		t.Fatalf("%s authenticator enrollment: HTTP %d: %s", who.name, status, diagnostic(body))
	}
	var enrolled struct {
		ID   string `json:"id"`
		TOTP struct {
			Secret string `json:"secret"`
		} `json:"totp"`
	}
	if err := json.Unmarshal(body, &enrolled); err != nil || enrolled.ID == "" || enrolled.TOTP.Secret == "" {
		t.Fatalf("%s authenticator enrollment returned no factor", who.name)
	}
	if _, err := uuid.Parse(enrolled.ID); err != nil {
		t.Fatalf("%s authenticator enrollment returned an invalid factor id", who.name)
	}
	*secrets = append(*secrets, enrolled.TOTP.Secret)
	if delay := totpWindowDelay(time.Now()); delay > 0 {
		time.Sleep(delay)
	}
	code, err := totpCode(enrolled.TOTP.Secret, time.Now())
	if err != nil {
		t.Fatalf("%s authenticator secret could not be read", who.name)
	}
	*secrets = append(*secrets, code)
	status, body = request(http.MethodPost, "/auth/v1/factors/"+enrolled.ID+"/challenge", who.token, map[string]any{})
	if status != http.StatusOK {
		t.Fatalf("%s authenticator challenge: HTTP %d: %s", who.name, status, diagnostic(body))
	}
	var challenge struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &challenge); err != nil || challenge.ID == "" {
		t.Fatalf("%s authenticator challenge returned no id", who.name)
	}
	status, body = request(http.MethodPost, "/auth/v1/factors/"+enrolled.ID+"/verify", who.token, map[string]string{
		"challenge_id": challenge.ID,
		"code":         code,
	})
	if status != http.StatusOK {
		t.Fatalf("%s authenticator verification: HTTP %d: %s", who.name, status, diagnostic(body))
	}
	var session struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		User         struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	if err := json.Unmarshal(body, &session); err != nil || session.AccessToken == "" || session.User.ID != who.id {
		t.Fatalf("%s authenticator verification did not return that owner's session", who.name)
	}
	assurance, ok := jwtStringClaim(session.AccessToken, "aal")
	if !ok || assurance != "aal2" {
		t.Fatalf("%s authenticator verification did not reach aal2", who.name)
	}
	*secrets = append(*secrets, session.AccessToken)
	if session.RefreshToken != "" {
		*secrets = append(*secrets, session.RefreshToken)
	}
	who.token = session.AccessToken
	who.session = append([]byte(nil), body...)
}

func assertAssistantModule(t *testing.T, request func(method, path, token string, payload any) (int, []byte), who actor, diagnostic func([]byte) string) {
	t.Helper()
	status, body := request(http.MethodGet, "/rest/v1/user_roles?select=role_key&user_id=eq."+who.id+"&org_id=eq."+who.workspace, who.token, nil)
	if status != http.StatusOK {
		t.Fatalf("%s role assignment: HTTP %d: %s", who.name, status, diagnostic(body))
	}
	var roles []struct {
		RoleKey string `json:"role_key"`
	}
	if err := json.Unmarshal(body, &roles); err != nil || len(roles) != 1 || roles[0].RoleKey != "owner" {
		t.Fatalf("%s was not assigned the owner role", who.name)
	}
	status, body = request(http.MethodPost, "/rest/v1/rpc/my_permissions", who.token, map[string]string{"p_org_id": who.workspace})
	if status != http.StatusOK {
		t.Fatalf("%s module permissions: HTTP %d: %s", who.name, status, diagnostic(body))
	}
	var permissions []string
	if err := json.Unmarshal(body, &permissions); err != nil || !slices.Contains(permissions, "assistant:access") {
		t.Fatalf("%s enrolled owner session is missing the assistant module grant", who.name)
	}
}

func assertPasswordOnlyClosed(t *testing.T, request func(method, path, token string, payload any) (int, []byte), who actor, passwordOnly string, diagnostic func([]byte) string) {
	t.Helper()
	status, body := request(http.MethodPost, "/rest/v1/rpc/my_permissions", passwordOnly, map[string]string{"p_org_id": who.workspace})
	if status == http.StatusOK {
		var permissions []string
		if err := json.Unmarshal(body, &permissions); err != nil || len(permissions) != 0 {
			t.Fatalf("%s password-only session kept module permissions after authenticator enrollment", who.name)
		}
		return
	}
	if status != http.StatusUnauthorized && status != http.StatusForbidden {
		t.Fatalf("%s password-only session was not closed after authenticator enrollment: HTTP %d: %s", who.name, status, diagnostic(body))
	}
}

func stringsHasSQL(name string) bool {
	return len(name) > 4 && name[len(name)-4:] == ".sql"
}

func copyFile(src, dst string) error {
	body, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, body, 0o644)
}
