package bundle

import (
	_ "embed"
	"encoding/json"
	"errors"

	"strings"
	"time"
)

//go:embed model_catalog.json
var modelCatalogJSON []byte

type catalogModel struct {
	ID              string        `json:"id"`
	Role            string        `json:"role"`
	EstRuntimeMemGB float64       `json:"estRuntimeMemGB"`
	FileSizeBytes   int64         `json:"fileSizeBytes"`
	Platforms       []string      `json:"platforms"`
	Arches          []string      `json:"arches"`
	OptIn           bool          `json:"optIn"`
	Context         int           `json:"context"`
	Quant           string        `json:"quant"`
	MinRamTierGB    int           `json:"minRamTierGB,omitempty"`
	ThinkingEffort  string        `json:"thinkingEffort,omitempty"`
	MeasuredRuns    []MeasuredRun `json:"measuredRuns,omitempty"`
}

func validMeasuredRun(run MeasuredRun, model catalogModel) bool {
	_, err := time.Parse("2006-01-02", run.Date)
	return err == nil && run.OS != "" && strings.TrimSpace(run.Chip) != "" && strings.TrimSpace(run.Runtime) != "" &&
		len(run.Chip) <= 80 && len(run.Runtime) <= 80 &&
		run.Context == model.Context && run.Quant == model.Quant &&
		run.PeakMemoryGB > 0 && run.PeakMemoryGB <= 4096 && run.TokensPerSec > 0 && run.TokensPerSec <= 100000
}

type modelCatalog struct {
	Version int            `json:"version"`
	Models  []catalogModel `json:"models"`
}

func parseCatalog(data []byte) (modelCatalog, error) {
	var file modelCatalog
	if err := json.Unmarshal(data, &file); err != nil {
		return file, err
	}
	if (file.Version != 1 && file.Version != 2) || len(file.Models) == 0 {
		return file, errors.New("unsupported or empty model catalog")
	}
	seen := map[string]bool{}
	for _, model := range file.Models {
		if !safeModelID(model.ID) || seen[model.ID] || model.EstRuntimeMemGB < 0 || model.FileSizeBytes <= 0 || model.Role == "" || len(model.Platforms) == 0 || len(model.Arches) == 0 {
			return file, errors.New("invalid model catalog entry")
		}
		seen[model.ID] = true
		for _, run := range model.MeasuredRuns {
			if !validMeasuredRun(run, model) {
				return file, errors.New("invalid measured run in model catalog")
			}
		}
	}
	return file, nil
}
func loadCatalog() modelCatalog {
	file, err := parseCatalog(modelCatalogJSON)
	if err != nil {
		panic(err)
	}
	return file
}

func safeModelID(id string) bool {
	if id == "" || len(id) > 80 || strings.Contains(id, "..") || strings.HasPrefix(id, "/") {
		return false
	}
	if strings.ContainsAny(id, "\\ \t\r\n\x00") {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '_', r == ':', r == '/', r == '-':
		default:
			return false
		}
	}
	return true
}

func findModel(id string) (catalogModel, bool) {
	if !safeModelID(id) {
		return catalogModel{}, false
	}
	for _, model := range loadCatalog().Models {
		if model.ID == id {
			return model, true
		}
	}
	return catalogModel{}, false
}

// KnownModel reports whether id is one of the bundled catalog names.
func KnownModel(id string) bool {
	_, ok := findModel(id)
	return ok
}

func RequiresModelOptIn(id string) bool {
	for _, model := range loadCatalog().Models {
		if strings.EqualFold(model.ID, id) {
			return model.OptIn
		}
	}
	return false
}

// PullAllowed reports whether this operating system may download id.
// goos uses Go names (windows, not win32). goarch uses Go names (amd64, not x64).
func PullAllowed(id, goos, goarch string) bool {
	model, ok := findModel(id)
	if !ok {
		return false
	}
	if !contains(model.Platforms, goos) {
		return false
	}
	if len(model.Arches) == 0 {
		return false
	}
	if model.Arches[0] == "any" {
		return true
	}
	return contains(model.Arches, goarch)
}

func contains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

// CatalogIDs is the allowlist order from model_catalog.json.
func CatalogIDs() []string {
	file := loadCatalog()
	ids := make([]string, 0, len(file.Models))
	for _, model := range file.Models {
		ids = append(ids, model.ID)
	}
	return ids
}

func ModelCatalogJSON() []byte { return append([]byte(nil), modelCatalogJSON...) }
