package datafactory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// BenchmarkOptions configures a 3-way evaluation across open-source base, open-source + fine-tuned,
// and Gemini 4 Carbon published cost/carbon/capability baselines.
type BenchmarkOptions struct {
	RoleID           string   `json:"role_id"`
	BaseModel        string   `json:"base_model"`
	FineTunedModel   string   `json:"finetuned_model"`
	MaxSamples       int      `json:"max_samples"`
	VerifiedModels   []string `json:"-"`
	RequireInventory bool     `json:"-"`
}

// BenchmarkPromptCase captures side-by-side live execution outputs on one held-out prompt.
type BenchmarkPromptCase struct {
	Index             int     `json:"index"`
	Origin            string  `json:"origin"` // "held_out_valid" | "synthetic_probe"
	Prompt            string  `json:"prompt"`
	ExpectedExcerpt   string  `json:"expected_excerpt"`
	BaseOutputExcerpt string  `json:"base_output_excerpt"`
	BaseScore         float64 `json:"base_score"`
	BaseLatencyMS     int64   `json:"base_latency_ms"`
	BaseError         string  `json:"base_error,omitempty"`
	FTOutputExcerpt   string  `json:"ft_output_excerpt"`
	FTScore           float64 `json:"ft_score"`
	FTLatencyMS       int64   `json:"ft_latency_ms"`
	FTError           string  `json:"ft_error,omitempty"`
	GraphTokensUsed   int     `json:"graph_tokens_used"`
}

// BenchmarkTrackResult summarizes quality, throughput, API cost, energy, and CO2e metrics per track.
type BenchmarkTrackResult struct {
	Track               string   `json:"track"`            // "opensource_base" | "opensource_finetuned" | "gemini_4_carbon"
	MeasurementKind     string   `json:"measurement_kind"` // "live_measured" | "published_reference"
	AdaptationKind      string   `json:"adaptation_kind,omitempty"`
	PromptSource        string   `json:"prompt_source,omitempty"`
	Label               string   `json:"label"`
	Model               string   `json:"model"`
	SamplesEvaluated    int      `json:"samples_evaluated"`
	ErrorsCount         int      `json:"errors_count,omitempty"`
	AvgQualityScore     float64  `json:"avg_quality_score"`
	QualityDeltaVsBase  float64  `json:"quality_delta_vs_base"`
	AvgLatencyMS        int64    `json:"avg_latency_ms"`
	TokensPerSec        float64  `json:"tokens_per_sec"`
	AvgOutputTokens     float64  `json:"avg_output_tokens"`
	APICostUSDPer1K     float64  `json:"api_cost_usd_per_1k"`
	APICostStdUSDPer1K  float64  `json:"api_cost_std_usd_per_1k,omitempty"`
	ElectricityUSDPer1K float64  `json:"electricity_usd_per_1k"`
	WhPer1KPrompts      float64  `json:"wh_per_1k_prompts"`
	GCO2ePer1KPrompts   float64  `json:"gco2e_per_1k_prompts"`
	MetricsUnavailable  []string `json:"metrics_unavailable,omitempty"`
	PublishedBenchmarks []string `json:"published_benchmarks,omitempty"`
	PrivacyGuarantee    string   `json:"privacy_guarantee"`
	Notes               string   `json:"notes"`
}

// BenchmarkReferenceCitation links published empirical papers and environmental disclosures.
type BenchmarkReferenceCitation struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Finding string `json:"finding"`
}

// BenchmarkReport is the complete persisted 3-way evaluation report.
type BenchmarkReport struct {
	ID          string                       `json:"id"`
	RoleID      string                       `json:"role_id"`
	RoleName    string                       `json:"role_name"`
	BaseModel   string                       `json:"base_model"`
	FineTuned   string                       `json:"finetuned_model"`
	CreatedAt   string                       `json:"created_at"`
	Tracks      []BenchmarkTrackResult       `json:"tracks"`
	Cases       []BenchmarkPromptCase        `json:"cases"`
	References  []BenchmarkReferenceCitation `json:"references"`
	Methodology string                       `json:"methodology"`
	// SharedView marks a run built from shared data only; the others' prompts, answers and scores
	// derive from owner-only samples and are listed to the owner alone.
	SharedView bool `json:"shared_view,omitempty"`
}

// BenchmarkChatFunc runs a single non-streaming local AI chat turn during live benchmarking.
type BenchmarkChatFunc func(ctx context.Context, model, systemPrompt, userPrompt string, temperature float64) (string, error)

func (s *Store) BenchmarkReportFile() string {
	return filepath.Join(s.Root, "benchmark_report.json")
}

// benchmarkReportFileFor is the viewer's own report file: an owner run never replaces the shared one.
func (s *Store) benchmarkReportFileFor(ctx context.Context) string {
	if OwnerView(ctx) {
		return s.BenchmarkReportFile()
	}
	return filepath.Join(s.Root, "benchmark_report.shared.json")
}

var defaultRoleProbeCases = map[string][][2]string{
	"erp_accountant": {
		{
			"สรุปการคำนวณ VAT 7% และหัก ณ ที่จ่าย ภ.ง.ด.53 สำหรับค่าบริการ 10,000 บาท ในระบบ satang",
			"ยอดฐานภาษี 1,000,000 สตางค์ (10,000.00 บาท), VAT 7% = 70,000 สตางค์ (700.00 บาท), รวม 10,700.00 บาท, หัก ณ ที่จ่าย 3% ภ.ง.ด.53 = 30,000 สตางค์ (300.00 บาท)",
		},
		{
			"How should Cream Ledger represent THB VAT amounts and customer credit terms in SQL and Go?",
			"Store money as integer satang (BIGINT) rather than float, compute VAT 7% in integer arithmetic, and cite invoice ledger audit trails cleanly.",
		},
		{
			"ออกใบกำกับภาษีมูลค่าเพิ่มผิดรายการ ควรออกใบลดหนี้หรือแก้ไขอย่างไรใน obserp",
			"ออกใบลดหนี้ (Credit Note) อ้างอิงเลขที่ใบกำกับภาษีเดิม บันทึกส่วนต่าง VAT 7% เป็นสตางค์เพื่อคงร่องรอยบัญชี",
		},
	},
	"code_architect": {
		{
			"How should we organize incremental file + session indexing inside obserp Data Factory without breaking short-context local models?",
			"Use SQLite WAL + FTS5 + 2-hop Graph-Vector ContextPack strictly bounded under ContextBudgetTokens with mtime+size delta skips and exclude.txt enforcement.",
		},
		{
			"What Ponytail rules apply before fixing a bug across obserpd handlers?",
			"Grep all callers first, fix the root cause once with the smallest diff, keep validation/RBAC intact, and leave a concise test.",
		},
		{
			"How does obserpd prevent untrusted RAG/graph excerpts from hijacking system instructions?",
			"Wrap retrieved excerpts in untrusted user/data blocks evaluated by agent.TaintTracker (CaMeL) and enforce CanAccessDataFactory workspace binding.",
		},
	},
	"sales_crm": {
		{
			"ลูกค้าขอใบเสนอราคาแพ็กเกจระบบบัญชี + AI รายปี พร้อมส่วนลด 10% ควรตอบกลับอย่างไรให้รักษากำไร",
			"เสนอราคาแบบแยกรายการชัดเจน ตรวจสอบ margin หลังส่วนลด แนะนำชำระรายปีเพื่อลดต้นทุนและเพิ่มมูลค่าแพ็กเกจ CRM",
		},
		{
			"Draft a concise follow-up quote reply for an enterprise prospect asking about local AI privacy.",
			"Highlight 100% local macOS inference on Apple Silicon, zero cloud token leakage, and lower total operating cost.",
		},
	},
}

func publishedCitations() []BenchmarkReferenceCitation {
	return []BenchmarkReferenceCitation{
		{
			ID:      "Google-Gemini-Env-May2025",
			Title:   "Google Gemini Apps Inference Environmental Footprint Report (May 2025 Proxy)",
			Finding: "Google May 2025 Gemini Apps median text-prompt disclosure: 0.24 Wh, 0.03 gCO2e, and 0.26 mL water per prompt (not measured Gemini 4 Carbon API telemetry).",
		},
		{
			ID:      "Gemini-4-Carbon-2026",
			Title:   "Gemini 4 Carbon (gemini-4-carbon) API Pricing & Agentic Benchmarks",
			Finding: "1M context; Intro $2/$10 per 1M in/out tokens (Standard $4/$20 from Dec 1, 2026); Intelligence Index ~60, SEC-bench Pro 88.2%, CWE-bench 71.0%; deep reasoning loops multiply prompt energy 3x-10x.",
		},
		{
			ID:      "arXiv-FinLoRA",
			Title:   "FinLoRA: Domain PEFT LoRA vs Base Models",
			Finding: "LoRA domain adaptation boosts vertical task accuracy/F1 by ~36% on average over zero-shot open-source base models.",
		},
		{
			ID:      "arXiv-IPW",
			Title:   "Intelligence per Watt (IPW) Local LLM Study",
			Finding: "Locally deployed <=20B open models handle ~88.7% of real-world single-turn requests at accuracy competitive with frontier cloud APIs.",
		},
		{
			ID:      "arXiv-LocalEnergy",
			Title:   "Energy Efficiency of Locally Deployed LLMs",
			Finding: "Compact 0.5B-4B quantized models run with low Joules/token locally and avoid datacenter PUE/cooling & WAN roundtrips.",
		},
	}
}

func clipBenchmarkExcerpt(s string, maxRunes int) string {
	clean := strings.TrimSpace(s)
	r := []rune(clean)
	if len(r) <= maxRunes {
		return clean
	}
	return string(r[:maxRunes]) + "..."
}

func scoreBenchmarkResponse(prompt, expected, actual string, roleKeywords []string) float64 {
	if strings.TrimSpace(actual) == "" {
		return 0
	}
	expToks := tokenizeForGraph(expected)
	actToks := tokenizeForGraph(actual)

	expSet := make(map[string]bool, len(expToks))
	for _, t := range expToks {
		expSet[t] = true
	}
	actSet := make(map[string]bool, len(actToks))
	for _, t := range actToks {
		actSet[t] = true
	}

	// 1. Token F1 against held-out reference answer (0..1).
	tokenF1 := 0.0
	if len(expSet) > 0 && len(actSet) > 0 {
		overlap := 0
		for t := range actSet {
			if expSet[t] {
				overlap++
			}
		}
		prec := float64(overlap) / float64(len(actSet))
		rec := float64(overlap) / float64(len(expSet))
		if prec+rec > 0 {
			tokenF1 = (2 * prec * rec) / (prec + rec)
		}
	}

	// 2. Domain keyword coverage (0..1).
	lowerAct := strings.ToLower(actual)
	lowerExp := strings.ToLower(expected + " " + prompt)
	relevantKWs := make([]string, 0, len(roleKeywords))
	for _, kw := range roleKeywords {
		lkw := strings.ToLower(strings.TrimSpace(kw))
		if lkw != "" && strings.Contains(lowerExp, lkw) {
			relevantKWs = append(relevantKWs, lkw)
		}
	}
	if len(relevantKWs) == 0 && len(roleKeywords) > 0 {
		limit := min(6, len(roleKeywords))
		for _, kw := range roleKeywords[:limit] {
			relevantKWs = append(relevantKWs, strings.ToLower(strings.TrimSpace(kw)))
		}
	}
	kwCov := 0.5
	if len(relevantKWs) > 0 {
		hits := 0
		for _, kw := range relevantKWs {
			if strings.Contains(lowerAct, kw) {
				hits++
			}
		}
		kwCov = float64(hits) / float64(len(relevantKWs))
	}

	// 3. Language & structured coherence fidelity (0..1).
	structScore := 0.0
	rLen := len([]rune(strings.TrimSpace(actual)))
	if rLen >= 24 {
		structScore += 0.5
	} else if rLen >= 8 {
		structScore += 0.25
	}
	promptIsThai := thaiRunePattern.MatchString(prompt)
	actIsThai := thaiRunePattern.MatchString(actual)
	if !promptIsThai || actIsThai {
		structScore += 0.5
	}

	total := (0.50*tokenF1 + 0.30*kwCov + 0.20*structScore) * 100.0
	if total > 100 {
		total = 100
	}
	return math.Round(total*10) / 10
}

// RunThreeWayBenchmark compares Open-Source Base (no fine-tune), Open-Source + Role Fine-Tune + Graph-Vector,
// and Gemini 4 Carbon published pricing/energy/carbon baselines on the same held-out evaluation prompts.
func (s *Store) RunThreeWayBenchmark(ctx context.Context, opts BenchmarkOptions, chatFn BenchmarkChatFunc) (BenchmarkReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if chatFn == nil {
		return BenchmarkReport{}, errors.New("local chat executor is required for live benchmarking")
	}

	roleID := strings.TrimSpace(opts.RoleID)
	if roleID == "" {
		roleID = "erp_accountant"
	}
	role, found, err := s.GetBotRole(ctx, roleID)
	if err != nil {
		return BenchmarkReport{}, err
	}
	if !found {
		return BenchmarkReport{}, fmt.Errorf("role %q not found", roleID)
	}
	if role.IsBaseline {
		return BenchmarkReport{}, errors.New("select a specialized role to compare against base_nofinetune")
	}
	// The system prompt goes to every model call; a role saved before the gate is refused here.
	if err := phiguard.Check(phiguard.Field{Name: "system_prompt", Text: role.SystemPrompt}); err != nil {
		return BenchmarkReport{}, err
	}

	maxSamples := opts.MaxSamples
	if maxSamples <= 0 {
		maxSamples = 4
	}
	if maxSamples < 2 {
		maxSamples = 2
	}
	if maxSamples > 10 {
		maxSamples = 10
	}

	ds, dsErr := s.BuildRoleDataset(ctx, role.ID)
	if dsErr != nil {
		return BenchmarkReport{}, dsErr
	}
	_, validPairs := loadChatJSONLExamples(ds.ValidFile, maxSamples)
	originTag := "held_out_valid"
	var evalPairs [][3]string // [prompt, expected, origin]
	for _, vp := range validPairs {
		evalPairs = append(evalPairs, [3]string{vp[0], vp[1], originTag})
	}
	if len(evalPairs) < 2 {
		probes := defaultRoleProbeCases[role.ID]
		if len(probes) == 0 {
			probes = defaultRoleProbeCases["code_architect"]
		}
		for _, pr := range probes {
			if len(evalPairs) >= maxSamples {
				break
			}
			evalPairs = append(evalPairs, [3]string{pr[0], pr[1], "synthetic_probe"})
		}
	}

	explicitBase := strings.TrimSpace(opts.BaseModel)
	baseModel := explicitBase
	if baseModel == "" {
		baseModel = role.BaseModel
	}
	ftModel := strings.TrimSpace(opts.FineTunedModel)
	if ftModel == "" {
		ftModel = role.ActiveModel
	}
	if ftModel == "" {
		return BenchmarkReport{}, errors.New("role has no active fine-tuned/specialized model yet (run finetune first)")
	}
	mlxRun, isMLXAdapter := s.FindCompletedMLXAdapterRun(ctx, role.ID, ftModel)
	if isMLXAdapter {
		validAdapter, err := s.validateStoreOwnedMLXAdapterDir(role.ID, mlxRun.ArtifactPath)
		if err != nil {
			return BenchmarkReport{}, err
		}
		recordedBase, err := s.validateTrustedMLXModelDir(mlxRun.BaseModel)
		if err != nil {
			return BenchmarkReport{}, err
		}
		if explicitBase != "" {
			requestedBase, err := s.validateTrustedMLXModelDir(explicitBase)
			if err != nil {
				return BenchmarkReport{}, err
			}
			if requestedBase != recordedBase {
				return BenchmarkReport{}, errors.New("base_model does not match the recorded training base_model for this mlx_lora adapter")
			}
		}
		baseModel = recordedBase
		ftModel = validAdapter
	} else {
		if baseModel == "" {
			return BenchmarkReport{}, errors.New("base_model is required for benchmark")
		}
		if filepath.IsAbs(ftModel) {
			return BenchmarkReport{}, errors.New("finetuned_model adapter path is not a completed store-owned mlx_lora run")
		}
		if CanonicalModelName(ftModel) == CanonicalModelName(baseModel) {
			return BenchmarkReport{}, errors.New("finetuned_model must differ from base_model")
		}
		if IsDerivedModelName(baseModel) {
			return BenchmarkReport{}, errors.New("base_model must be an untuned non-derived model")
		}
		if IsDerivedModelName(ftModel) && !s.OwnsDerivedModel(ctx, ftModel) {
			return BenchmarkReport{}, errors.New("finetuned_model is not owned by this Data Factory store")
		}
		if opts.RequireInventory || len(opts.VerifiedModels) > 0 {
			matchedBase, okBase := ResolveModelInInventory(baseModel, opts.VerifiedModels)
			if !okBase {
				return BenchmarkReport{}, errors.New("base_model is not present in verified local model inventory")
			}
			matchedFT, okFT := ResolveModelInInventory(ftModel, opts.VerifiedModels)
			if !okFT {
				return BenchmarkReport{}, errors.New("finetuned_model is not present in verified local model inventory")
			}
			baseModel = matchedBase
			ftModel = matchedFT
		}
	}

	baseSys := "You are a helpful general-purpose AI assistant. Answer the request directly."
	hasGraph := false
	if gStats, gErr := s.GraphStats(ctx); gErr == nil && gStats.TotalNodes > 0 {
		hasGraph = true
	}

	cases := make([]BenchmarkPromptCase, 0, len(evalPairs))
	var (
		baseScoreSum, ftScoreSum   float64
		baseLatSumMS, ftLatSumMS   int64
		baseOutTokSum, ftOutTokSum int64
		totalInToks                int64
		baseSuccess, ftSuccess     int
		baseErrors, ftErrors       int
		hasValid, hasSynthetic     bool
	)

	for idx, ep := range evalPairs {
		if ctx.Err() != nil {
			return BenchmarkReport{}, ctx.Err()
		}
		promptText := clipBenchmarkExcerpt(ep[0], 700)
		expectedText := ep[1]
		origin := ep[2]
		if origin == "held_out_valid" {
			hasValid = true
		} else {
			hasSynthetic = true
		}
		totalInToks += estimateTokens(promptText)

		// Track 1: Open-Source Base (No Fine-Tune, No Graph).
		t0 := time.Now()
		baseOut, bErr := phiguard.Call([]string{baseSys, promptText}, func() (string, error) {
			return chatFn(ctx, baseModel, baseSys, promptText, 0.3)
		})
		baseLat := max(int64(1), time.Since(t0).Milliseconds())
		baseScore := 0.0
		baseErrStr := ""
		if bErr != nil {
			baseErrStr = PublicError(bErr)
			baseOut = ""
			baseErrors++
		} else {
			baseScore = scoreBenchmarkResponse(promptText, expectedText, baseOut, role.FilterKeywords)
			baseScoreSum += baseScore
			baseLatSumMS += baseLat
			baseOutTokSum += estimateTokens(baseOut)
			baseSuccess++
		}

		// Track 2: Open-Source + Specialized Role/Fine-Tune + Bounded Graph-Vector Context.
		ftPrompt := promptText
		graphTokens := 0
		if hasGraph {
			gvBudget := min(1200, max(512, role.GraphBudgetTokens))
			// Benchmark runs are stored for every viewer, so the pack never holds owner-only nodes.
			if pack, pErr := s.BuildContextPack(ViewAs(ctx, false), promptText, ContextPackOptions{BudgetTokens: gvBudget, MaxHops: 2}); pErr == nil && pack.FormattedPrompt != "" {
				graphTokens = pack.UsedTokens
				ftPrompt = promptText + "\n\n<local_graph_vector_evidence>\n" + pack.FormattedPrompt + "\n</local_graph_vector_evidence>"
			}
		}
		t1 := time.Now()
		ftOut, fErr := phiguard.Call([]string{role.SystemPrompt, ftPrompt}, func() (string, error) {
			return chatFn(ctx, ftModel, role.SystemPrompt, ftPrompt, role.Temperature)
		})
		ftLat := max(int64(1), time.Since(t1).Milliseconds())
		ftScore := 0.0
		ftErrStr := ""
		if fErr != nil {
			ftErrStr = PublicError(fErr)
			ftOut = ""
			ftErrors++
		} else {
			ftScore = scoreBenchmarkResponse(promptText, expectedText, ftOut, role.FilterKeywords)
			ftScoreSum += ftScore
			ftLatSumMS += ftLat
			ftOutTokSum += estimateTokens(ftOut)
			ftSuccess++
		}

		cases = append(cases, BenchmarkPromptCase{
			Index:             idx + 1,
			Origin:            origin,
			Prompt:            clipBenchmarkExcerpt(promptText, 180),
			ExpectedExcerpt:   clipBenchmarkExcerpt(expectedText, 180),
			BaseOutputExcerpt: clipBenchmarkExcerpt(baseOut, 240),
			BaseScore:         baseScore,
			BaseLatencyMS:     baseLat,
			BaseError:         baseErrStr,
			FTOutputExcerpt:   clipBenchmarkExcerpt(ftOut, 240),
			FTScore:           ftScore,
			FTLatencyMS:       ftLat,
			FTError:           ftErrStr,
			GraphTokensUsed:   graphTokens,
		})
	}

	if baseSuccess == 0 || ftSuccess == 0 {
		return BenchmarkReport{}, fmt.Errorf("benchmark failed: zero successful inference responses (base_ok=%d ft_ok=%d)", baseSuccess, ftSuccess)
	}

	promptSource := "synthetic_probe"
	if hasValid && hasSynthetic {
		promptSource = "mixed"
	} else if hasValid {
		promptSource = "held_out_valid"
	}

	adaptationKind := "unknown"
	ftTrackLabel := fmt.Sprintf("Open-Source + Role Model & Graph-Vector (%s)", role.Name)
	ftCanon := CanonicalModelName(ftModel)
	ftTrim := strings.TrimSpace(ftModel)
	if isMLXAdapter {
		adaptationKind = "peft_lora"
		ftTrackLabel = fmt.Sprintf("Open-Source + Local PEFT LoRA & Graph-Vector (%s)", role.Name)
	} else if ftRuns, rErr := s.ListFineTuneRuns(ctx, role.ID, 50); rErr == nil {
		for _, r := range ftRuns {
			if r.Status != "completed" {
				continue
			}
			if r.OutputModel != "" && CanonicalModelName(r.OutputModel) == ftCanon {
				break
			}
			if r.Method == "llama_finetune" && r.ArtifactPath != "" && filepath.Clean(strings.TrimSpace(r.ArtifactPath)) == filepath.Clean(ftTrim) {
				adaptationKind = "peft_lora"
				ftTrackLabel = fmt.Sprintf("Open-Source + Local PEFT LoRA & Graph-Vector (%s)", role.Name)
				break
			}
		}
	}

	nBase := float64(baseSuccess)
	nFT := float64(ftSuccess)
	nCases := float64(max(1, len(cases)))
	baseAvgScore := math.Round((baseScoreSum/nBase)*10) / 10
	ftAvgScore := math.Round((ftScoreSum/nFT)*10) / 10
	baseAvgLat := baseLatSumMS / int64(baseSuccess)
	ftAvgLat := ftLatSumMS / int64(ftSuccess)
	baseTPS := math.Round((float64(baseOutTokSum)/(float64(max(int64(1), baseLatSumMS))/1000.0))*10) / 10
	ftTPS := math.Round((float64(ftOutTokSum)/(float64(max(int64(1), ftLatSumMS))/1000.0))*10) / 10

	// Local Apple Silicon active inference power envelope: 28W, Thailand grid ~430 gCO2e/kWh, $0.13/kWh.
	const localWatts = 28.0
	const localGridGPerKWh = 430.0
	const localElecUSDPerKWh = 0.13

	calcLocalFootprint := func(avgLatMS int64) (whPer1k, gco2Per1k, elecUSDPer1k float64) {
		secPerPrompt := float64(avgLatMS) / 1000.0
		whPer1k = math.Round(((secPerPrompt*localWatts)/3600.0)*1000.0*10) / 10
		gco2Per1k = math.Round((whPer1k/1000.0)*localGridGPerKWh*10) / 10
		elecUSDPer1k = math.Round((whPer1k/1000.0)*localElecUSDPerKWh*10000) / 10000
		return
	}

	baseWh, baseCO2, baseElec := calcLocalFootprint(baseAvgLat)
	ftWh, ftCO2, ftElec := calcLocalFootprint(ftAvgLat)

	// Gemini 4 Carbon API pricing scaled to measured local token volume.
	avgInTok := float64(totalInToks) / nCases
	avgOutTok := float64(ftOutTokSum) / nFT
	inTokens1K := avgInTok * 1000.0 / 1_000_000.0
	outTokens1K := avgOutTok * 1000.0 / 1_000_000.0
	geminiIntro1K := math.Round((inTokens1K*2.00+outTokens1K*10.00)*1000) / 1000
	geminiStd1K := math.Round((inTokens1K*4.00+outTokens1K*20.00)*1000) / 1000

	tracks := []BenchmarkTrackResult{
		{
			Track:               "opensource_base",
			MeasurementKind:     "live_measured",
			AdaptationKind:      "untuned_control",
			PromptSource:        promptSource,
			Label:               "Open-Source Base (No Fine-Tune Control)",
			Model:               baseModel,
			SamplesEvaluated:    baseSuccess,
			ErrorsCount:         baseErrors,
			AvgQualityScore:     baseAvgScore,
			QualityDeltaVsBase:  0,
			AvgLatencyMS:        baseAvgLat,
			TokensPerSec:        baseTPS,
			AvgOutputTokens:     math.Round((float64(baseOutTokSum)/nBase)*10) / 10,
			APICostUSDPer1K:     0,
			ElectricityUSDPer1K: baseElec,
			WhPer1KPrompts:      baseWh,
			GCO2ePer1KPrompts:   baseCO2,
			PrivacyGuarantee:    "100% Local Loopback (127.0.0.1) — Zero External Transmission",
			Notes:               "Zero domain adaptation and zero Graph-Vector retrieval (pure control baseline).",
		},
		{
			Track:               "opensource_finetuned",
			MeasurementKind:     "live_measured",
			AdaptationKind:      adaptationKind,
			PromptSource:        promptSource,
			Label:               ftTrackLabel,
			Model:               ftModel,
			SamplesEvaluated:    ftSuccess,
			ErrorsCount:         ftErrors,
			AvgQualityScore:     ftAvgScore,
			QualityDeltaVsBase:  math.Round((ftAvgScore-baseAvgScore)*10) / 10,
			AvgLatencyMS:        ftAvgLat,
			TokensPerSec:        ftTPS,
			AvgOutputTokens:     math.Round(avgOutTok*10) / 10,
			APICostUSDPer1K:     0,
			ElectricityUSDPer1K: ftElec,
			WhPer1KPrompts:      ftWh,
			GCO2ePer1KPrompts:   ftCO2,
			PrivacyGuarantee:    "100% Local Loopback + Redacted Role Dataset + Graph-Vector Checkpoints",
			Notes:               fmt.Sprintf("Adaptation=%s; role-curated %d train / %d valid pairs + Graph-Vector recall; cuts paid API spend to $0.", adaptationKind, ds.TrainExamples, ds.ValidExamples),
		},
		{
			Track:              "gemini_4_carbon",
			MeasurementKind:    "published_reference",
			AdaptationKind:     "cloud_frontier_reference",
			PromptSource:       promptSource,
			Label:              "Gemini 4 Carbon (Published Cloud Frontier Reference)",
			Model:              "gemini-4-carbon (reference — not invoked)",
			SamplesEvaluated:   0,
			APICostUSDPer1K:    geminiIntro1K,
			APICostStdUSDPer1K: geminiStd1K,
			MetricsUnavailable: []string{
				"avg_quality_score",
				"avg_latency_ms",
				"tokens_per_sec",
				"electricity_usd_per_1k",
				"wh_per_1k_prompts",
				"gco2e_per_1k_prompts",
			},
			PublishedBenchmarks: []string{
				"1M unified context; Intelligence Index v5.0 ~60",
				"SEC-bench Pro 88.2% | CWE-bench 71.0% | ExploitGym 54.8%",
				"Intro API: $2/$10 per 1M in/out (Standard Dec 1, 2026: $4/$20); 95% cached input",
				"Google May 2025 Gemini Apps median text-prompt proxy: 0.24 Wh & 0.03 gCO2e/prompt (not measured Gemini 4 Carbon API telemetry; deep reasoning loops are 3x-10x higher)",
			},
			PrivacyGuarantee: "External Google Cloud API (Prompt/Context leaves device)",
			Notes:            fmt.Sprintf("Cloud API pricing scaled to measured ~%.0f in / ~%.0f out tokens per prompt; energy/quality not directly measured for gemini-4-carbon.", avgInTok, avgOutTok),
		},
	}

	report := BenchmarkReport{
		ID:          newUniqueID("bench"),
		RoleID:      role.ID,
		RoleName:    role.Name,
		BaseModel:   baseModel,
		FineTuned:   ftModel,
		CreatedAt:   time.Now().UTC().Format(time.RFC3339),
		Tracks:      tracks,
		Cases:       cases,
		References:  publishedCitations(),
		SharedView:  !OwnerView(ctx),
		Methodology: "Live A/B evaluation ran locally excluding failed inference turns (50% Token F1 + 30% Role Domain Keyword Coverage + 20% Script/Structure Fidelity); local energy uses a 28W Apple Silicon envelope at 430 gCO2e/kWh & $0.13/kWh. Gemini 4 Carbon row reports global API pricing scaled to observed token volume without invoking the cloud API; 0.24 Wh / 0.03 gCO2e per prompt is Google's May 2025 Gemini Apps median proxy.",
	}

	raw, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return BenchmarkReport{}, err
	}
	// A refusal is honoured: the report is neither stored nor returned (D3i).
	if err := writeScreened(filepath.Dir(s.benchmarkReportFileFor(ctx)), filepath.Base(s.benchmarkReportFileFor(ctx)), append(raw, '\n')); err != nil {
		return BenchmarkReport{}, err
	}

	if db, dErr := s.openGraphDB(); dErr == nil {
		// A report the gate refuses is stored nowhere: the file above and this row both screen it (D3h).
		if _, err := phiguard.Exec(ctx, db, `
			INSERT INTO gv_benchmark_runs(id, role_id, base_model, finetuned_model, sample_count, report_json, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			report.ID, report.RoleID, report.BaseModel, report.FineTuned, len(cases), string(raw), report.CreatedAt,
		); errors.Is(err, phiguard.ErrBlocked) {
			return BenchmarkReport{}, err
		}
	}
	return report, nil
}

// ListBenchmarkRuns loads persisted 3-way benchmark reports optionally filtered by roleID.
func (s *Store) ListBenchmarkRuns(ctx context.Context, roleID string, limit int) ([]BenchmarkReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	db, err := s.openGraphDB()
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 20 {
		limit = 10
	}
	owner := OwnerView(ctx)
	scope := "1"
	if !owner {
		scope = "json_extract(report_json, '$.shared_view') = 1"
	}
	q := `SELECT report_json FROM gv_benchmark_runs WHERE ` + scope + ` ORDER BY created_at DESC LIMIT ?`
	args := []any{limit}
	if strings.TrimSpace(roleID) != "" {
		q = `SELECT report_json FROM gv_benchmark_runs WHERE role_id = ? AND ` + scope + ` ORDER BY created_at DESC LIMIT ?`
		args = []any{CleanName(roleID), limit}
	}
	rows, err := phiguard.Query(ctx, db, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []BenchmarkReport{}
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) == nil {
			var rep BenchmarkReport
			if json.Unmarshal([]byte(raw), &rep) == nil {
				out = append(out, rep)
			}
		}
	}
	if len(out) == 0 {
		if raw, rErr := os.ReadFile(s.benchmarkReportFileFor(ctx)); rErr == nil {
			var rep BenchmarkReport
			if json.Unmarshal(raw, &rep) == nil && rep.ID != "" && (owner || rep.SharedView) {
				if roleID == "" || rep.RoleID == roleID {
					out = append(out, rep)
				}
			}
		}
	}
	return out, rows.Err()
}
