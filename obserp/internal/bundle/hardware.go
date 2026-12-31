package bundle

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const gib = 1024 * 1024 * 1024

type Hardware struct {
	OS          string  `json:"os"`
	Arch        string  `json:"arch"`
	Chip        string  `json:"chip"`
	RAMGB       float64 `json:"ramGB"`
	AvailableGB float64 `json:"availableGB"`
	VRAMGB      float64 `json:"vramGB"`
	DiskGB      float64 `json:"diskGB"`
	// Runtimes lists local model servers that answered on loopback.
	Runtimes []string `json:"runtimes"`
}

// MeasuredRun is one lab result pasted into the catalog. Field names follow
// the lab record format in docs/LOCAL_MODEL_HARDWARE.md.
type MeasuredRun struct {
	OS           string  `json:"os"`
	Chip         string  `json:"chip"`
	Runtime      string  `json:"runtime"`
	Context      int     `json:"context"`
	Quant        string  `json:"quant"`
	PeakMemoryGB float64 `json:"measured_peak_memory"`
	TokensPerSec float64 `json:"measured_tokens_per_sec_decode"`
	Date         string  `json:"date"`
}
type ModelFit struct {
	State          string  `json:"state"`
	BudgetGB       float64 `json:"budgetGB"`
	RequiredGB     float64 `json:"requiredGB"`
	DiskRequiredGB float64 `json:"diskRequiredGB"`
	Reason         string  `json:"reason"`
	Recommended    bool    `json:"recommended"`
	// Measured is the newest lab run for this OS and chip. Fit states still use the estimate.
	Measured *MeasuredRun `json:"measured,omitempty"`
}
type HardwareReport struct {
	Hardware Hardware            `json:"hardware"`
	Fits     map[string]ModelFit `json:"fits"`
}

func probeCommand(ctx context.Context, name string, args ...string) string {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd, err := phiguard.Command(ctx, "", name, args...) // fixed probe arguments, screened like any process (D3i)
	if err != nil {
		return ""
	}
	out, err := cmd.Output()
	if err != nil || len(out) > 65536 {
		return ""
	}
	return strings.TrimSpace(string(out))
}
func positive(s string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	return v
}
func parseMeminfo(raw string) (float64, float64) {
	var total, available float64
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		if fields[0] == "MemTotal:" {
			total = positive(fields[1]) * 1024 / gib
		}
		if fields[0] == "MemAvailable:" {
			available = positive(fields[1]) * 1024 / gib
		}
	}
	return total, available
}
func largestVRAM(raw string) float64 {
	var largest float64
	for _, line := range strings.Split(raw, "\n") {
		largest = math.Max(largest, positive(line)/1024)
	}
	return largest
}
func modelDirectory() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	if DirectMLXOnly() {
		dir, err := ResolveDataFactoryHome(home, os.Getenv("DATA_FACTORY_HOME"),
			os.Getenv("OBSERP_DATA"), os.Getenv("OBSERP_PROD_DATA"), os.Getenv("OBSERP_DEV_DATA"))
		if err != nil {
			return ""
		}
		return dir
	}
	return filepath.Join(home, ".local", "share", "obserp", "models") // obserpd's off-Mac model store
}
func detectHostMemory(ctx context.Context) (ramGB, availableGB float64) {
	switch runtime.GOOS {
	case "darwin":
		ramGB = positive(probeCommand(ctx, "/usr/sbin/sysctl", "-n", "hw.memsize")) / gib
	case "linux":
		data, _ := os.ReadFile("/proc/meminfo")
		ramGB, availableGB = parseMeminfo(string(data))
	case "windows":
		raw := probeCommand(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "$m=Get-CimInstance Win32_OperatingSystem; Write-Output $m.TotalVisibleMemorySize; Write-Output $m.FreePhysicalMemory")
		values := strings.Fields(raw)
		if len(values) == 2 {
			ramGB = positive(values[0]) * 1024 / gib
			availableGB = positive(values[1]) * 1024 / gib
		}
	}
	return ramGB, availableGB
}

// DetectHostRAMGB returns total host physical memory in GiB without probing runtimes or disk.
func DetectHostRAMGB(ctx context.Context) float64 {
	ramGB, _ := detectHostMemory(ctx)
	return ramGB
}

func DetectHardware(ctx context.Context) Hardware {
	dir := modelDirectory()
	for dir != "" {
		if _, err := os.Stat(dir); err == nil {
			return DetectHardwareAt(ctx, dir)
		} else if !os.IsNotExist(err) {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return DetectHardwareAt(ctx, "")
}

// DetectHardwareAt measures free disk space at the caller's selected directory.
// An empty or unavailable directory leaves disk space unknown.
func DetectHardwareAt(ctx context.Context, dir string) Hardware {
	h := Hardware{OS: runtime.GOOS, Arch: runtime.GOARCH}
	if dir != "" {
		h.DiskGB = math.Round(freeDiskGB(dir)*10) / 10 // a raw float can print 13 digits shaped like a national ID
	}
	h.RAMGB, h.AvailableGB = detectHostMemory(ctx)
	switch runtime.GOOS {
	case "darwin":
		h.Chip = probeCommand(ctx, "/usr/sbin/sysctl", "-n", "machdep.cpu.brand_string")
	case "linux":
		cpu, _ := os.ReadFile("/proc/cpuinfo")
		for _, line := range strings.Split(string(cpu), "\n") {
			if strings.HasPrefix(line, "model name") {
				_, h.Chip, _ = strings.Cut(line, ":")
				h.Chip = strings.TrimSpace(h.Chip)
				break
			}
		}
	}
	if runtime.GOOS != "darwin" {
		h.VRAMGB = largestVRAM(probeCommand(ctx, "nvidia-smi", "--query-gpu=memory.total", "--format=csv,noheader,nounits"))
	}
	h.Runtimes = detectRuntimes(ctx, loopbackAddress)
	return h
}
func MemoryTier(ram float64) int {
	for _, tier := range []int{64, 32, 24, 16, 8} {
		if ram >= float64(tier)*0.95 {
			return tier
		}
	}
	return 0
}

// measuredFor returns the newest run recorded for exactly this OS and chip.
// parseCatalog already requires each run to match the entry's quant and context.
func measuredFor(model catalogModel, h Hardware) *MeasuredRun {
	var newest *MeasuredRun
	for i, run := range model.MeasuredRuns {
		if h.Chip != "" && run.OS == h.OS && strings.EqualFold(strings.TrimSpace(run.Chip), strings.TrimSpace(h.Chip)) && (newest == nil || run.Date > newest.Date) {
			newest = &model.MeasuredRuns[i]
		}
	}
	return newest
}
func FitModel(id string, h Hardware) ModelFit {
	model, ok := findModel(id)
	f := ModelFit{State: "unknown", Reason: "unknown"}
	if ok {
		f.Measured = measuredFor(model, h)
	}
	if !ok || model.EstRuntimeMemGB <= 0 || model.FileSizeBytes <= 0 || h.RAMGB <= 0 || h.DiskGB <= 0 {
		return f
	}
	f.RequiredGB = model.EstRuntimeMemGB
	f.DiskRequiredGB = float64(model.FileSizeBytes) / gib * 1.1
	switch {
	case h.OS == "darwin" && h.Arch == "arm64":
		f.BudgetGB = math.Max(0, h.RAMGB*0.75-4)
	case h.VRAMGB > 0:
		f.BudgetGB = h.VRAMGB * 0.9
	default:
		f.BudgetGB = h.RAMGB * 0.6
	}
	if !PullAllowed(id, h.OS, h.Arch) {
		f.State = "too-large"
		f.Reason = "platform"
		return f
	}
	if f.RequiredGB > f.BudgetGB {
		f.State = "too-large"
		f.Reason = "memory"
		return f
	}
	if f.DiskRequiredGB > h.DiskGB {
		f.State = "too-large"
		f.Reason = "disk"
		return f
	}
	f.State = "fits"
	f.Reason = ""
	if f.RequiredGB >= f.BudgetGB*0.9 {
		f.State = "tight"
	}
	return f
}
func HardwareFits(h Hardware) HardwareReport {
	report := HardwareReport{Hardware: h, Fits: map[string]ModelFit{}}
	selected := map[string]bool{}
	for _, model := range loadCatalog().Models {
		fit := FitModel(model.ID, h)
		if (fit.State == "fits" || fit.State == "tight") && !model.OptIn && (model.Role == "text" || model.Role == "ocr") && !selected[model.Role] {
			fit.Recommended = true
			selected[model.Role] = true
		}
		report.Fits[model.ID] = fit
	}
	return report
}
func WriteHardwareReport(ctx context.Context, w io.Writer) error {
	return json.NewEncoder(w).Encode(HardwareFits(DetectHardware(ctx)))
}
func CheckModelFit(id string, h Hardware) error {
	fit := FitModel(id, h)
	if fit.State != "fits" && fit.State != "tight" {
		return fmt.Errorf("model download blocked: %s (estimated memory %.1f GiB, budget %.1f GiB; disk needed %.1f GiB)", fit.Reason, fit.RequiredGB, fit.BudgetGB, fit.DiskRequiredGB)
	}
	return nil
}
