// Package bundle starts a portable local stack from application resources or
// files beside the desktop binary. It does not download Node, Postgres, or model weights, and it does not
// call Docker. A missing optional file is skipped. A cloud credential is not passed to the child.
package bundle

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Boom-Vitt/obserp/internal/launch"
	"github.com/Boom-Vitt/obserp/internal/policy"
)

const (
	// LocalModel is the default text model id the ERP screens ask for.
	LocalModel = "qwen3.5:9b-q4_k_m"
	// OCRModel is the separate vision model document OCR uses. It must stay in step with configuredOcrModel in lib/ocr/server.ts:
	// the chat model is text-only in the catalog, so passing it as OCR_MODEL makes every OCR request fail.
	OCRModel = "qwen3.5:4b"
)

// DefaultRoot locates signed macOS application resources, or a portable sibling
// bundle for executables outside a conventional macOS application.
func DefaultRoot(executable string) string {
	dir := filepath.Dir(executable)
	contents := filepath.Dir(dir)
	if runtime.GOOS == "darwin" && filepath.Base(dir) == "MacOS" &&
		filepath.Base(contents) == "Contents" &&
		strings.HasSuffix(filepath.Base(filepath.Dir(contents)), ".app") {
		return filepath.Join(contents, "Resources", "bundle")
	}
	return filepath.Join(dir, "bundle")
}

// ErrIncomplete means the bundle has no portable Node and ERP server.
var ErrIncomplete = errors.New("portable bundle is incomplete")

// Command is a local process with an explicit environment.
type Command struct {
	Name string
	Args []string
	Dir  string
	Env  []string
}

// Layout is the portable tree. Either Obserpd (slim bundle) or Node+Server
// (legacy bundle) is present. Postgres, Auth, and PostgREST may be empty.
type Layout struct {
	Root      string
	Obserpd   string
	Node      string
	Server    string
	Postgres  string
	Auth      string
	PostgREST string
}

// Valid reports whether root contains either the slim obserpd kernel binary or
// the portable Node binary and ERP server.
func Valid(root string) bool {
	layout, err := Discover(root)
	return err == nil && (layout.Obserpd != "" || (layout.Node != "" && layout.Server != ""))
}

func statRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// Discover reads the portable tree. Either obserpd (slim bundle) or Node and server.js
// (legacy bundle) are required. Postgres is recorded only when its files exist.
func Discover(root string) (Layout, error) {
	if strings.TrimSpace(root) == "" {
		return Layout{}, ErrIncomplete
	}
	var err error
	root, err = filepath.Abs(root)
	if err != nil {
		return Layout{}, ErrIncomplete
	}
	layout := Layout{Root: root}
	obserpd := filepath.Join(root, exeName("obserpd"))
	node := filepath.Join(root, exeName("node"))
	server := filepath.Join(root, "erp", "server.js")

	hasSlim := statRegularFile(obserpd)
	hasLegacy := statRegularFile(node) && statRegularFile(server)
	if !hasSlim && !hasLegacy {
		return Layout{}, ErrIncomplete
	}
	if hasSlim {
		layout.Obserpd = obserpd
	}
	if hasLegacy {
		layout.Node = node
		layout.Server = server
	}
	postgres := filepath.Join(root, "postgres", "bin", exeName("postgres"))
	if _, err := os.Stat(postgres); err == nil {
		layout.Postgres = postgres
	}
	auth := filepath.Join(root, "auth", exeName("auth"))
	if _, err := os.Stat(auth); err == nil {
		layout.Auth = auth
	}
	postgrest := filepath.Join(root, "postgrest", exeName("postgrest"))
	if _, err := os.Stat(postgrest); err == nil {
		layout.PostgREST = postgrest
	}
	return layout, nil
}

// jwtSecretShape accepts a signing secret the app can use as an HS256 key: at least 32 printable characters, no spaces.
func jwtSecretShape(value string) bool {
	if len(value) < 32 || len(value) > 512 {
		return false
	}
	for _, r := range value {
		if r < '!' || r > '~' {
			return false
		}
	}
	return true
}

// hexToken is a 32-byte credential this launcher generated: 64 lowercase hex characters.
func hexToken(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, r := range value {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

func absDataDir(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || strings.ContainsAny(value, "\r\n\x00") {
		return false
	}
	return filepath.IsAbs(value)
}

func exeName(base string) string {
	if runtime.GOOS == "windows" {
		return base + ".exe"
	}
	return base
}

// ERPCommand runs the bundled slim obserpd binary or Node on server.js. The name
// is the bundled binary, not a PATH lookup. Postgres is not started.
func ERPCommand(layout Layout, rawURL string, parent []string) (Command, error) {
	if err := policy.AllowEndpoint(rawURL); err != nil {
		return Command{}, err
	}
	if layout.Obserpd == "" && (layout.Node == "" || layout.Server == "") {
		return Command{}, ErrIncomplete
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Port() == "" {
		return Command{}, errors.New("erp url needs a port")
	}
	env, err := ChildEnv(parent, u.Port())
	if err != nil {
		return Command{}, err
	}
	cfg, err := ValidateConfig(rawURL)
	if err != nil {
		return Command{}, err
	}
	if executable, err := os.Executable(); err == nil {
		env = append(env, "OBSERP_HARDWARE_PROBE="+executable)
	}
	backend := "http://127.0.0.1:" + u.Port()
	env = append(env, "OBSERP_ERP_URL="+cfg.ERPOrigin, "OBSERP_LOCAL_ORIGIN="+cfg.ERPOrigin, "OBSERP_BACKEND_ORIGIN="+backend, "NEXT_PUBLIC_APP_URL="+cfg.AppOrigin())
	if layout.Obserpd != "" {
		return Command{
			Name: layout.Obserpd,
			Args: []string{"-listen", net.JoinHostPort("127.0.0.1", u.Port())},
			Dir:  filepath.Dir(layout.Obserpd),
			Env:  env,
		}, nil
	}
	for _, item := range env {
		if item != "OBSERP_NATIVE=1" {
			continue
		}
		public, _ := url.Parse(cfg.PublicOrigin)
		if !slices.Contains(env, "OBSERP_AUTH_TRUST_PROXY=loopback") && tsHostRe.MatchString(public.Hostname()) {
			// Only the running private Serve mapping for THIS backend grants trust.
			if origin, err := TailnetOrigin(backend); err == nil && origin == cfg.PublicOrigin {
				env = append(env, "OBSERP_AUTH_TRUST_PROXY=loopback")
			}
		}
		token, err := nativeAuthToken()
		if err != nil {
			return Command{}, errors.New("native Auth proxy identity unavailable")
		}
		// Fixed bundled preload; arbitrary parent NODE_OPTIONS is never inherited.
		env = append(env, "OBSERP_AUTH_PROXY_TOKEN="+token,
			"NODE_OPTIONS=--require="+strconv.Quote(filepath.ToSlash(filepath.Join(filepath.Dir(layout.Server), "packaging", "native-auth-ingress.cjs"))))
	}
	return Command{
		Name: layout.Node,
		Args: []string{layout.Server},
		Dir:  filepath.Dir(layout.Server),
		Env:  env,
	}, nil
}

// ChildEnv keeps the process paths, local Supabase values, and a loopback
// model server origin. Cloud model keys are dropped. A non-loopback Supabase,
// n8n, or model server value is an error that does not include the value. The operator's
// mail transport and Apple push settings, the per-install CRON_SECRET and an
// optional HTTPS update feed pass only after validation (see delivery.go).
func ChildEnv(parent []string, port string) ([]string, error) {
	port = strings.TrimSpace(port)
	if port == "" {
		return nil, errors.New("port required")
	}
	drop := map[string]bool{
		"OPENROUTER_API_KEY": true,
		"OPENROUTER_MODEL":   true,
		"OPENAI_API_KEY":     true,
		"ANTHROPIC_API_KEY":  true,
	}
	keep := map[string]bool{
		"PATH": true, "HOME": true, "TMPDIR": true, "LANG": true,
		"SystemRoot": true, "USERPROFILE": true, "APPDATA": true, "LOCALAPPDATA": true,
		"NEXT_PUBLIC_SUPABASE_ANON_KEY": true,
		"SUPABASE_SERVICE_ROLE_KEY":     true,
		"OBSERP_INBOX_KEY":              true,
		"OBSERP_INBOX_WORKER_TOKEN":     true,
	}
	vals := map[string]string{}
	google := map[string]bool{}
	var dataFactoryHomes []string
	var pgData, prodPGData, devPGData string
	for _, item := range parent {
		key, value, ok := strings.Cut(item, "=")
		if !ok || drop[key] {
			continue
		}
		if isDeliverySetting(key) {
			setting, ok, err := deliverySetting(key, value)
			if err != nil {
				return nil, err
			}
			if ok {
				vals[key] = setting
			}
			continue
		}
		switch key {
		case "CRON_SECRET":
			// Only the per-install credential StartStack generates; any other shape is dropped.
			if hexToken(value) {
				vals[key] = value
			}
		case "SUPABASE_JWT_SECRET":
			// The install's own signing secret, set by withLocalKeys from jwt.secret so the app can verify Auth's HS256
			// access tokens itself. Server-only and never echoed; a value of any other shape is dropped.
			if jwtSecretShape(value) {
				vals[key] = value
			}
		case "OBSERP_UPDATE_FEED_URL":
			feed, err := UpdateFeedURL(value)
			if err != nil {
				return nil, err
			}
			if feed != "" {
				vals[key] = feed
			}
		case "OBSERP_GOOGLE_CLIENT_ID", "OBSERP_GOOGLE_CLIENT_SECRET":
			// The app only learns that Google sign-in is configured, never the client secret.
			google[key] = strings.TrimSpace(value) != ""
		case "OBSERP_AUTH_TRUST_PROXY":
			if value != "" && value != "loopback" {
				return nil, errors.New("OBSERP_AUTH_TRUST_PROXY must be loopback or unset")
			}
			vals[key] = value
		case "OBSERP_INBOX_PUBLIC_URL":
			if strings.TrimSpace(value) == "" {
				continue
			}
			u, err := url.Parse(value)
			if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
				return nil, errors.New("inbox public URL must be an HTTPS origin")
			}
			vals[key] = strings.TrimRight(value, "/")
		case "NEXT_PUBLIC_SUPABASE_URL", "N8N_OUTBOUND_URL", "OBSERP_ERP_URL":
			if err := policy.AllowEndpoint(value); err != nil {
				return nil, fmt.Errorf("%s: %w", key, policy.ErrNotLocal)
			}
			if strings.TrimSpace(value) != "" {
				vals[key] = value
			}
		case "AI_BASE_URL":
			if strings.TrimSpace(value) != "" {
				origin, err := modelOrigin(value, "")
				if err != nil {
					return nil, err
				}
				vals[key] = origin.String()
			}
		case "AI_PROVIDER":
			value = strings.TrimSpace(value)
			if value != "" && value != "llamacpp" && value != "vllm" && value != "omlx" {
				return nil, errors.New("AI_PROVIDER must be llamacpp, vllm or omlx")
			}
			vals[key] = value
		case "AI_MODEL":
			value = strings.TrimSpace(value)
			if value != "" && (!inferenceModelID.MatchString(value) || strings.Contains(value, "..")) {
				return nil, errors.New("AI_MODEL must be a served model identifier")
			}
			vals[key] = value
		case "OBSERP_NATIVE":
			if value == "1" {
				vals[key] = value
			}
		case "OBSERP_LOCAL_MODELS":
			if value != "0" && value != "1" {
				return nil, errors.New("OBSERP_LOCAL_MODELS must be 0 or 1")
			}
			vals[key] = value
		case "OBSERP_SURFACE_MODE":
			if value != "" && value != "full" && value != "harness" {
				return nil, errors.New("OBSERP_SURFACE_MODE must be full or harness")
			}
			if value != "" {
				vals[key] = value
			}
		case "OBSERP_HOSPITAL":
			if _, err := CheckHospital(value); err != nil {
				return nil, err
			}
			if value != "" {
				vals[key] = value
			}
		case "DATA_FACTORY_HOME":
			dataFactoryHomes = append(dataFactoryHomes, value)
		case "OBSERP_FILES_ROOT":
			if !absDataDir(value) {
				return nil, errors.New("native files root must be absolute")
			}
			vals[key] = value
		case "OCR_MODEL":
			if strings.TrimSpace(value) != "" {
				vals[key] = strings.TrimSpace(value)
			}
		case "OBSERP_ASR_MODEL":
			// Match datafactory.staffDecoder. The daemon still verifies local trust and weights.
			switch value {
			case "":
				continue
			case "paxalabs/paxa-poopeyasr-50m-4bit-mlx", "nectec/Pathumma-stt-th-fastconformer-rnnt-large":
				vals[key] = value
			default:
				return nil, errors.New("unsupported local speech model")
			}
		case "OBSERP_UPDATE_URL":
			if strings.Contains(value, "@") || strings.ContainsAny(value, "\r\n") {
				return nil, fmt.Errorf("%s: %w", key, policy.ErrNotLocal)
			}
			if err := policy.AllowEndpoint(value); err != nil {
				return nil, fmt.Errorf("%s: %w", key, policy.ErrNotLocal)
			}
			if strings.TrimSpace(value) != "" {
				vals[key] = strings.TrimSpace(value)
			}
		case "OBSERP_UPDATE_TOKEN":
			if hexToken(value) {
				vals[key] = value
			}
		case "OBSERP_PROD_DATA":
			prodPGData = value
		case "OBSERP_DEV_DATA":
			devPGData = value
		case "OBSERP_DATA", "OBSERP_BUNDLE":
			// A blank duplicate leaves the previous child value in vals.
			if key == "OBSERP_DATA" && strings.TrimSpace(value) != "" {
				pgData = value
			}
			if absDataDir(value) {
				vals[key] = strings.TrimSpace(value)
			}
		case "LOCAL_TOTP_ENROLL":
			if value == "1" {
				vals[key] = "1"
			}
		case "OBSERP_KB_GRAPH":
			norm := strings.ToLower(strings.TrimSpace(value))
			switch norm {
			case "0", "1", "off", "on", "false", "true":
				vals[key] = norm
			}
		case "OBSERP_DRIVE_SCAN_COMMAND":
			// The drive's virus-scan hook: one program on this machine, named by absolute path.
			if strings.TrimSpace(value) == "" {
				continue
			}
			if !absDataDir(value) {
				return nil, errors.New("drive scan command must be an absolute path")
			}
			vals[key] = strings.TrimSpace(value)
		default:
			if keep[key] && value != "" {
				vals[key] = value
			}
		}
	}
	// Keep explicit selection in the child environment. An unset override
	// lets the daemon select the same dedicated default as the CLI.
	home := vals["HOME"]
	if runtime.GOOS == "windows" {
		home = vals["USERPROFILE"]
	}
	for _, explicit := range dataFactoryHomes {
		dir, err := resolveDataFactoryHome(home, explicit, true, pgData, prodPGData, devPGData)
		if err != nil {
			return nil, err
		}
		if dir != "" {
			vals["DATA_FACTORY_HOME"] = dir
		}
	}
	// The launcher may know about inactive profiles that it does not forward
	// to the child. Include them when checking an implicit selection.
	if vals["DATA_FACTORY_HOME"] == "" && (strings.TrimSpace(prodPGData) != "" || strings.TrimSpace(devPGData) != "") {
		if _, err := ResolveDataFactoryHome(home, "", pgData, prodPGData, devPGData); err != nil {
			return nil, err
		}
	}
	cfg, err := ValidateConfig("http://127.0.0.1:" + port)
	if err != nil {
		return nil, err
	}
	vals["OCR_MODEL"] = ocrModelOrDefault(vals["OCR_MODEL"])
	if google["OBSERP_GOOGLE_CLIENT_ID"] && google["OBSERP_GOOGLE_CLIENT_SECRET"] {
		vals["OBSERP_GOOGLE_SIGN_IN"] = "1"
	}
	vals["NEXT_TELEMETRY_DISABLED"] = "1"
	vals["OBSERP_PG_PORT"] = cfg.PGPort
	vals["OBSERP_API_PORT"] = cfg.APIPort
	vals["OBSERP_AUTH_PORT"] = cfg.AuthPort
	vals["OBSERP_LOCAL_AUTH_PORT"] = cfg.LocalAuthPort
	vals["OBSERP_REST_PORT"] = cfg.RESTPort
	if cfg.PublicOrigin != "" {
		vals["OBSERP_PUBLIC_ORIGIN"] = cfg.PublicOrigin
	}
	vals["OBSERP_ALLOW_SIGNUP"] = "0"
	if cfg.SignupAllowed() {
		vals["OBSERP_ALLOW_SIGNUP"] = "1"
	}
	if vals["OBSERP_NATIVE"] == "1" {
		data := vals["OBSERP_DATA"]
		operators, err := nativeOperatorIDs(data)
		if err != nil {
			return nil, err
		}
		if data != "" {
			persisted, err := readPersistedRuntime(data)
			if err != nil {
				return nil, err
			}
			if operators != "" || persisted.OperatorOverride {
				vals["OBSERP_OPERATOR_USER_IDS"] = operators
			}
			if persisted.LocalModels != nil && !*persisted.LocalModels {
				vals["OBSERP_LOCAL_MODELS"] = "0"
			}
			if vals["OBSERP_SURFACE_MODE"] == "" && persisted.SurfaceMode == "harness" {
				vals["OBSERP_SURFACE_MODE"] = "harness"
			}
			if vals["OBSERP_HOSPITAL"] == "" && persisted.Hospital {
				vals["OBSERP_HOSPITAL"] = "1"
			}
		}
	}
	if LockedSurfaceMode != "" {
		vals["OBSERP_SURFACE_MODE"] = LockedSurfaceMode
	}
	vals["NEXT_PUBLIC_APP_URL"] = cfg.AppOrigin()
	vals["OBSERP_LOCAL_ORIGIN"] = cfg.ERPOrigin
	vals["HOST"] = "127.0.0.1"
	vals["HOSTNAME"] = "127.0.0.1"
	vals["PORT"] = port
	vals["NODE_ENV"] = "production"
	keys := make([]string, 0, len(vals))
	for key := range vals {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	env := make([]string, 0, len(keys))
	for _, key := range keys {
		env = append(env, key+"="+vals[key])
	}
	return env, nil
}

func ocrModelOrDefault(value string) string {
	if strings.TrimSpace(value) == "" {
		return OCRModel
	}
	return strings.TrimSpace(value)
}

// PostgresBinDir is the directory of the bundle's own psql, pg_dump and pg_restore, or "" when root holds no
// complete bundle. The operator CLI uses it so `obserp-cli backup` works from the packaged app without PATH setup.
func PostgresBinDir(root string) string {
	layout, err := Discover(root)
	if err != nil || layout.Postgres == "" {
		return ""
	}
	return filepath.Dir(layout.Postgres)
}

// Runner starts a command. The wait function blocks until the process exits.
type Runner func(Command) (wait func() error, kill func(), err error)

// allowedBundleCommand limits the process to the bundled obserpd/node server or
// local inference helpers. Anything else never reaches exec.
func allowedBundleCommand(cmd Command) error {
	if !filepath.IsAbs(cmd.Name) || strings.ContainsAny(cmd.Name, "\x00\r\n") {
		return errors.New("refusing bundle command")
	}
	base := strings.ToLower(filepath.Base(cmd.Name))
	switch base {
	case "obserpd", "obserpd.exe":
		if len(cmd.Args) != 2 || cmd.Args[0] != "-listen" || strings.ContainsAny(cmd.Args[1], "\x00\r\n \t") {
			return errors.New("refusing bundle command")
		}
		host, portStr, splitErr := net.SplitHostPort(cmd.Args[1])
		if splitErr != nil {
			return errors.New("refusing bundle command")
		}
		if host != "127.0.0.1" && host != "::1" && !strings.EqualFold(host, "localhost") {
			return errors.New("refusing bundle command")
		}
		port, err := strconv.Atoi(portStr)
		if err != nil || port < 1 || port > 65535 || strconv.Itoa(port) != portStr {
			return errors.New("refusing bundle command")
		}
	case "node", "node.exe":
		if len(cmd.Args) != 1 || filepath.Base(cmd.Args[0]) != "server.js" || strings.Contains(cmd.Args[0], "..") || strings.ContainsAny(cmd.Args[0], "\x00\r\n") {
			return errors.New("refusing bundle command")
		}
	case "llama-server", "llama-server.exe":
		if len(cmd.Args) != 27 || cmd.Args[0] != "--model" || !filepath.IsAbs(cmd.Args[1]) || strings.ContainsAny(cmd.Args[1], "\x00\r\n") || !strings.EqualFold(filepath.Ext(cmd.Args[1]), ".gguf") || cmd.Args[2] != "--alias" || !inferenceModelID.MatchString(cmd.Args[3]) || strings.Contains(cmd.Args[3], "..") || cmd.Args[4] != "--host" || cmd.Args[5] != "127.0.0.1" || cmd.Args[6] != "--port" {
			return errors.New("refusing bundle command")
		}
		port, err := strconv.Atoi(cmd.Args[7])
		if err != nil || port < 1 || port > 65535 || strconv.Itoa(port) != cmd.Args[7] || cmd.Args[8] != "--ctx-size" {
			return errors.New("refusing bundle command")
		}
		switch cmd.Args[9] {
		case "8192", "16384", "32768":
		default:
			return errors.New("refusing bundle command")
		}
		if strings.Join(cmd.Args[10:], " ") != "--flash-attn on -ctk q8_0 -ctv q8_0 --fit on --cache-prompt --cache-reuse 256 --parallel 1 --no-context-shift --offline --no-webui --log-disable" {
			return errors.New("refusing bundle command")
		}
	case "whisper-cli", "whisper-cli.exe":
		if len(cmd.Args) != 6 || cmd.Args[0] != "-m" || !filepath.IsAbs(cmd.Args[1]) || strings.Contains(cmd.Args[1], "..") || strings.ContainsAny(cmd.Args[1], "\x00\r\n") || cmd.Args[2] != "-f" || !filepath.IsAbs(cmd.Args[3]) || strings.Contains(cmd.Args[3], "..") || strings.ContainsAny(cmd.Args[3], "\x00\r\n") || cmd.Args[4] != "-nt" || cmd.Args[5] != "-oj" {
			return errors.New("refusing bundle command")
		}
	case "sherpa-onnx", "sherpa-onnx.exe":
		if len(cmd.Args) != 3 ||
			!validAbsFlagPath(cmd.Args[0], "--vits-model=", ".onnx") ||
			!validAbsFlagPath(cmd.Args[1], "--vits-tokens=", ".txt") ||
			!validAbsFlagPath(cmd.Args[2], "--output-filename=", ".wav") {
			return errors.New("refusing bundle command")
		}
	default:
		return errors.New("refusing bundle command")
	}
	info, err := os.Stat(cmd.Name)
	if err != nil || info.IsDir() {
		return errors.New("refusing bundle command")
	}
	return nil
}

func validAbsFlagPath(arg, prefix, ext string) bool {
	val, ok := strings.CutPrefix(arg, prefix)
	if !ok || val == "" || !filepath.IsAbs(val) || strings.Contains(val, "..") || strings.ContainsAny(val, "\x00\r\n") {
		return false
	}
	return strings.EqualFold(filepath.Ext(val), ext)
}

func defaultRunner(cmd Command) (func() error, func(), error) {
	running.Lock()
	stopped := running.stopped
	running.Unlock()
	if stopped {
		return nil, nil, errStackStopped
	}
	return runOwnedCommand(cmd, currentStack())
}

func runOwnedCommand(cmd Command, life *stackLifecycle) (func() error, func(), error) {
	if err := life.checkOpen(); err != nil {
		return nil, nil, err
	}
	if err := allowedBundleCommand(cmd); err != nil {
		return nil, nil, err
	}
	running.Lock()
	pidDir, recordNode := erpPIDDir, recordERP
	running.Unlock()
	// #nosec G204 -- allowedBundleCommand restricts executable names, absolute paths and fixed arguments.
	proc := exec.Command(cmd.Name, cmd.Args...)
	base := strings.TrimSuffix(strings.ToLower(filepath.Base(cmd.Name)), ".exe")
	isModel := base == "llama-server"
	if isModel {
		if err := CheckLocalModels(); err != nil {
			return nil, nil, err
		}
		prepareModelProcess(proc)
	}
	if cmd.Dir != "" {
		proc.Dir = cmd.Dir
	}
	proc.Env = cmd.Env
	if !strings.HasPrefix(strings.ToLower(filepath.Base(cmd.Name)), "llama-server") {
		proc.Stdout = os.Stdout
		proc.Stderr = os.Stderr
	}
	if err := proc.Start(); err != nil {
		return nil, nil, err
	}
	wait, kill := proc.Wait, func() { _ = proc.Process.Kill() }
	if isModel {
		wait, kill = modelProcessLifecycle(proc)
	}
	wait = sync.OnceValue(wait)
	if err := life.add(func() { kill(); _ = wait() }); err != nil {
		return nil, nil, err
	}
	if recordNode && pidDir != "" && proc.Process != nil && (base == "node" || base == "obserpd") {
		if err := writePID(pidDir, proc.Process.Pid); err != nil {
			kill()
			_ = wait()
			return nil, nil, err
		}
	}
	if pidDir != "" && proc.Process != nil && isModel {
		if err := writeProcessRecord(pidDir, base+".pid", proc.Process.Pid); err != nil {
			kill()
			_ = wait()
			return nil, nil, err
		}
	}
	return wait, kill, nil
}

// EnsureERP starts the bundled server when the ERP port is closed.
// It does not start Postgres and it does not pull a model.
func EnsureERP(ctx context.Context, layout Layout, rawURL string, parent []string, run Runner) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	up, err := launch.Listening(rawURL)
	if err != nil {
		return err
	}
	if up {
		return launch.Busy(rawURL)
	}
	cmd, err := ERPCommand(layout, rawURL, parent)
	if err != nil {
		return err
	}
	if run == nil {
		run = func(cmd Command) (func() error, func(), error) { return runOwnedCommand(cmd, stackFromContext(ctx)) }
	}
	wait, _, err := run(cmd)
	if err != nil {
		return err
	}
	exited := make(chan error, 1)
	go func() {
		exited <- wait()
		if life := stackFromContext(ctx); life != nil {
			close(life.erpExited)
		}
	}()
	return launch.WaitUntil(ctx, 50*time.Millisecond, func() bool {
		if layout.Obserpd != "" || stackFromContext(ctx) != nil {
			// Installed children may bind before finishing initialization.
			ok, _ := launch.Ready(ctx, rawURL)
			return ok
		}
		ok, _ := launch.Listening(rawURL)
		return ok
	}, exited)
}
