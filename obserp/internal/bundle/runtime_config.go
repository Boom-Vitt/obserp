package bundle

import (
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type persistedRuntime struct {
	PublicOrigin     string   `json:"publicOrigin"`
	OperatorUserIDs  []string `json:"operatorUserIds,omitempty"`
	OperatorOverride bool     `json:"operatorOverride,omitempty"`
	LocalModels      *bool    `json:"localModels,omitempty"`
	SurfaceMode      string   `json:"surfaceMode,omitempty"`
	Hospital         bool     `json:"hospital,omitempty"`
}

var ErrLocalModelsDisabled = errors.New("local models are disabled for this profile")

// ConfigureSurfaceMode changes only the selected profile between the default
// full ERP+AI surface ("full") and the standalone obserp AI harness surface ("harness").
func ConfigureSurfaceMode(data, value string) error {
	if LockedSurfaceMode != "" {
		return errors.New("this obserp Lite build is locked to the " + LockedSurfaceMode + " surface; configure-surface is for the full obserp app")
	}
	if value != "full" && value != "harness" {
		return errors.New("configure-surface requires full or harness")
	}
	cfg, err := readPersistedRuntime(data)
	if err != nil {
		return err
	}
	cfg.SurfaceMode = value
	return saveRuntimeConfig(data, cfg)
}

// CheckSurfaceMode validates OBSERP_SURFACE_MODE and returns "full" or "harness".
func CheckSurfaceMode() (string, error) {
	if LockedSurfaceMode != "" {
		return LockedSurfaceMode, nil
	}
	switch os.Getenv("OBSERP_SURFACE_MODE") {
	case "", "full":
		return "full", nil
	case "harness":
		return "harness", nil
	default:
		return "", errors.New("OBSERP_SURFACE_MODE must be full or harness")
	}
}

func applySurfaceModePolicy(cfg persistedRuntime) error {
	explicit := os.Getenv("OBSERP_SURFACE_MODE")
	mode, err := CheckSurfaceMode()
	if err != nil {
		return err
	}
	if explicit == "" && cfg.SurfaceMode == "harness" {
		mode = "harness"
	}
	return os.Setenv("OBSERP_SURFACE_MODE", mode)
}

// ConfigureHospital shows or hides the hospital module for the selected profile, taking effect after restart.
// It stays hidden until the owner asks for it.
func ConfigureHospital(data, value string) error {
	if value != "on" && value != "off" {
		return errors.New("configure-hospital requires on or off")
	}
	cfg, err := readPersistedRuntime(data)
	if err != nil {
		return err
	}
	cfg.Hospital = value == "on"
	return saveRuntimeConfig(data, cfg)
}

// CheckHospital validates an OBSERP_HOSPITAL value and reports whether the hospital module is on. Unset is off.
func CheckHospital(value string) (bool, error) {
	switch value {
	case "", "0":
		return false, nil
	case "1":
		return true, nil
	default:
		return false, errors.New("OBSERP_HOSPITAL must be 0 or 1")
	}
}

func applyHospitalPolicy(cfg persistedRuntime) error {
	explicit := os.Getenv("OBSERP_HOSPITAL")
	on, err := CheckHospital(explicit)
	if err != nil {
		return err
	}
	value := "0"
	if on || explicit == "" && cfg.Hospital {
		value = "1"
	}
	return os.Setenv("OBSERP_HOSPITAL", value)
}

// ConfigureLocalModels changes only the selected profile, taking effect after
// restart. Finder startup reads it without a shell or Launch Services setting.
func ConfigureLocalModels(data, value string) error {
	if value != "on" && value != "off" {
		return errors.New("configure-local-models requires on or off")
	}
	cfg, err := readPersistedRuntime(data)
	if err != nil {
		return err
	}
	enabled := value == "on"
	cfg.LocalModels = &enabled
	return saveRuntimeConfig(data, cfg)
}

// CheckLocalModels is shared by native model IO boundaries. Process entrypoints
// load the profile before accepting work; child processes inherit this value.
func CheckLocalModels() error {
	switch os.Getenv("OBSERP_LOCAL_MODELS") {
	case "", "1":
		return nil
	case "0":
		return ErrLocalModelsDisabled
	default:
		return errors.New("OBSERP_LOCAL_MODELS must be 0 or 1")
	}
}

func applyLocalModelPolicy(cfg persistedRuntime) error {
	if err := CheckLocalModels(); err != nil && !errors.Is(err, ErrLocalModelsDisabled) {
		return err
	}
	value := "1"
	if os.Getenv("OBSERP_LOCAL_MODELS") == "0" || cfg.LocalModels != nil && !*cfg.LocalModels {
		value = "0"
	}
	return os.Setenv("OBSERP_LOCAL_MODELS", value)
}

// ConfigurePublicOrigin persists only this reviewed setting. It neither enrolls
// a tunnel nor starts/rebinds a server. "off" removes the public front door.
func ConfigurePublicOrigin(data, value string) error {
	if value == "off" {
		value = ""
	}
	origin, err := PublicOrigin(value)
	if err != nil {
		return err
	}
	cfg, err := readPersistedRuntime(data)
	if err != nil {
		return err
	}
	cfg.PublicOrigin = origin
	return saveRuntimeConfig(data, cfg)
}

// ConfigureTailnetOrigin discovers the private Serve origin that fronts this
// exact ERP and persists it as the reviewed public origin. It never enables
// Funnel, never runs `tailscale serve` and never changes tailnet state.
func ConfigureTailnetOrigin(data string) (string, error) {
	return envTailscaleCLI().ConfigureTailnetOrigin(data)
}

// ConfigureTailnetOrigin is the package ConfigureTailnetOrigin with this CLI setting.
func (c TailscaleCLI) ConfigureTailnetOrigin(data string) (string, error) {
	cfg, err := readPersistedRuntime(data)
	if err != nil {
		return "", err
	}
	// The ERP child process publishes its own loopback origin. Fall back to the
	// derived default so the CLI works when it is invoked outside that child.
	backend := os.Getenv("OBSERP_BACKEND_ORIGIN")
	if backend == "" {
		backend = os.Getenv("OBSERP_LOCAL_ORIGIN")
	}
	if backend == "" {
		backend = os.Getenv("OBSERP_ERP_URL")
	}
	if backend == "" {
		var err error
		backend, err = PreferredERPOrigin(data)
		if err != nil {
			return "", err
		}
	}
	local, err := ValidateConfig(backend)
	if err != nil {
		return "", err
	}
	// The native ERP listener stays numeric loopback even when the browser uses localhost.
	origin, err := c.TailnetOrigin("http://127.0.0.1:" + mustERPPort(local.ERPOrigin))
	if err != nil {
		return "", err
	}
	cfg.PublicOrigin = origin
	if err := saveRuntimeConfig(data, cfg); err != nil {
		return "", err
	}
	return origin, nil
}

// ConfigureOperators is an OS-owner action, never an ERP/browser setting.
func ConfigureOperators(data string, ids []string) error {
	values, err := canonicalOperators(ids)
	if err != nil {
		return err
	}
	cfg, err := readPersistedRuntime(data)
	if err != nil {
		return err
	}
	cfg.OperatorUserIDs = values
	cfg.OperatorOverride = true
	return saveRuntimeConfig(data, cfg)
}

func saveRuntimeConfig(data string, cfg persistedRuntime) error {
	if !filepath.IsAbs(data) {
		return errors.New("native data directory must be absolute")
	}
	parent := secretsDir(data)
	if err := privateDirectory(parent); err != nil {
		return err
	}
	body, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return replacePrivateFile(parent, "runtime.json", append(body, '\n'))
}

func replacePrivateFile(parent, filename string, body []byte) error {
	file, err := os.CreateTemp(parent, ".obserp-runtime-*")
	if err != nil {
		return err
	}
	name := file.Name()
	defer os.Remove(name)
	if err = hardenCreated(name); err != nil {
		_ = file.Close()
		return err
	}
	if err = file.Chmod(0o600); err == nil {
		_, err = file.Write(body)
	}
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(name, filepath.Join(parent, filename))
}

// LoadRuntimeConfig is called before either GUI or CLI startup so Launch
// Services does not need shell environment inheritance. An explicit env value
// takes precedence; all values pass the same strict origin validation.
func LoadRuntimeConfig() error {
	explicitOrigin := os.Getenv("OBSERP_PUBLIC_ORIGIN")
	if _, err := PublicOrigin(explicitOrigin); err != nil {
		return err
	}
	data, err := DataDir()
	if err != nil {
		return err
	}
	cfg, err := readPersistedRuntime(data)
	if err != nil {
		return err
	}
	// Operator authority is never inherited from shell/Launch Services env.
	if err := applyLocalModelPolicy(cfg); err != nil {
		return err
	}
	if err := applySurfaceModePolicy(cfg); err != nil {
		return err
	}
	if err := applyHospitalPolicy(cfg); err != nil {
		return err
	}
	if err := os.Unsetenv("OBSERP_OPERATOR_USER_IDS"); err != nil {
		return err
	}
	if explicitOrigin == "" {
		return os.Setenv("OBSERP_PUBLIC_ORIGIN", cfg.PublicOrigin)
	}
	return nil
}

func readPersistedRuntime(data string) (persistedRuntime, error) {
	var cfg persistedRuntime
	if !filepath.IsAbs(data) {
		return cfg, errors.New("native data directory must be absolute")
	}
	if _, err := os.Lstat(secretsDir(data)); os.IsNotExist(err) {
		return cfg, nil
	} else if err != nil {
		return cfg, err
	}
	if err := privateDirectory(secretsDir(data)); err != nil {
		return cfg, err
	}
	body, err := privateRead(filepath.Join(secretsDir(data), "runtime.json"))
	if os.IsNotExist(err) {
		return cfg, nil
	}
	if err != nil {
		return cfg, errors.New("private native runtime configuration could not be read")
	}
	if json.Unmarshal(body, &cfg) != nil {
		return persistedRuntime{}, errors.New("invalid native runtime configuration")
	}
	cfg.PublicOrigin, err = PublicOrigin(cfg.PublicOrigin)
	if err != nil {
		return persistedRuntime{}, err
	}
	cfg.OperatorUserIDs, err = canonicalOperators(cfg.OperatorUserIDs)
	if err != nil {
		return persistedRuntime{}, err
	}
	if cfg.SurfaceMode != "" && cfg.SurfaceMode != "full" && cfg.SurfaceMode != "harness" {
		return persistedRuntime{}, errors.New("invalid native runtime configuration")
	}
	return cfg, nil
}

func canonicalOperators(ids []string) ([]string, error) {
	if len(ids) > 16 {
		return nil, errors.New("configure at most 16 native operator user UUIDs")
	}
	values := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, raw := range ids {
		id, err := uuid.Parse(raw)
		if err != nil || len(raw) != 36 || id == uuid.Nil {
			return nil, errors.New("native operators must be explicit nonzero user UUIDs")
		}
		value := id.String()
		if !seen[value] {
			values = append(values, value)
			seen[value] = true
		}
	}
	sort.Strings(values)
	return values, nil
}

func nativeOperatorIDs(data string) (string, error) {
	if data == "" {
		return "", nil
	}
	cfg, err := readPersistedRuntime(data)
	if err != nil {
		return "", err
	}
	return strings.Join(cfg.OperatorUserIDs, ","), nil
}
