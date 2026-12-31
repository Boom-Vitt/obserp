package bundle

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/launch"
)

// cronSecretFile is this install's scheduler credential, a private file beside the other local keys.
const cronSecretFile = "cron.secret"

// cronSchedulerEnv set to "0" turns the loopback scheduler off, for example when an external scheduler owns the routes.
const cronSchedulerEnv = "OBSERP_CRON_SCHEDULER"

type cronJob struct {
	Path     string
	Interval time.Duration
}

// cronJobs are the bundled server's scheduled routes. Each run is bounded and safe to repeat;
// docs/obserp/BUNDLE.md lists the same cadence. TestCronJobsCoverEveryCronRoute keeps the list complete.
var cronJobs = []cronJob{
	{"/api/cron/notifications", time.Minute},
	{"/api/cron/mobile-push", time.Minute},
	{"/api/cron/outbox", time.Minute},
	{"/api/cron/sign-in-email", time.Minute},
	{"/api/cron/telesale-reminders", time.Minute},
	{"/api/cron/inbox-sla", time.Minute},
	{"/api/cron/inbox-bridge", time.Minute},
	{"/api/cron/work-routing", time.Minute},
	{"/api/cron/payment-reminders", 5 * time.Minute},
	{"/api/cron/appointment-reminders", 5 * time.Minute},
	{"/api/cron/reports", 10 * time.Minute},
	{"/api/cron/followups", time.Hour},
	{"/api/cron/lead-inactivity", time.Hour},
	{"/api/cron/subscriptions", time.Hour},
	{"/api/cron/recurring-journals", time.Hour},
	{"/api/cron/privacy", time.Hour},
	{"/api/cron/research-export", time.Hour},
	// Without dry_run=false the route only previews; each workspace still opts in under Settings > Purchasing.
	{"/api/cron/replenishment?dry_run=false", 24 * time.Hour},
	{"/api/cron/hr-employees", 24 * time.Hour},
	{"/api/cron/personal-data", 24 * time.Hour},
}

// ensureCronSecret returns this install's scheduler credential and creates it once. It reaches only the
// bundled server's environment and the loopback scheduler; it is never a process argument or a log line.
func ensureCronSecret(dataDir string) (string, error) {
	path := filepath.Join(dataDir, cronSecretFile)
	for range 2 {
		body, err := privateRead(path)
		if err == nil {
			value := strings.TrimSpace(string(body))
			if !hexToken(value) {
				return "", errors.New("private scheduler credential is invalid; remove it to create a new one")
			}
			return value, nil
		}
		if !os.IsNotExist(err) {
			return "", errors.New("private scheduler credential is unavailable")
		}
		var buf [32]byte
		if _, err := rand.Read(buf[:]); err != nil {
			return "", err
		}
		value := hex.EncodeToString(buf[:])
		err = createPrivateFile(dataDir, cronSecretFile, []byte(value+"\n"))
		if err == nil {
			return value, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", errors.New("private scheduler credential could not be created")
		}
		// Another start created it first; read that one.
	}
	return "", errors.New("private scheduler credential is unavailable")
}

// createPrivateFile writes a new 0600 file and never replaces an existing one.
func createPrivateFile(dir, name string, body []byte) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	err = hardenCreated(filepath.Join(dir, name))
	if err == nil {
		_, err = file.Write(body)
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = root.Remove(name)
	}
	return err
}

// withCronSecret replaces any inherited CRON_SECRET with this install's credential.
func withCronSecret(parent []string, secret string) []string {
	out := make([]string, 0, len(parent)+1)
	for _, item := range parent {
		if key, _, _ := strings.Cut(item, "="); key != "CRON_SECRET" {
			out = append(out, item)
		}
	}
	return append(out, "CRON_SECRET="+secret)
}

func cronSchedulerEnabled(parent []string) bool {
	for _, item := range parent {
		if value, ok := strings.CutPrefix(item, cronSchedulerEnv+"="); ok && strings.TrimSpace(value) == "0" {
			return false
		}
	}
	return true
}

// cronScheduler calls the bundled server's scheduled routes over numeric loopback. It sends the
// credential only as a bearer header, never follows a redirect and never uses a proxy.
type cronScheduler struct {
	base    *url.URL
	secret  string
	jobs    []cronJob
	tick    time.Duration
	client  *http.Client
	healthy func(context.Context) bool
	logf    func(format string, args ...any)
	now     func() time.Time
	failing map[string]bool
}

func newCronScheduler(rawURL, secret string, jobs []cronJob) (*cronScheduler, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Scheme != "http" || u.User != nil || u.Port() == "" {
		return nil, errors.New("scheduler needs the loopback ERP origin")
	}
	ip := net.ParseIP(u.Hostname())
	if !strings.EqualFold(u.Hostname(), "localhost") && (ip == nil || !ip.IsLoopback()) {
		return nil, errors.New("scheduler needs the loopback ERP origin")
	}
	if !hexToken(secret) {
		return nil, errors.New("scheduler credential is invalid")
	}
	// The bundled server listens on 127.0.0.1 whatever host name the window uses.
	base := &url.URL{Scheme: "http", Host: net.JoinHostPort("127.0.0.1", u.Port())}
	transport := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext, MaxIdleConns: 2, IdleConnTimeout: 90 * time.Second}
	s := &cronScheduler{
		base:   base,
		secret: secret,
		jobs:   jobs,
		tick:   15 * time.Second,
		client: &http.Client{
			Transport: transport,
			// Bounded runs finish well inside this; a stuck call must not hold the other jobs forever.
			Timeout:       5 * time.Minute,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		logf:    func(format string, args ...any) { fmt.Fprintf(os.Stderr, format, args...) },
		now:     time.Now,
		failing: map[string]bool{},
	}
	s.healthy = func(ctx context.Context) bool {
		ok, _ := launch.Ready(ctx, base.String())
		return ok
	}
	return s, nil
}

// run dispatches due jobs one at a time while the server answers its health check, until ctx ends.
func (s *cronScheduler) run(ctx context.Context) {
	next := make([]time.Time, len(s.jobs))
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		if s.healthy(ctx) {
			for i, job := range s.jobs {
				if ctx.Err() != nil {
					return
				}
				if s.now().Before(next[i]) {
					continue
				}
				s.dispatch(ctx, job)
				next[i] = s.now().Add(job.Interval)
			}
		}
		timer.Reset(s.tick)
	}
}

func (s *cronScheduler) dispatch(ctx context.Context, job cronJob) {
	target, err := s.base.Parse(job.Path)
	if err != nil || target.Host != s.base.Host || !strings.HasPrefix(target.Path, "/api/cron/") {
		s.report(job.Path, "refused")
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), nil)
	if err != nil {
		s.report(job.Path, "refused")
		return
	}
	req.Header.Set("Authorization", "Bearer "+s.secret)
	req.Header.Set("User-Agent", "obserp-scheduler")
	res, err := s.client.Do(req)
	if err != nil {
		if ctx.Err() == nil {
			s.report(job.Path, "unreachable")
		}
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	_ = res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		s.report(job.Path, fmt.Sprintf("status %d", res.StatusCode))
		return
	}
	if s.failing[job.Path] {
		delete(s.failing, job.Path)
		s.logf("obserp: scheduled %s recovered\n", routeName(job.Path))
	}
}

// report logs the first failure of a job, not every retry. Only the route and the status are logged.
func (s *cronScheduler) report(path, reason string) {
	if s.failing[path] {
		return
	}
	s.failing[path] = true
	s.logf("obserp: scheduled %s failed (%s)\n", routeName(path), reason)
}

func routeName(path string) string {
	name, _, _ := strings.Cut(path, "?")
	return name
}

// startCronScheduler runs the scheduler until the stack lifecycle closes, then waits for it to stop.
func startCronScheduler(life *stackLifecycle, rawURL, secret string) error {
	s, err := newCronScheduler(rawURL, secret, cronJobs)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.run(ctx)
	}()
	return life.add(func() {
		cancel()
		<-done
	})
}
