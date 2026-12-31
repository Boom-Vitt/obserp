package cutover

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestCutoverMovesOneRowOnLoopback(t *testing.T) {
	bin := requirePostgresBinDir(t)
	sourcePort := freePort(t)
	targetPort := freePort(t)
	startCluster(t, bin, sourcePort)
	startCluster(t, bin, targetPort)
	psqlExec(t, bin, sourcePort, "CREATE TABLE cutover_probe (id int primary key, note text); INSERT INTO cutover_probe (id, note) VALUES (1, 'moved');")
	psqlExec(t, bin, targetPort, "CREATE TABLE cutover_probe (id int primary key, note text); INSERT INTO cutover_probe (id, note) VALUES (1, 'original');")

	sourceURL := fmt.Sprintf("postgresql://boombignose@127.0.0.1:%d/boombignose", sourcePort)
	targetURL := fmt.Sprintf("postgresql://boombignose@127.0.0.1:%d/boombignose", targetPort)
	backup := filepath.Join(t.TempDir(), "target.dump")
	ctx := context.Background()
	var dry bytes.Buffer
	if err := execute(ctx, []string{"dry-run", "--source", sourceURL, "--target", targetURL}, &dry, nil, bin, logRunner(t)); err != nil {
		t.Fatal(err)
	}
	if strings.Count(dry.String(), "tables=public.cutover_probe") != 2 || !strings.Contains(dry.String(), "no backup written") {
		t.Fatal(dry.String())
	}
	if _, err := os.Stat(backup); !os.IsNotExist(err) {
		t.Fatal("dry-run created a backup")
	}

	var applied bytes.Buffer
	if err := execute(ctx, []string{"apply", "--source", sourceURL, "--target", targetURL, "--backup", backup}, &applied, nil, bin, logRunner(t)); err != nil {
		t.Fatal(err)
	}
	if note := mustQuery(t, bin, targetPort, "SELECT note FROM cutover_probe"); note != "moved" {
		t.Fatalf("target note %q", note)
	}
	if note := mustQuery(t, bin, sourcePort, "SELECT note FROM cutover_probe"); note != "moved" {
		t.Fatalf("source note %q", note)
	}
	header, err := os.ReadFile(backup)
	if err != nil || len(header) < 5 || string(header[:5]) != "PGDMP" {
		t.Fatal("backup is not a custom dump")
	}

	if err := execute(ctx, []string{"rollback", "--target", targetURL, "--backup", backup}, &bytes.Buffer{}, nil, bin, logRunner(t)); err != nil {
		t.Fatal(err)
	}
	if note := mustQuery(t, bin, targetPort, "SELECT note FROM cutover_probe"); note != "original" {
		t.Fatalf("note after rollback %q", note)
	}
	if note := mustQuery(t, bin, sourcePort, "SELECT note FROM cutover_probe"); note != "moved" {
		t.Fatalf("source changed %q", note)
	}
}

func logRunner(t *testing.T) Runner {
	t.Helper()
	return func(ctx context.Context, cmd Command) ([]byte, error) {
		out, err := RealRunner(ctx, cmd)
		if err != nil {
			t.Logf("%s failed: %s", filepath.Base(cmd.Name), out)
		}
		return out, err
	}
}

func postgresBinRequired(goos, ci, pgBin string) bool {
	return strings.TrimSpace(pgBin) != "" || (ci != "" && goos == "linux")
}

func requirePostgresBinDir(t *testing.T) string {
	t.Helper()
	if bin := postgresBinDir(); bin != "" {
		return bin
	}
	// Linux CI jobs install PostgreSQL via apt; macOS and Windows bundle jobs
	// pass OBSERP_PG_BIN to test against the assembled portable PostgreSQL
	// (docs/ci/pr-pipeline.md), while unbundled non-Linux fast checks have neither.
	if postgresBinRequired(runtime.GOOS, os.Getenv("CI"), os.Getenv("OBSERP_PG_BIN")) {
		t.Fatal("postgres binaries missing")
	}
	t.Skip("postgres binaries missing")
	return ""
}

func TestPostgresBinRequiredFollowsBundledPlatformPlan(t *testing.T) {
	for _, tc := range []struct {
		goos, ci, pgBin string
		want            bool
	}{
		{"linux", "true", "", true},
		{"darwin", "true", "/bundle/postgres/bin", true},
		{"windows", "true", `C:\bundle\postgres\bin`, true},
		{"darwin", "", "/bundle/postgres/bin", true},
		{"darwin", "true", "", false},
		{"windows", "true", "", false},
		{"linux", "", "", false},
	} {
		if got := postgresBinRequired(tc.goos, tc.ci, tc.pgBin); got != tc.want {
			t.Fatalf("postgresBinRequired(%q, %q, %q) = %v, want %v", tc.goos, tc.ci, tc.pgBin, got, tc.want)
		}
	}
}

func postgresBinDir() string {
	candidates := []string{os.Getenv("OBSERP_PG_BIN")}
	if executable, err := exec.LookPath("initdb"); err == nil {
		candidates = append(candidates, filepath.Dir(executable))
	}
	for _, pattern := range []string{
		"/usr/lib/postgresql/*/bin",
		"/opt/homebrew/opt/postgresql@*/bin",
		"/opt/homebrew/opt/postgresql/bin",
		"/usr/local/opt/postgresql@*/bin",
		"/usr/local/opt/postgresql/bin",
	} {
		matches, _ := filepath.Glob(pattern)
		candidates = append(candidates, matches...)
	}
	candidates = append(candidates, "/Applications/obserp.app/Contents/Resources/bundle/postgres/bin")
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		complete := true
		for _, name := range []string{"postgres", "initdb", "pg_ctl", "psql", "pg_dump", "pg_restore"} {
			if _, err := findTool(candidate, name); err != nil {
				complete = false
				break
			}
		}
		if complete {
			return candidate
		}
	}
	return ""
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func startCluster(t *testing.T, bin string, port int) {
	t.Helper()
	dir := t.TempDir()
	if strings.Contains(dir, " ") {
		t.Fatalf("data dir contains a space: %s", dir)
	}
	data := filepath.Join(dir, "pg")
	runBin(t, bin, "initdb", "-D", data, "-U", "boombignose", "--auth-local=trust", "--auth-host=trust", "--encoding=UTF8", "--no-locale")
	opts := fmt.Sprintf("-c listen_addresses=127.0.0.1 -c port=%d -c unix_socket_directories=", port)
	t.Cleanup(func() {
		_ = execTool(bin, "pg_ctl", "-D", data, "-m", "immediate", "stop")
	})
	if err := execTool(bin, "pg_ctl", "-D", data, "-l", filepath.Join(dir, "server.log"), "-w", "-o", opts, "start"); err != nil {
		log, _ := os.ReadFile(filepath.Join(dir, "server.log"))
		t.Fatalf("isolated PostgreSQL startup failed: %v\n%s", err, log)
	}
	runBin(t, bin, "psql", "-h", "127.0.0.1", "-p", strconv.Itoa(port), "-U", "boombignose", "-d", "postgres", "-v", "ON_ERROR_STOP=1", "-c", "CREATE DATABASE boombignose")
}

func psqlExec(t *testing.T, bin string, port int, sql string) {
	t.Helper()
	if err := execTool(bin, "psql", "-h", "127.0.0.1", "-p", strconv.Itoa(port), "-U", "boombignose", "-d", "boombignose", "-v", "ON_ERROR_STOP=1", "-c", sql); err != nil {
		t.Fatal(err)
	}
}

func mustQuery(t *testing.T, bin string, port int, sql string) string {
	t.Helper()
	out, err := psqlQuery(t, bin, port, sql)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func psqlQuery(t *testing.T, bin string, port int, sql string) (string, error) {
	t.Helper()
	cmd := exec.Command(filepath.Join(bin, "psql"), "-h", "127.0.0.1", "-p", strconv.Itoa(port), "-U", "boombignose", "-d", "boombignose", "-At", "-c", sql) // #nosec G204 -- the binary is psql from the postgres bin dir and the SQL is a test constant
	cmd.Env = testToolEnv(bin, "", false)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func testToolEnv(bin, passfile string, inheritPath bool) []string {
	path := bin
	if inheritPath {
		path = bin + string(os.PathListSeparator) + os.Getenv("PATH")
	}
	env := []string{"LC_ALL=C"}
	if sr := os.Getenv("SystemRoot"); sr != "" {
		if !inheritPath {
			path += string(os.PathListSeparator) + filepath.Join(sr, "System32")
		}
		env = append(env, "SystemRoot="+sr)
	}
	env = append(env, "PATH="+path)
	if passfile != "" {
		env = append(env, "PGPASSFILE="+passfile)
	}
	return env
}

func runBin(t *testing.T, bin, name string, args ...string) {
	t.Helper()
	if err := execTool(bin, name, args...); err != nil {
		t.Fatal(err)
	}
}

func execTool(bin, name string, args ...string) error {
	switch name {
	case "initdb", "pg_ctl", "createdb", "psql":
	default:
		return fmt.Errorf("refusing %s", name)
	}
	cmd := exec.Command(filepath.Join(bin, name), args...) // #nosec G204 -- name is limited to initdb, pg_ctl, createdb, and psql
	cmd.Env = testToolEnv(bin, "", true)
	out, err := runExecToolCommand(cmd, name, args)
	if err != nil {
		return fmt.Errorf("%s: %w: %s", name, err, out)
	}
	return nil
}

func runExecToolCommand(cmd *exec.Cmd, name string, args []string) ([]byte, error) {
	if name == "pg_ctl" && len(args) > 0 && (args[len(args)-1] == "start" || args[len(args)-1] == "restart") {
		// pg_ctl start spawns a detached postgres daemon that inherits stdout/stderr
		// handles on Windows. Direct output to a regular *os.File (never an os/exec pipe)
		// so Wait returns as soon as pg_ctl exits instead of blocking forever on pipe EOF.
		if logPath := pgCtlLogPath(args); logPath != "" {
			return runCommandToFile(cmd, logPath)
		}
		cmd.Stdout = nil
		cmd.Stderr = nil
		return nil, cmd.Run()
	}
	return cmd.CombinedOutput()
}

func pgCtlLogPath(args []string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-l" && args[i+1] != "" {
			return filepath.Join(filepath.Dir(args[i+1]), "pg_ctl.log")
		}
	}
	return ""
}

func runCommandToFile(cmd *exec.Cmd, path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	cmd.Stdout = f
	cmd.Stderr = f
	runErr := cmd.Run()
	_ = f.Close()
	if runErr != nil {
		out, _ := os.ReadFile(path)
		return out, runErr
	}
	return nil, nil
}

func TestHelperCutoverGrandchildHoldsOutput(t *testing.T) {
	role := os.Getenv("OBSERP_TEST_GRANDCHILD_ROLE")
	if role == "" {
		return
	}
	if role == "grandchild" {
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}
	if role == "parent" {
		exe, err := os.Executable()
		if err != nil {
			os.Exit(2)
		}
		grand := exec.Command(exe, "-test.run=^TestHelperCutoverGrandchildHoldsOutput$")
		grand.Env = append(os.Environ(), "OBSERP_TEST_GRANDCHILD_ROLE=grandchild")
		grand.Stdout = os.Stdout
		grand.Stderr = os.Stderr
		if err := grand.Start(); err != nil {
			os.Exit(3)
		}
		if pidFile := os.Getenv("OBSERP_TEST_GRANDCHILD_PIDFILE"); pidFile != "" {
			_ = os.WriteFile(pidFile, []byte(strconv.Itoa(grand.Process.Pid)), 0o600)
		}
		if msg := os.Getenv("OBSERP_TEST_DIAG_MSG"); msg != "" {
			_, _ = fmt.Fprintln(os.Stderr, msg)
		}
		code, _ := strconv.Atoi(os.Getenv("OBSERP_TEST_EXIT_CODE"))
		os.Exit(code)
	}
}

func TestExecToolPgCtlStartDoesNotHangWhenGrandchildHoldsOutput(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		exitCode string
		diagMsg  string
		wantErr  bool
	}{
		{name: "success", exitCode: "0", diagMsg: "server started", wantErr: false},
		{name: "failure preserves output", exitCode: "1", diagMsg: "pg_ctl: simulated start failure", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			pidFile := filepath.Join(dir, "grandchild.pid")
			killGrandchild := func() {
				if raw, err := os.ReadFile(pidFile); err == nil {
					if pid, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil {
						if p, err := os.FindProcess(pid); err == nil {
							_ = p.Kill()
							_, _ = p.Wait()
						}
					}
				}
			}
			t.Cleanup(killGrandchild)
			cmd := exec.Command(exe, "-test.run=^TestHelperCutoverGrandchildHoldsOutput$")
			cmd.Env = append(os.Environ(),
				"OBSERP_TEST_GRANDCHILD_ROLE=parent",
				"OBSERP_TEST_GRANDCHILD_PIDFILE="+pidFile,
				"OBSERP_TEST_EXIT_CODE="+tc.exitCode,
				"OBSERP_TEST_DIAG_MSG="+tc.diagMsg,
			)
			args := []string{"-D", filepath.Join(dir, "pg"), "-l", filepath.Join(dir, "server.log"), "-w", "start"}
			type result struct {
				out []byte
				err error
			}
			done := make(chan result, 1)
			go func() {
				out, err := runExecToolCommand(cmd, "pg_ctl", args)
				done <- result{out: out, err: err}
			}()
			select {
			case res := <-done:
				if tc.wantErr {
					if res.err == nil {
						t.Fatal("expected error from failing pg_ctl start")
					}
					if !strings.Contains(string(res.out), tc.diagMsg) {
						t.Fatalf("failure output = %q, want %q", res.out, tc.diagMsg)
					}
				} else if res.err != nil {
					t.Fatalf("unexpected error: %v (%s)", res.err, res.out)
				}
			case <-time.After(3 * time.Second):
				killGrandchild()
				t.Fatal("pg_ctl start hung waiting for pipe EOF while detached grandchild held output open")
			}
		})
	}
}
