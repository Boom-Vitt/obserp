package bundle

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestDefaultRoot(t *testing.T) {
	for _, tt := range []struct {
		name       string
		executable string
		want       string
	}{
		{"portable", filepath.Join("opt", "obserp"), filepath.Join("opt", "bundle")},
		{"not an app", filepath.Join("opt", "portable", "Contents", "MacOS", "obserp"), filepath.Join("opt", "portable", "Contents", "MacOS", "bundle")},
		{"not MacOS", filepath.Join("opt", "obserp.app", "Contents", "bin", "obserp"), filepath.Join("opt", "obserp.app", "Contents", "bin", "bundle")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := DefaultRoot(tt.executable); got != tt.want {
				t.Fatalf("DefaultRoot(%q) = %q, want %q", tt.executable, got, tt.want)
			}
		})
	}
	executable := filepath.Join(t.TempDir(), "obserp.app", "Contents", "MacOS", "obserp")
	want := filepath.Join(filepath.Dir(executable), "bundle")
	if runtime.GOOS == "darwin" {
		want = filepath.Join(filepath.Dir(filepath.Dir(executable)), "Resources", "bundle")
	}
	layout := writeBundle(t, want, true)
	if got := DefaultRoot(executable); got != layout.Root || !Valid(got) {
		t.Fatalf("application bundle lookup = %q, want discoverable %q", got, layout.Root)
	}
}

func writeBundle(t *testing.T, root string, withPostgres bool) Layout {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, "erp"), 0o755); err != nil {
		t.Fatal(err)
	}
	server := filepath.Join(root, "erp", "server.js")
	if err := os.WriteFile(server, []byte("// fixture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	node := filepath.Join(root, exeName("node"))
	if err := os.WriteFile(node, []byte("not a real runtime"), 0o755); err != nil {
		t.Fatal(err)
	}
	if withPostgres {
		dir := filepath.Join(root, "postgres", "bin")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, exeName("postgres")), []byte("postgres"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	layout, err := Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	return layout
}

func TestAllowedBundleCommandRejectsOtherPrograms(t *testing.T) {
	root := t.TempDir()
	layout := writeBundle(t, root, false)
	cmd, err := ERPCommand(layout, "http://127.0.0.1:3100", []string{"PATH=/usr/bin"})
	if err != nil {
		t.Fatal(err)
	}
	if err := allowedBundleCommand(cmd); err != nil {
		t.Fatal(err)
	}
	if err := allowedBundleCommand(Command{Name: "node", Args: []string{layout.Server}}); err == nil {
		t.Fatal("a PATH lookup must be refused")
	}
	if err := allowedBundleCommand(Command{Name: layout.Node, Args: []string{"-e", "process.exit(0)"}}); err == nil {
		t.Fatal("node eval must be refused")
	}
}

func TestDiscoverRequiresNodeAndServer(t *testing.T) {
	if _, err := Discover(t.TempDir()); err != ErrIncomplete {
		t.Fatalf("empty tree: %v", err)
	}
	root := t.TempDir()
	layout := writeBundle(t, root, false)
	if layout.Node == "" || layout.Server == "" {
		t.Fatalf("layout: %+v", layout)
	}
	if layout.Postgres != "" {
		t.Fatal("postgres file was not part of this fixture")
	}
	if !Valid(root) {
		t.Fatal("expected a valid bundle")
	}
}

func TestDiscoverRecordsPostgresWithoutStartingIt(t *testing.T) {
	root := t.TempDir()
	layout := writeBundle(t, root, true)
	if layout.Postgres == "" {
		t.Fatal("expected the portable postgres path")
	}
	parent := []string{"OPENROUTER_API_KEY=secret-value", "PATH=/usr/bin"}
	cmd, err := ERPCommand(layout, "http://127.0.0.1:3100", parent)
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Name != layout.Node {
		t.Fatalf("command must be the bundled node, got %s", cmd.Name)
	}
	if strings.Contains(cmd.Name, "postgres") {
		t.Fatal("erp command must not be postgres")
	}
	joined := strings.Join(cmd.Args, " ")
	if strings.Contains(joined, "pull") {
		t.Fatalf("erp command must not pull a model: %+v", cmd)
	}
	for _, item := range cmd.Env {
		if strings.Contains(item, "OPENROUTER") || strings.Contains(item, "secret-value") {
			t.Fatalf("cloud key leaked into child env: %s", item)
		}
	}
}

func TestChildEnvDropsCloudURLWithoutEchoingIt(t *testing.T) {
	_, err := ChildEnv([]string{"NEXT_PUBLIC_SUPABASE_URL=https://hidden.supabase.co"}, "3100")
	if err == nil {
		t.Fatal("hosted supabase must be refused")
	}
	if strings.Contains(err.Error(), "hidden.supabase.co") || strings.Contains(err.Error(), "https://") {
		t.Fatalf("error leaked the url: %v", err)
	}
}

func TestChildEnvKeepsLocalSupabaseAndPort(t *testing.T) {
	env, err := ChildEnv([]string{
		"NEXT_PUBLIC_SUPABASE_URL=http://127.0.0.1:54421",
		"SUPABASE_SERVICE_ROLE_KEY=local-test-role",
		"OPENAI_API_KEY=sk-test",
		"PATH=/usr/bin",
	}, "3100")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(env, "\n")
	if !strings.Contains(text, "PORT=3100") || !strings.Contains(text, "HOST=127.0.0.1") || !strings.Contains(text, "HOSTNAME=127.0.0.1") {
		t.Fatalf("bind env: %s", text)
	}
	if !strings.Contains(text, "http://127.0.0.1:54421") || !strings.Contains(text, "local-test-role") {
		t.Fatalf("local supabase values missing: %s", text)
	}
	if strings.Contains(text, "OPENAI") || strings.Contains(text, "sk-test") {
		t.Fatalf("cloud key leaked: %s", text)
	}
}

func TestChildEnvKeepsLoopbackVLLM(t *testing.T) {
	env, err := ChildEnv([]string{"AI_PROVIDER=vllm", "AI_BASE_URL=http://127.0.0.1:8000"}, "3100")
	if err != nil {
		t.Fatal(err)
	}
	if text := strings.Join(env, "\n"); !strings.Contains(text, "AI_PROVIDER=vllm") || !strings.Contains(text, "AI_BASE_URL=http://127.0.0.1:8000") {
		t.Fatalf("vllm env: %s", text)
	}
	if _, err := ChildEnv([]string{"AI_PROVIDER=vllm", "AI_BASE_URL=https://models.example:8000"}, "3100"); err == nil || strings.Contains(err.Error(), "models.example") {
		t.Fatalf("remote vllm: %v", err)
	}
	if _, err := ChildEnv([]string{"AI_PROVIDER=openrouter"}, "3100"); err == nil {
		t.Fatal("a provider other than llamacpp or vllm was accepted")
	}
}

// Document OCR needs the vision model. A chat default here made every OCR request answer "OCR_MODEL must name an allowed local vision model".
func TestERPCommandForwardsOnlySupportedStaffASR(t *testing.T) {
	isolatedPorts(t)
	const key = "OBSERP_ASR_MODEL="
	layout := Layout{Obserpd: "/opt/bundle/obserpd"}
	const origin = "http://127.0.0.1:55400"
	for _, model := range []string{"", "paxalabs/paxa-poopeyasr-50m-4bit-mlx", "nectec/Pathumma-stt-th-fastconformer-rnnt-large"} {
		cmd, err := ERPCommand(layout, origin, []string{key + model})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, item := range cmd.Env {
			if strings.HasPrefix(item, key) {
				got = append(got, item)
			}
		}
		var want []string
		if model != "" {
			want = []string{key + model}
		}
		if !slices.Equal(got, want) {
			t.Errorf("ASR selection = %v, want %v", got, want)
		}
	}
	for _, invalid := range []string{"other/model", "https://invalid.example/test", "nectec/Pathumma-stt-th-fastconformer-rnnt-large\n"} {
		if _, err := ERPCommand(layout, origin, []string{key + invalid}); err == nil || strings.Contains(err.Error(), invalid) {
			t.Error("unsupported ASR selection was accepted or echoed")
		}
	}
}

func TestChildEnvDefaultsOCRToTheVisionModelNotTheChatModel(t *testing.T) {
	env, err := ChildEnv(nil, "3100")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(env, "\n")
	if !strings.Contains(text, "OCR_MODEL="+OCRModel+"\n") && !strings.HasSuffix(text, "OCR_MODEL="+OCRModel) {
		t.Fatalf("default OCR model: %s", text)
	}
	if OCRModel == LocalModel {
		t.Fatal("chat and OCR defaults must differ")
	}
	env, err = ChildEnv([]string{"OCR_MODEL=qwen3.5:4b"}, "3100")
	if err != nil || !strings.Contains(strings.Join(env, "\n"), "OCR_MODEL=qwen3.5:4b") {
		t.Fatalf("explicit OCR model: %v %v", err, env)
	}
}

func TestChildEnvCopiesTotpFlagOnlyWhenEnabled(t *testing.T) {
	env, err := ChildEnv([]string{"LOCAL_TOTP_ENROLL=1"}, "3100")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(env, "\n"), "LOCAL_TOTP_ENROLL=1") {
		t.Fatalf("flag was not copied: %s", strings.Join(env, "\n"))
	}
	closed, err := ChildEnv([]string{"LOCAL_TOTP_ENROLL=true"}, "3100")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(closed, "\n"), "LOCAL_TOTP_ENROLL") {
		t.Fatalf("non-1 flag was copied: %s", strings.Join(closed, "\n"))
	}
}

func TestChildEnvPassesDataFactoryHomeOnlyForAnExistingAbsoluteDir(t *testing.T) {
	const key = "DATA_FACTORY_HOME="
	const marker = "private-store-name"
	home := t.TempDir()
	defaultDir := filepath.Join(home, ".data-factory")
	processDir := filepath.Join(home, "process-data-factory")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("DATA_FACTORY_HOME", processDir)
	for _, fallbackDir := range []string{defaultDir, processDir} {
		if err := os.Mkdir(fallbackDir, 0o700); err != nil {
			t.Fatal(err)
		}
		sentinel := filepath.Join(fallbackDir, "sentinel")
		if err := os.WriteFile(sentinel, []byte("untouched"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			entries, err := os.ReadDir(fallbackDir)
			if err != nil || len(entries) != 1 || entries[0].Name() != "sentinel" {
				t.Errorf("fallback store %s contents changed: %v %v", fallbackDir, entries, err)
			}
			if data, err := os.ReadFile(sentinel); err != nil || string(data) != "untouched" {
				t.Errorf("fallback store %s sentinel changed: %q %v", fallbackDir, data, err)
			}
		})
	}
	parent := []string{"HOME=" + home, "USERPROFILE=" + home}
	baseline, err := ChildEnv(parent, "46100")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(baseline, "\n"), key) {
		t.Fatal("unset home was exported")
	}
	for _, value := range []string{"", " \t "} {
		env, err := ChildEnv(append(parent, key+value), "46100")
		if err != nil || !slices.Equal(env, baseline) {
			t.Fatalf("blank home changed the child environment: %v", err)
		}
	}

	dir := filepath.Join(t.TempDir(), marker)
	child := filepath.Join(dir, "child")
	if err := os.MkdirAll(child, 0o700); err != nil {
		t.Fatal(err)
	}
	sep := string(filepath.Separator)
	accept := func(t *testing.T, value, want string) {
		t.Helper()
		env, err := ChildEnv(append(parent, key+value), "46100")
		if err != nil {
			t.Fatal(err)
		}
		if len(env) != len(baseline)+1 || !slices.Contains(env, key+want) {
			t.Fatalf("expected one export of the normalized home, got %v", env)
		}
		if remaining := slices.DeleteFunc(env, func(item string) bool { return item == key+want }); !slices.Equal(remaining, baseline) {
			t.Fatalf("home changed other child exports: %v", remaining)
		}
		original, err := os.Stat(strings.TrimSpace(value))
		if err != nil {
			t.Fatal(err)
		}
		normalized, err := os.Stat(want)
		if err != nil || !os.SameFile(original, normalized) {
			t.Fatalf("export changed the store directory: %v", err)
		}
	}
	for name, value := range map[string]string{
		"absolute":            dir,
		"trimmed":             " \t" + dir + "\t ",
		"trailing separators": dir + sep + sep,
		"same directory":      child + sep + "..",
	} {
		t.Run(name, func(t *testing.T) { accept(t, value, dir) })
	}

	refuse := func(t *testing.T, value string) {
		t.Helper()
		env, err := ChildEnv(append(parent, key+value), "46100")
		if err == nil || !strings.Contains(err.Error(), "DATA_FACTORY_HOME") {
			t.Fatalf("expected a DATA_FACTORY_HOME error, got %v", err)
		}
		if strings.Contains(err.Error(), marker) || strings.Contains(err.Error(), dir) {
			t.Fatalf("error disclosed the directory: %v", err)
		}
		if env != nil {
			t.Fatal("invalid home produced a child environment")
		}
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "missing")
	for name, value := range map[string]string{
		"relative":   marker + "/child",
		"tilde":      "~/" + marker,
		"line break": dir + "\nchild",
		"NUL":        dir + "\x00child",
		"missing":    missing,
		"file":       file,
	} {
		t.Run(name, func(t *testing.T) { refuse(t, value) })
	}
	t.Run("erased components", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Windows normalizes parent components during path lookup")
		}
		t.Run("missing", func(t *testing.T) { refuse(t, missing+sep+"..") })
		t.Run("file", func(t *testing.T) { refuse(t, file+sep+"..") })
	})

	t.Run("symlinks", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlink creation may require privileges")
		}
		link := filepath.Join(dir, "link")
		dangling := filepath.Join(dir, "dangling")
		other := t.TempDir()
		target := filepath.Join(other, "target")
		if err := os.MkdirAll(filepath.Join(target, "child"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(missing, dangling); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(child, filepath.Join(other, "child")); err != nil {
			t.Fatal(err)
		}
		for name, value := range map[string]string{
			"terminal":                link,
			"trailing separators":     link + sep + sep,
			"trailing dot":            link + sep + ".",
			"dangling":                dangling,
			"redirect after cleaning": link + sep + "..",
			"same target via link":    link + sep + ".." + sep + "child" + sep,
			"same target via dot":     link + sep + ".." + sep + "child" + sep + ".",
		} {
			t.Run(name, func(t *testing.T) { refuse(t, value) })
		}
		accept(t, link+sep+"child", filepath.Join(link, "child"))
	})

	t.Run("inaccessible", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("requires POSIX permissions and an unprivileged user")
		}
		closed := filepath.Join(dir, "closed")
		inside := filepath.Join(closed, "child")
		if err := os.MkdirAll(inside, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Chmod(closed, 0o700); err != nil {
				t.Error(err)
			}
		})
		if err := os.Chmod(closed, 0); err != nil {
			t.Fatal(err)
		}
		t.Run("root", func(t *testing.T) { refuse(t, closed) })
		t.Run("ancestor", func(t *testing.T) { refuse(t, inside) })
	})

	t.Run("space exposed by cleaning", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("trailing spaces in directory names are platform-dependent")
		}
		spaced := dir + " "
		if err := os.Mkdir(spaced, 0o700); err != nil {
			t.Fatal(err)
		}
		refuse(t, spaced+sep+".")
	})
}

func TestChildEnvPassesOnlyAnAbsoluteDriveScanCommand(t *testing.T) {
	env, err := ChildEnv([]string{"OBSERP_DRIVE_SCAN_COMMAND=/opt/scanner/scan-file"}, "3100")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(env, "\n"), "OBSERP_DRIVE_SCAN_COMMAND=/opt/scanner/scan-file") {
		t.Fatalf("scan command was not copied: %s", strings.Join(env, "\n"))
	}
	unset, err := ChildEnv([]string{"OBSERP_DRIVE_SCAN_COMMAND="}, "3100")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(unset, "\n"), "OBSERP_DRIVE_SCAN_COMMAND") {
		t.Fatalf("empty scan command was copied: %s", strings.Join(unset, "\n"))
	}
	if _, err := ChildEnv([]string{"OBSERP_DRIVE_SCAN_COMMAND=scan-file --flag"}, "3100"); err == nil {
		t.Fatal("accepted a scan command that is not an absolute path")
	}
}

func TestChildEnvKeepsTheLoopbackUpdateHelper(t *testing.T) {
	token := strings.Repeat("ab", 32)
	data := t.TempDir()
	env, err := ChildEnv([]string{
		"OBSERP_UPDATE_URL=http://127.0.0.1:43123",
		"OBSERP_UPDATE_TOKEN=" + token,
		"OBSERP_DATA=" + data,
		"OBSERP_UPDATE_TOKEN=not-a-token",
	}, "3100")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(env, "\n")
	if !strings.Contains(text, "OBSERP_UPDATE_URL=http://127.0.0.1:43123") || !strings.Contains(text, "OBSERP_UPDATE_TOKEN="+token) {
		t.Fatalf("helper env: %s", text)
	}
	if !strings.Contains(text, "OBSERP_DATA="+data) || strings.Contains(text, "not-a-token") {
		t.Fatalf("data dir: %s", text)
	}
	if _, err := ChildEnv([]string{"OBSERP_UPDATE_URL=https://updates.example"}, "3100"); err == nil || strings.Contains(err.Error(), "updates.example") {
		t.Fatalf("remote helper: %v", err)
	}
}

func TestEnsureERPUsesBundledNode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture runtime is a shell script")
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "erp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "erp", "server.js"), []byte("// fixture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	nodePath := filepath.Join(root, exeName("node"))
	script := "#!/bin/sh\nexec python3 -c 'import os,socket,time; s=socket.socket(); s.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1); s.bind((\"127.0.0.1\", int(os.environ[\"PORT\"]))); s.listen(1); time.sleep(30)'\n"
	if err := os.WriteFile(nodePath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	layout, err := Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	raw := "http://127.0.0.1:" + strconv.Itoa(port)
	// The fixture starts python3; under a fully parallel `go test ./...` that start alone can take over 8 s. The wait ends as soon as the port listens.
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var kill func()
	err = EnsureERP(ctx, layout, raw, []string{"OPENROUTER_API_KEY=do-not-pass", "PATH=" + os.Getenv("PATH")}, func(cmd Command) (func() error, func(), error) {
		if cmd.Name != nodePath {
			t.Errorf("name = %s", cmd.Name)
		}
		if strings.Join(cmd.Args, " ") != filepath.Join(root, "erp", "server.js") {
			t.Errorf("args = %#v", cmd.Args)
		}
		for _, item := range cmd.Env {
			if strings.Contains(item, "OPENROUTER") || strings.Contains(item, "do-not-pass") {
				t.Errorf("leaked %s", item)
			}
			if strings.Contains(item, "pull") {
				t.Errorf("pull leaked into env: %s", item)
			}
		}
		wait, stop, startErr := defaultRunner(cmd)
		kill = stop
		return wait, stop, startErr
	})
	if kill != nil {
		kill()
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestPostgresBinDirFindsThePackagedClientsOnly(t *testing.T) {
	complete := t.TempDir()
	writeBundle(t, complete, true)
	if got, want := PostgresBinDir(complete), filepath.Join(complete, "postgres", "bin"); got != want {
		t.Fatalf("bin dir = %q, want %q", got, want)
	}
	if got := PostgresBinDir(t.TempDir()); got != "" {
		t.Fatalf("an empty directory has no packaged clients: %q", got)
	}
	if got := PostgresBinDir(""); got != "" {
		t.Fatalf("no bundle root: %q", got)
	}
}

func TestChildEnvPassesKBGraphToggleAndDropsEvalFlag(t *testing.T) {
	env, err := ChildEnv([]string{"OBSERP_KB_GRAPH=0", "OBSERP_KB_EVAL=1"}, "3100")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(env, "\n")
	if !strings.Contains(joined, "OBSERP_KB_GRAPH=0") {
		t.Fatalf("OBSERP_KB_GRAPH=0 missing from ChildEnv: %s", joined)
	}
	if strings.Contains(joined, "OBSERP_KB_EVAL") {
		t.Fatalf("OBSERP_KB_EVAL leaked through ChildEnv: %s", joined)
	}

	envOff, err := ChildEnv([]string{"OBSERP_KB_GRAPH=OFF"}, "3100")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(envOff, "\n"), "OBSERP_KB_GRAPH=off") {
		t.Fatalf("normalized OBSERP_KB_GRAPH=off missing: %v", envOff)
	}

	invalid, err := ChildEnv([]string{"OBSERP_KB_GRAPH=invalid"}, "3100")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(invalid, "\n"), "OBSERP_KB_GRAPH") {
		t.Fatalf("invalid OBSERP_KB_GRAPH value should be omitted: %v", invalid)
	}
}
