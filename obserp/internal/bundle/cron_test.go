package bundle

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var syntheticCronSecret = strings.Repeat("a", 64)

const syntheticAPNSKey = "-----BEGIN PRIVATE KEY-----\nc3ludGhldGljLWtleS1ub3QtcmVhbA==\n-----END PRIVATE KEY-----"

func TestEnsureCronSecretIsPrivateStableAndPerInstall(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	secret, err := ensureCronSecret(first)
	if err != nil || !hexToken(secret) {
		t.Fatalf("secret was not created: %v", err)
	}
	info, err := os.Stat(filepath.Join(first, cronSecretFile))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal("scheduler credential is not a private 0600 file")
	}
	again, err := ensureCronSecret(first)
	if err != nil || again != secret {
		t.Fatal("restart rotated the scheduler credential")
	}
	other, err := ensureCronSecret(second)
	if err != nil || other == secret {
		t.Fatal("each install must get its own scheduler credential")
	}
	keys, err := ensureLocalKeys(first)
	if err != nil || secret == keys.secret || secret == keys.anon || secret == keys.service {
		t.Fatal("scheduler credential reused a local signing key")
	}
}

func TestEnsureCronSecretRefusesUnsafeFilesWithoutEchoingThem(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, cronSecretFile)
	if err := os.WriteFile(path, []byte(syntheticCronSecret+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureCronSecret(dir); err == nil || strings.Contains(err.Error(), syntheticCronSecret) {
		t.Fatalf("readable scheduler credential accepted or echoed: %v", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("short-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureCronSecret(dir); err == nil || strings.Contains(err.Error(), "short-value") {
		t.Fatalf("malformed scheduler credential accepted or echoed: %v", err)
	}
	unchanged, _ := os.ReadFile(path)
	if string(unchanged) != "short-value\n" {
		t.Fatal("an existing credential file was replaced instead of reported")
	}
}

func TestWithCronSecretReplacesAnyInheritedValue(t *testing.T) {
	got := withCronSecret([]string{"PATH=/usr/bin", "CRON_SECRET=inherited-value", "CRON_SECRET_HINT=kept"}, syntheticCronSecret)
	want := []string{"PATH=/usr/bin", "CRON_SECRET_HINT=kept", "CRON_SECRET=" + syntheticCronSecret}
	if !slices.Equal(got, want) {
		t.Fatalf("env = %v", got)
	}
	if !cronSchedulerEnabled(nil) || !cronSchedulerEnabled([]string{"OBSERP_CRON_SCHEDULER=1"}) || cronSchedulerEnabled([]string{"OBSERP_CRON_SCHEDULER=0"}) {
		t.Fatal("scheduler switch must default on and accept only 0 to turn off")
	}
}

func TestChildEnvForwardsValidatedDeliverySettings(t *testing.T) {
	parent := []string{
		"PATH=/usr/bin",
		"CRON_SECRET=" + syntheticCronSecret,
		"RESEND_API_KEY=re_synthetic_mail_key",
		"EMAIL_FROM=obserp <billing@example.invalid>",
		"SIGN_IN_EMAIL_ENABLED=1",
		"MOBILE_PUSH_ENABLED=1",
		"APNS_KEY_ID=ABCDE12345",
		"APNS_TEAM_ID=TEAM123456",
		"APNS_TOPIC=com.example.obserp",
		"APNS_ENVIRONMENT=sandbox",
		"APNS_PRIVATE_KEY=" + syntheticAPNSKey,
		"OBSERP_UPDATE_FEED_URL=https://updates.example.invalid/obserp",
		"OPENAI_API_KEY=synthetic-cloud-model-key",
		"ANTHROPIC_API_KEY=synthetic-cloud-model-key",
		"OPENROUTER_API_KEY=synthetic-cloud-model-key",
	}
	env, err := ChildEnv(parent, "3100")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"CRON_SECRET=" + syntheticCronSecret,
		"RESEND_API_KEY=re_synthetic_mail_key",
		"EMAIL_FROM=obserp <billing@example.invalid>",
		"SIGN_IN_EMAIL_ENABLED=1",
		"MOBILE_PUSH_ENABLED=1",
		"APNS_KEY_ID=ABCDE12345",
		"APNS_TEAM_ID=TEAM123456",
		"APNS_TOPIC=com.example.obserp",
		"APNS_ENVIRONMENT=sandbox",
		"APNS_PRIVATE_KEY=" + syntheticAPNSKey,
		"OBSERP_UPDATE_FEED_URL=https://updates.example.invalid/obserp/",
	} {
		if !slices.Contains(env, want) {
			t.Fatalf("missing %s", strings.SplitN(want, "=", 2)[0])
		}
	}
	if joined := strings.Join(env, "\n"); strings.Contains(joined, "synthetic-cloud-model-key") {
		t.Fatal("a cloud model key reached the bundled server")
	}
	blank, err := ChildEnv([]string{"RESEND_API_KEY=", "APNS_TOPIC=  ", "OBSERP_UPDATE_FEED_URL="}, "3100")
	if err != nil {
		t.Fatal("blank optional delivery settings must stay unset")
	}
	for _, item := range blank {
		key, _, _ := strings.Cut(item, "=")
		if isDeliverySetting(key) || key == "OBSERP_UPDATE_FEED_URL" || key == "CRON_SECRET" {
			t.Fatalf("blank %s was forwarded", key)
		}
	}
	dropped, err := ChildEnv([]string{"CRON_SECRET=guessable"}, "3100")
	if err != nil || slices.ContainsFunc(dropped, func(item string) bool { return strings.HasPrefix(item, "CRON_SECRET=") }) {
		t.Fatal("only the generated per-install scheduler credential may reach the server")
	}
}

func TestChildEnvRejectsInvalidDeliverySettingsWithoutEchoingThem(t *testing.T) {
	for _, item := range []string{
		"RESEND_API_KEY=two words-secret",
		"RESEND_API_KEY=" + strings.Repeat("k", 257),
		"EMAIL_FROM=billing@example.invalid\r\nBcc: leak-secret@example.invalid",
		"SIGN_IN_EMAIL_ENABLED=true",
		"MOBILE_PUSH_ENABLED=yes",
		"APNS_KEY_ID=short-secret",
		"APNS_TEAM_ID=lowercase12",
		"APNS_TOPIC=bad/topic-secret",
		"APNS_ENVIRONMENT=staging-secret",
		"APNS_PRIVATE_KEY=not-a-pem-secret",
		"OBSERP_UPDATE_FEED_URL=http://updates.example.invalid/feed-secret",
		"OBSERP_UPDATE_FEED_URL=https://user:pass-secret@updates.example.invalid/",
		"OBSERP_UPDATE_FEED_URL=https://updates.example.invalid/?token=feed-secret",
		"OBSERP_UPDATE_FEED_URL=https://updates.example.invalid/a/../feed-secret",
	} {
		key, value, _ := strings.Cut(item, "=")
		_, err := ChildEnv([]string{item}, "3100")
		if err == nil {
			t.Fatalf("invalid %s accepted", key)
		}
		if strings.Contains(err.Error(), value) || strings.Contains(err.Error(), "secret") {
			t.Fatalf("%s error echoed its value: %v", key, err)
		}
	}
}

func TestDeliverySecretsStayOutOfOtherChildProcesses(t *testing.T) {
	secrets := map[string]string{
		"RESEND_API_KEY":   "re_synthetic_mail_key",
		"APNS_PRIVATE_KEY": syntheticAPNSKey,
		"CRON_SECRET":      syntheticCronSecret,
	}
	parent := []string{"PATH=/usr/bin", "HOME=/tmp/obserp-home"}
	for key, value := range secrets {
		t.Setenv(key, value)
		parent = append(parent, key+"="+value)
	}
	for name, env := range map[string][]string{
		"auth/postgrest": copiedProcessEnv(),
		"llama-server":   modelProcessEnv(parent),
		"gotrue":         authProcessEnv("/opt/boombignose/migrations", "install-specific-secret"),
	} {
		joined := strings.Join(env, "\n")
		for key, value := range secrets {
			if strings.Contains(joined, key) || strings.Contains(joined, value) {
				t.Fatalf("%s environment received %s", name, key)
			}
		}
	}
}

type cronRecorder struct {
	mu       sync.Mutex
	requests []*http.Request
}

func (c *cronRecorder) handler(status int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		c.requests = append(c.requests, r.Clone(context.Background()))
		c.mu.Unlock()
		w.WriteHeader(status)
	}
}

func (c *cronRecorder) snapshot() []*http.Request {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.requests)
}

func testScheduler(t *testing.T, origin string, jobs []cronJob) (*cronScheduler, *strings.Builder, *sync.Mutex) {
	t.Helper()
	s, err := newCronScheduler(origin, syntheticCronSecret, jobs)
	if err != nil {
		t.Fatal(err)
	}
	s.tick = 5 * time.Millisecond
	s.healthy = func(context.Context) bool { return true }
	logs, mu := &strings.Builder{}, &sync.Mutex{}
	s.logf = func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		fmt.Fprintf(logs, format, args...)
	}
	return s, logs, mu
}

func runFor(t *testing.T, s *cronScheduler, until func() bool) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); s.run(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	for !until() {
		if time.Now().After(deadline) {
			cancel()
			<-done
			t.Fatal("scheduler did not reach the expected state")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("scheduler did not stop after cancel")
	}
}

func TestCronSchedulerWaitsForHealthThenPostsBearerOverLoopback(t *testing.T) {
	rec := &cronRecorder{}
	server := httptest.NewServer(rec.handler(http.StatusOK))
	defer server.Close()
	jobs := []cronJob{{"/api/cron/notifications", time.Hour}, {"/api/cron/replenishment?dry_run=false", time.Hour}}
	s, _, _ := testScheduler(t, strings.Replace(server.URL, "127.0.0.1", "localhost", 1), jobs)
	var probes atomic.Int32
	s.healthy = func(context.Context) bool {
		if probes.Add(1) <= 3 {
			if len(rec.snapshot()) != 0 {
				t.Error("a job ran before the server was healthy")
			}
			return false
		}
		return true
	}
	runFor(t, s, func() bool { return len(rec.snapshot()) >= 2 })
	requests := rec.snapshot()
	if len(requests) != 2 {
		t.Fatalf("an hourly job ran %d times in one hour window", len(requests))
	}
	for i, r := range requests {
		want := jobs[i].Path
		if got := r.URL.RequestURI(); got != want || r.Method != http.MethodPost {
			t.Fatalf("request %d = %s %s, want POST %s", i, r.Method, got, want)
		}
		if r.Header.Get("Authorization") != "Bearer "+syntheticCronSecret || r.Header.Get("X-Cron-Secret") != "" {
			t.Fatal("scheduler must authenticate with the bearer header only")
		}
		if !strings.HasPrefix(r.Host, "127.0.0.1:") {
			t.Fatalf("scheduler left numeric loopback: %s", r.Host)
		}
	}
}

func TestCronSchedulerRepeatsOnEachInterval(t *testing.T) {
	rec := &cronRecorder{}
	server := httptest.NewServer(rec.handler(http.StatusOK))
	defer server.Close()
	s, _, _ := testScheduler(t, server.URL, []cronJob{{"/api/cron/outbox", 10 * time.Millisecond}, {"/api/cron/hr-employees", time.Hour}})
	runFor(t, s, func() bool {
		count := 0
		for _, r := range rec.snapshot() {
			if r.URL.Path == "/api/cron/outbox" {
				count++
			}
		}
		return count >= 3
	})
	daily := 0
	for _, r := range rec.snapshot() {
		if r.URL.Path == "/api/cron/hr-employees" {
			daily++
		}
	}
	if daily != 1 {
		t.Fatalf("a long-interval job ran %d times", daily)
	}
}

func TestCronSchedulerStopsAnInFlightCallOnCancel(t *testing.T) {
	started := make(chan struct{})
	var once sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(started) })
		<-r.Context().Done()
	}))
	defer server.Close()
	s, logs, mu := testScheduler(t, server.URL, []cronJob{{"/api/cron/reports", time.Minute}})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); s.run(ctx) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("job never started")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("scheduler kept waiting on a cancelled call")
	}
	mu.Lock()
	defer mu.Unlock()
	if logs.Len() != 0 {
		t.Fatalf("a cancelled call was reported as a failure: %s", logs.String())
	}
}

func TestCronSchedulerNeverFollowsRedirectsOrLogsTheSecret(t *testing.T) {
	var leaked atomic.Bool
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { leaked.Store(true) }))
	defer elsewhere.Close()
	var calls atomic.Int32
	var fail atomic.Bool
	fail.Store(true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if fail.Load() {
			http.Redirect(w, r, elsewhere.URL+"/collect?secret="+r.Header.Get("Authorization"), http.StatusTemporaryRedirect)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	s, logs, mu := testScheduler(t, server.URL, []cronJob{{"/api/cron/followups", time.Millisecond}})
	runFor(t, s, func() bool { return calls.Load() >= 3 })
	fail.Store(false)
	runFor(t, s, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return strings.Contains(logs.String(), "recovered")
	})
	if leaked.Load() {
		t.Fatal("scheduler followed a redirect off its loopback server")
	}
	mu.Lock()
	defer mu.Unlock()
	text := logs.String()
	if strings.Count(text, "failed") != 1 || !strings.Contains(text, "/api/cron/followups failed (status 307)") {
		t.Fatalf("failures must be logged once with route and status only: %q", text)
	}
	if strings.Contains(text, syntheticCronSecret) || strings.Contains(text, "Bearer") {
		t.Fatal("scheduler logged its credential")
	}
}

func TestCronSchedulerRefusesNonLoopbackTargetsAndWeakSecrets(t *testing.T) {
	for _, origin := range []string{"http://erp.example.invalid:3100", "https://127.0.0.1:3100", "http://127.0.0.1", "http://user@127.0.0.1:3100", "http://10.0.0.5:3100"} {
		if _, err := newCronScheduler(origin, syntheticCronSecret, cronJobs); err == nil {
			t.Fatalf("scheduler accepted %s", origin)
		}
	}
	if _, err := newCronScheduler("http://127.0.0.1:3100", "guessable", cronJobs); err == nil {
		t.Fatal("scheduler accepted a weak credential")
	}
	s, err := newCronScheduler("http://[::1]:3100", syntheticCronSecret, cronJobs)
	if err != nil || s.base.String() != "http://127.0.0.1:3100" {
		t.Fatal("loopback ERP origin did not map to the bundled server listener")
	}
	if transport, ok := s.client.Transport.(*http.Transport); !ok || transport.Proxy != nil {
		t.Fatal("scheduler must never send its credential through a proxy")
	}
}

func TestCronJobsCoverEveryCronRoute(t *testing.T) {
	expected := []string{
		"/api/cron/notifications",
		"/api/cron/mobile-push",
		"/api/cron/outbox",
		"/api/cron/sign-in-email",
		"/api/cron/telesale-reminders",
		"/api/cron/inbox-sla",
		"/api/cron/inbox-bridge",
		"/api/cron/work-routing",
		"/api/cron/payment-reminders",
		"/api/cron/appointment-reminders",
		"/api/cron/reports",
		"/api/cron/followups",
		"/api/cron/lead-inactivity",
		"/api/cron/subscriptions",
		"/api/cron/recurring-journals",
		"/api/cron/privacy",
		"/api/cron/research-export",
		"/api/cron/replenishment",
		"/api/cron/hr-employees",
		"/api/cron/personal-data",
	}
	var scheduled []string
	seen := make(map[string]struct{}, len(cronJobs))
	for _, job := range cronJobs {
		if job.Interval < time.Minute || !strings.HasPrefix(job.Path, "/api/cron/") {
			t.Fatalf("job %s has an unsafe interval or path", job.Path)
		}
		name := routeName(job.Path)
		if _, dup := seen[name]; dup {
			t.Fatalf("duplicate cron route %s", name)
		}
		seen[name] = struct{}{}
		scheduled = append(scheduled, name)
	}
	slices.Sort(expected)
	slices.Sort(scheduled)
	if !slices.Equal(expected, scheduled) {
		t.Fatalf("cron routes %v differ from scheduled jobs %v", expected, scheduled)
	}
}

func TestCronSchedulerStopsWithTheStackLifecycle(t *testing.T) {
	life := &stackLifecycle{cancel: func() {}, done: make(chan struct{}), startupDone: true}
	// Nothing listens here, so the scheduler stays in its health wait until the stack closes.
	if err := startCronScheduler(life, "http://127.0.0.1:9", syntheticCronSecret); err != nil {
		t.Fatal(err)
	}
	closed := make(chan struct{})
	go func() { life.close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("closing the stack did not stop the scheduler")
	}
	if err := startCronScheduler(life, "http://127.0.0.1:9", syntheticCronSecret); err == nil {
		t.Fatal("a closed stack started a scheduler")
	}
}
