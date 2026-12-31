package datafactory

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

var (
	ocrPromptPattern = regexp.MustCompile(`^(transcribe|ocr|read) (all |the )?text (in|from) (this|the) (image|photo|scan|picture)`)
	machinePattern   = regexp.MustCompile(`^(another claude session sent a message|<teammate-message|──── from:|you have \d+ orchestration|please carry out this task from my|read (and fully execute )?/\S+|background \(from the session|you are )`)
	thaiRunePattern  = regexp.MustCompile(`[\x{0E00}-\x{0E7F}]`)
	reviewPattern    = regexp.MustCompile(`review|audit|ตรวจ`)
)

// Kind classifies a user turn as asked, steer, brief, summary, ocr, or machine.
func Kind(sessionFilename, prompt string) string {
	lo := strings.ToLower(strings.Join(strings.Fields(prompt), " "))
	if strings.HasPrefix(filepath.Base(sessionFilename), "agent-") {
		return "brief"
	}
	if strings.HasPrefix(lo, "this session is being continued") {
		return "summary"
	}
	if ocrPromptPattern.MatchString(lo) {
		return "ocr"
	}
	if machinePattern.MatchString(lo) || IsOrchestrationNoise(prompt) {
		return "machine"
	}
	if utf8.RuneCountInString(lo) < 60 {
		return "steer"
	}
	return "asked"
}

// Pairs groups each user message with all subsequent assistant messages until the next user turn.
func Pairs(recs []Record) [][2]string {
	var out [][2]string
	var prompt string
	var hasPrompt bool
	var answers []string

	flush := func() {
		if hasPrompt && prompt != "" && len(answers) > 0 {
			out = append(out, [2]string{prompt, strings.Join(answers, "\n\n")})
		}
	}

	for _, r := range recs {
		if r.Role == "user" {
			flush()
			prompt = r.Text
			hasPrompt = r.Text != ""
			answers = answers[:0]
		} else if hasPrompt {
			answers = append(answers, r.Text)
		}
	}
	flush()
	return out
}

type fileWithMTime struct {
	path   string
	mtime  int64
	info   os.FileInfo
	parent os.FileInfo
}

// storageFiles lists only the two levels of the store layout. The directory
// names come from disk and are used literally, including glob metacharacters.
func (s *Store) storageFiles(folder, suffix string) ([]fileWithMTime, error) {
	root, err := s.openStorageRoot()
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()

	top, err := openStorageDir(root, folder, nil)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer top.Close()
	dirs, err := readStorageDir(top)
	if err != nil {
		return nil, err
	}
	var files []fileWithMTime
	var scanErr error
	for _, dir := range dirs {
		if dir.Type()&os.ModeSymlink != 0 {
			scanErr = errStoreStorage
			continue
		}
		if !dir.IsDir() {
			continue
		}
		parent, err := openStorageDir(top, dir.Name(), nil)
		if err != nil {
			scanErr = errStoreStorage
			continue
		}
		found, err := listStorageDir(parent, filepath.Join(s.Root, folder, dir.Name()), suffix, nil, false)
		parent.Close()
		if err != nil {
			scanErr = err
		}
		files = append(files, found...)
	}
	return files, scanErr
}

func (s *Store) sessionFiles(newestFirst bool) ([]fileWithMTime, error) {
	files, err := s.storageFiles("sessions", ".jsonl")
	sort.Slice(files, func(i, j int) bool {
		if newestFirst && files[i].mtime != files[j].mtime {
			return files[i].mtime > files[j].mtime
		}
		return files[i].path < files[j].path
	})
	return files, err
}

func (s *Store) sessionFilesByMTimeDesc() []fileWithMTime {
	files, _ := s.sessionFiles(true)
	return files
}

func (s *Store) readStoredRecords(path string, limit int) ([]Record, error) {
	f, err := s.openStoredFile(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readSessionRecords(f, limit)
}

func sessionMatchesExclusion(records []Record, folders []string) bool {
	return slices.ContainsFunc(records, func(r Record) bool {
		return r.CWD != nil && IsExcluded(*r.CWD, folders)
	})
}

// Profile counts turn categories and OCR pairs across the store and writes profile.json.
func (s *Store) Profile() (ProfileCounts, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.profileLocked()
}

func (s *Store) profileLocked() (ProfileCounts, error) {
	var c ProfileCounts
	files, err := s.sessionFiles(false)
	if err != nil {
		return c, err
	}
	ocrFiles, err := s.listOCRManifests(s.Excluded())
	if err != nil {
		return c, err
	}
	for _, file := range ocrFiles {
		if err := s.scanListedJSONL(file, func(row map[string]any) bool {
			if row["split"] == "test" {
				c.OCRTest++
			} else {
				c.OCRPairs++
			}
			return true
		}); err != nil {
			return c, err
		}
	}
	for _, file := range files {
		p := file.path
		recs, err := s.readStoredRecords(p, 0)
		if errors.Is(err, errStoreStorage) {
			return c, err
		}
		if err != nil {
			continue
		}
		base := filepath.Base(p)
		for _, pair := range Pairs(recs) {
			prompt := pair[0]
			switch Kind(base, prompt) {
			case "asked":
				c.Asked++
				if thaiRunePattern.MatchString(prompt) {
					c.Thai++
				}
				if reviewPattern.MatchString(strings.ToLower(prompt)) {
					c.Review++
				}
			case "steer":
				c.Steer++
			case "brief":
				c.Brief++
			case "summary":
				c.Summary++
			case "ocr":
				c.OCR++
			}
		}
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return c, err
	}
	root, err := s.ensureStorageRoot()
	if err != nil {
		return c, err
	}
	if err := writeScreened(root, filepath.Base(s.ProfileFile()), raw); err != nil {
		return c, err
	}
	return c, nil
}

// Export writes train.jsonl (typed requests) and train_briefs.jsonl (agent briefs) atomically.
func (s *Store) Export() (ExportResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exportLocked()
}

func (s *Store) exportLocked() (ExportResult, error) {
	trainPath := s.TrainFile()
	briefsPath := s.TrainBriefsFile()
	res := ExportResult{
		TrainFile:       trainPath,
		TrainBriefsFile: briefsPath,
	}

	type trainMsg struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	type trainRow struct {
		Source   string     `json:"source"`
		Kind     string     `json:"kind"`
		Messages []trainMsg `json:"messages"`
	}

	// Each file is built in memory and written by phiguard.WriteFile, which screens the exact bytes.
	var train, briefs, line bytes.Buffer
	enc := json.NewEncoder(&line)
	enc.SetEscapeHTML(false)
	seen := make(map[[16]byte]struct{})
	files, err := s.sessionFiles(false)
	if err != nil {
		return res, err
	}
	folders, err := s.readExclusions()
	if err != nil {
		return res, err
	}
	for _, file := range files {
		p := file.path
		recs, err := s.readStoredRecords(p, 0)
		if errors.Is(err, errStoreStorage) {
			return res, err
		}
		if err != nil || sessionMatchesExclusion(recs, folders) {
			continue
		}
		source := filepath.Base(filepath.Dir(p))
		base := filepath.Base(p)
		for _, pair := range Pairs(recs) {
			prompt, answer := pair[0], pair[1]
			k := Kind(base, prompt)
			line.Reset()
			if k == "asked" || k == "brief" {
				// The row is read as written: a legacy source folder named after a patient is copied too.
				err = enc.Encode(trainRow{Source: source, Kind: k, Messages: []trainMsg{
					{Role: "user", Content: prompt},
					{Role: "assistant", Content: answer},
				}})
				if err != nil {
					return res, err
				}
				if phiguard.Check(phiguard.Field{Name: "source", Text: source}, phiguard.Field{Name: "prompt", Text: prompt},
					phiguard.Field{Name: "answer", Text: answer}, phiguard.Field{Name: "row", Text: line.String()}) != nil {
					k = "patient_data"
				}
			}
			if k == "asked" || k == "brief" {
				digest := promptDigest(prompt)
				if _, dup := seen[digest]; dup {
					k = "duplicate"
				} else {
					seen[digest] = struct{}{}
					if k == "asked" {
						train.Write(line.Bytes())
					} else {
						briefs.Write(line.Bytes())
					}
				}
			}
			switch k {
			case "asked":
				res.Asked++
			case "brief":
				res.Brief++
			case "duplicate":
				res.Duplicate++
			case "steer":
				res.Steer++
			case "machine":
				res.Machine++
			case "summary":
				res.Summary++
			case "ocr":
				res.OCR++
			case "patient_data":
				res.PatientData++
			}
		}
	}

	root, err := s.ensureStorageRoot()
	if err != nil {
		return res, err
	}
	if err := phiguard.WriteFile(root, filepath.Base(trainPath), train.Bytes(), 0o600); err != nil {
		return res, err
	}
	if err := phiguard.WriteFile(root, filepath.Base(briefsPath), briefs.Bytes(), 0o600); err != nil {
		return res, err
	}
	return res, nil
}

var recommendationStatusLabels = map[string]string{
	"ready":   "Ready now",
	"prep":    "Needs preparation",
	"more":    "Needs more examples",
	"missing": "Not collected yet",
	"no":      "Not recommended",
}

// Recommendations calculates open-weight local AI training readiness from profile counts.
func Recommendations(c ProfileCounts, messages int) []Recommendation {
	typed := c.Asked + c.Steer
	type spec struct {
		id, title, what string
		have, target    int
		forced          string
		model, nextStep string
	}
	ocrModel := "Start from Typhoon OCR2 (2B) or dots.mocr with LoRA. Smaller: PaddleOCR-VL-1.6 (0.9B) or Nemotron 3.5 Parse (0.6B); test their Thai first"
	ocrStatus := ""
	ocrNext := "Index a folder of images and their correct text: obserp-cli data-factory ocr FOLDER"
	if c.OCRPairs == 0 {
		ocrStatus = "missing"
	} else {
		ocrNext = fmt.Sprintf("%d more pairs are held out as a test set. Never train on those.", c.OCRTest)
	}
	routerStatus := ""
	if typed >= 2000 {
		routerStatus = "prep"
	}
	summaryStatus := ""
	if c.Summary >= 500 {
		summaryStatus = "prep"
	}

	specs := []spec{
		{
			id: "search", title: "Search everything you ever asked",
			what:     "Find any past question or answer by meaning, in Thai or English.",
			have:     messages,
			model:    "Use BGE-M3 or SEA-Embedding as they are",
			nextStep: "No training. Index the store with an embedding model and search it.",
		},
		{
			id: "eval_test", title: "A test to judge any model before you switch",
			what: "Your own real requests, replayed on a candidate model, show whether it is good enough for you.",
			have: c.Asked, target: 200,
			model:    "Works with any model",
			nextStep: "Set 200 varied requests aside and never train on them.",
		},
		{
			id: "prompt_router", title: "Send easy prompts to a cheap model",
			what: "A tiny model reads each prompt and decides whether it needs the expensive model at all.",
			have: typed, target: 2000, forced: routerStatus,
			model:    "Start from Gemma 4 E2B, the smallest current Gemma, as a classifier",
			nextStep: "Label each prompt easy or hard. A large model can label them in one pass.",
		},
		{
			id: "report_writer", title: "Write reports in your format",
			what: "Turn a task brief into a structured findings report in the style your agents already use.",
			have: c.Brief + c.Review, target: 1000,
			model:    "Start from Qwen3.5-9B or Gemma 4 12B with LoRA. For speed: Nemotron 3.5 Lightning (3B active)",
			nextStep: "This teaches the format, not the investigation: the tool use behind each report is not stored.",
		},
		{
			id: "summariser", title: "Summarise long sessions",
			what: "Compress a long conversation into the short summary an agent needs to carry on.",
			have: c.Summary, target: 500, forced: summaryStatus,
			model:    "Start from Gemma 4 E4B or Qwen3.5-9B with LoRA",
			nextStep: "Link each stored summary to the conversation it summarises.",
		},
		{
			id: "thai_assistant", title: "A Thai assistant in your own words",
			what: "Answers Thai requests the way you ask and the way you like them answered.",
			have: c.Thai, target: 3000,
			model:    "Start from Qwen3.5-9B or Gemma 4 12B with LoRA",
			nextStep: "Keep collecting, and import your ChatGPT and Gemini history.",
		},
		{
			id: "thai_ocr", title: "Read Thai text from images (OCR)",
			what: fmt.Sprintf("A small vision model that replaces paid OCR calls. The factory saw %d of them.", c.OCR),
			have: c.OCRPairs, target: 2000, forced: ocrStatus,
			model:    ocrModel,
			nextStep: ocrNext,
		},
		{
			id: "thai_stt", title: "Thai speech to text",
			what:     "Transcribe Thai speech and dialects without a paid service.",
			forced:   "missing",
			model:    "Start from Typhoon ASR Real-time (115M) or Typhoon Whisper Turbo; Typhoon Isan for the Isan dialect",
			nextStep: "Add audio clips together with their correct transcripts.",
		},
		{
			id: "coding_agent", title: "Replace your coding agent",
			what:     "A local model that edits code and runs tools the way Claude Code or Codex does.",
			forced:   "no",
			nextStep: "Tool calls are not stored, and no model you can host yourself matches these agents yet.",
		},
	}

	out := make([]Recommendation, 0, len(specs))
	for _, sp := range specs {
		status := sp.forced
		if status == "" {
			if sp.have >= sp.target {
				status = "ready"
			} else {
				status = "more"
			}
		}
		out = append(out, Recommendation{
			ID:       sp.id,
			Title:    sp.title,
			What:     sp.what,
			Have:     sp.have,
			Target:   sp.target,
			Status:   status,
			StatusEn: recommendationStatusLabels[status],
			Model:    sp.model,
			NextStep: sp.nextStep,
		})
	}
	return out
}

func extractRuneSnippet(text, lowerQuery string, beforeRunes, afterRunes int) (string, bool) {
	lowerText := strings.ToLower(text)
	byteIdx := strings.Index(lowerText, lowerQuery)
	if byteIdx < 0 {
		return "", false
	}
	runes := []rune(text)
	matchRuneStart := utf8.RuneCountInString(lowerText[:byteIdx])
	// Recompute exact rune offset on original text when lowercase expansion occurs.
	if matchRuneStart > len(runes) {
		matchRuneStart = len(runes)
	}
	start := max(0, matchRuneStart-beforeRunes)
	end := min(len(runes), matchRuneStart+afterRunes)
	return strings.Join(strings.Fields(string(runes[start:end])), " "), true
}

func truncateRunes(text string, maxRunes int) string {
	collapsed := strings.Join(strings.Fields(text), " ")
	runes := []rune(collapsed)
	if len(runes) <= maxRunes {
		return collapsed
	}
	return string(runes[:maxRunes])
}

// Search performs a reverse-chronological case-insensitive search across stored sessions.
func (s *Store) Search(ctx context.Context, query, sourceFilter string, limit int) ([]SearchHit, error) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" || !OwnerView(ctx) {
		return nil, nil
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 200 {
		limit = 200
	}
	cleanSource := strings.TrimSpace(sourceFilter)

	files, err := s.sessionFiles(true)
	if err != nil {
		return nil, err
	}
	folders, err := s.readExclusions()
	if err != nil {
		return nil, err
	}
	var hits []SearchHit
	for _, item := range files {
		src := filepath.Base(filepath.Dir(item.path))
		if cleanSource != "" && src != cleanSource {
			continue
		}
		recs, err := s.readStoredRecords(item.path, 0)
		if errors.Is(err, errStoreStorage) {
			return nil, err
		}
		if err != nil || sessionMatchesExclusion(recs, folders) {
			continue
		}
		for _, r := range recs {
			if holdsPatientData(r.Text) {
				r.Text = Redact(r.Text) // a held record is read whole; Search masks it, then checks, as before
			}
			// A session saved before the gate can still hold patient data that masking misses (a labelled name).
			if holdsPatientData(r.Text) {
				continue
			}
			snippet, ok := extractRuneSnippet(r.Text, q, 80, 200)
			if !ok {
				continue
			}
			ts := ""
			if r.TS != nil {
				ts = *r.TS
			}
			hits = append(hits, SearchHit{
				Source:  r.Source,
				Label:   NiceName(r.Source),
				Session: r.Session,
				TS:      ts,
				Role:    r.Role,
				Snippet: snippet,
			})
			if len(hits) >= limit {
				return hits, nil
			}
		}
	}
	return hits, nil
}

// ReadSession loads messages for a validated (source, session) pair under SessionsDir.
// A shared viewer gets os.ErrNotExist, so the owner's sessions neither show nor confirm they exist.
func (s *Store) ReadSession(ctx context.Context, source, session string, limit int) ([]Record, error) {
	if !OwnerView(ctx) {
		return nil, os.ErrNotExist
	}
	if source == "" || session == "" ||
		strings.ContainsAny(source, `/\`) || strings.ContainsAny(session, `/\`) ||
		strings.Contains(source, "..") || strings.Contains(session, "..") ||
		source != CleanName(source) || session != CleanName(session) {
		return nil, errors.New("invalid session identifier")
	}
	if limit <= 0 {
		limit = 200
	}
	target := filepath.Join(s.SessionsDir(), source, session+".jsonl")
	recs, err := s.readStoredRecords(target, limit)
	kept := recs[:0]
	for _, r := range recs {
		if holdsPatientData(r.Text) {
			r.Text = Redact(r.Text) // a held record is read whole; masked, then checked, as before
		}
		if !holdsPatientData(r.Text) { // same rule as Search
			kept = append(kept, r)
		}
	}
	return kept, err
}

// Overview computes the live store snapshot used by the Cream Ledger UI and CLI status.
// A shared viewer gets no session, training-pair or profile figures: they come from owner transcripts.
func (s *Store) Overview(ctx context.Context, cliBinary string) (Overview, error) {
	owner := OwnerView(ctx)
	media, err := s.storageFiles("media", "")
	if err != nil {
		return Overview{}, err
	}
	var files []fileWithMTime
	if owner {
		files, err = s.sessionFiles(true)
		if err != nil {
			return Overview{}, err
		}
	}
	perSource := make(map[string]*AgentSummary)
	totalMsgs := 0
	for _, f := range files {
		src := filepath.Base(filepath.Dir(f.path))
		ag, ok := perSource[src]
		if !ok {
			ag = &AgentSummary{
				Source: src,
				Label:  NiceName(src),
			}
			perSource[src] = ag
		}
		ag.Sessions++
		n, err := s.countStoredNewlines(f.path)
		if errors.Is(err, errStoreStorage) {
			return Overview{}, err
		}
		ag.Messages += n
		totalMsgs += n
	}

	agents := make([]AgentSummary, 0, len(perSource))
	for _, ag := range perSource {
		agents = append(agents, *ag)
	}
	sort.Slice(agents, func(i, j int) bool {
		if agents[i].Messages != agents[j].Messages {
			return agents[i].Messages > agents[j].Messages
		}
		return agents[i].Source < agents[j].Source
	})
	colorBySource := make(map[string]string, len(agents))
	for i := range agents {
		c := MachinePaints[i%len(MachinePaints)]
		agents[i].Color = c
		colorBySource[agents[i].Source] = c
	}

	recentLimit := min(25, len(files))
	recent := make([]RecentSession, 0, recentLimit)
	for _, f := range files[:recentLimit] {
		src := filepath.Base(filepath.Dir(f.path))
		sess := strings.TrimSuffix(filepath.Base(f.path), ".jsonl")
		snippet := "(no prompt)"
		file, err := s.openStoredFile(f.path)
		if errors.Is(err, errStoreStorage) {
			return Overview{}, err
		}
		if err != nil {
			continue
		}
		_ = scanJSONLLines(file, func(row map[string]any) bool {
			if row["role"] == "user" {
				if txt, ok := row["text"].(string); ok && strings.TrimSpace(txt) != "" {
					snippet = truncateRunes(txt, 160)
					return false
				}
			}
			return true
		})
		file.Close()
		recent = append(recent, RecentSession{
			Source:  src,
			Label:   NiceName(src),
			Session: sess,
			Color:   colorBySource[src],
			MTime:   int64(math.Round(float64(f.mtime) / 1e9)),
			Snippet: snippet,
		})
	}

	var trainPairs, briefPairs int
	trainErr, briefsErr := ErrOwnerOnly, ErrOwnerOnly
	var counts ProfileCounts
	if owner {
		trainPairs, trainErr = s.countStoredNewlines(s.TrainFile())
		briefPairs, briefsErr = s.countStoredNewlines(s.TrainBriefsFile())
		if errors.Is(trainErr, errStoreStorage) || errors.Is(briefsErr, errStoreStorage) {
			return Overview{}, errStoreStorage
		}
		var profBytes []byte
		profile, err := s.openStoredFile(s.ProfileFile())
		if err == nil {
			profBytes, err = io.ReadAll(profile)
			profile.Close()
			if err != nil {
				return Overview{}, errStoreStorage
			}
		} else if !os.IsNotExist(err) {
			return Overview{}, err
		}
		if json.Unmarshal(profBytes, &counts) != nil {
			counts, err = s.Profile()
			if err != nil {
				return Overview{}, err
			}
		}
	}

	return Overview{
		UpdatedAt:       time.Now().UTC().Format(time.RFC3339),
		Platform:        runtime.GOOS,
		StoreDir:        s.Root,
		Sessions:        len(files),
		Messages:        totalMsgs,
		Pairs:           trainPairs + briefPairs,
		TrainPairs:      trainPairs,
		BriefPairs:      briefPairs,
		SourcesCount:    len(agents),
		MediaCount:      len(media),
		Agents:          agents,
		Recent:          recent,
		Profile:         counts,
		Recommendations: Recommendations(counts, totalMsgs),
		Excluded:        s.Excluded(),
		MCPClients:      s.DetectMCPClients(cliBinary),
		TrainReady:      trainErr == nil && trainPairs > 0,
		BriefsReady:     briefsErr == nil && briefPairs > 0,
	}, nil
}

func (s *Store) countStoredNewlines(path string) (int, error) {
	f, err := s.openStoredFile(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	return scanNewlines(f)
}
