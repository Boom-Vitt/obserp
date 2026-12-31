// Package datafactory collects local AI agent transcripts, web exports, and
// OCR datasets into a private ~/.data-factory JSONL store with secret
// redaction, folder exclusions, training-pair export, and an MCP stdio server.
package datafactory

import (
	"bufio"
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

const (
	// StoreVersion matches Boom-Vitt/data-factory VERSION so existing stores stay compatible.
	StoreVersion = "2"
	// MaxMediaBytes caps a single pasted attachment decoded from transcript base64.
	MaxMediaBytes = 25_000_000
	// MaxImportZipBytes caps total decompressed bytes read from an imported archive.
	MaxImportZipBytes = 256 << 20
	// MaxJSONLLineBytes caps a single JSONL transcript line so malformed inputs cannot OOM.
	MaxJSONLLineBytes = 64 << 20
)

var (
	// shortcut: regex redacts common key shapes only; run gitleaks/trufflehog before sharing or training externally.
	secretValuePattern = regexp.MustCompile(
		`sk-[A-Za-z0-9_-]{20,}` +
			`|gh[pousr]_[A-Za-z0-9]{30,}` +
			`|github_pat_[A-Za-z0-9_]{30,}` +
			`|AKIA[0-9A-Z]{16}` +
			`|xox[baprs]-[A-Za-z0-9-]{10,}` +
			`|AIza[A-Za-z0-9_-]{35}` +
			`|eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}` +
			`|(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`,
	)
	bearerSecretPattern = regexp.MustCompile(`(?i)(\bbearer[ \t]+)[A-Za-z0-9._~+/-]{20,}=*`)
	harnessTagPattern   = regexp.MustCompile(`(?i)^\s*<[a-z]+[-_][a-z_-]+>`)
	cleanNamePattern    = regexp.MustCompile(`[^A-Za-z0-9_.-]`)
)

// MachinePaints provides deterministic enamel colors for the 3D factory floor.
var MachinePaints = []string{
	"#2f7d6b",
	"#2b5fa8",
	"#a63f2b",
	"#6a5a9c",
	"#b07a1e",
	"#1f7f8c",
	"#8a3f6b",
	"#55626e",
}

var sourceDisplayNames = map[string]string{
	"claude-code": "Claude Code",
	"codex":       "Codex",
	"gemini":      "Gemini CLI",
	"antigravity": "Antigravity",
	"chatgpt":     "ChatGPT",
	"claude-chat": "Claude chat",
	"grok":        "Grok",
	"cowork":      "Cowork",
	"obserp":      "obserp AI",
}

// Store owns serialized access to one data-factory directory (~/.data-factory).
type Store struct {
	Root            string
	mu              sync.Mutex
	embedMu         sync.Mutex
	embedWorker     *embeddingWorker
	embedLast       time.Time // end of the last batch, guarded by embedMu
	rerankMu        sync.Mutex
	rerankWorker    *embeddingWorker
	rerankLast      time.Time // guarded by rerankMu
	ocrMu           sync.Mutex
	ocrWorker       *embeddingWorker
	ocrLast         time.Time // guarded by ocrMu
	asrMu           sync.Mutex
	asrWorker       *embeddingWorker
	asrLast         time.Time // guarded by asrMu
	graphMu         sync.Mutex
	graphDB         *sql.DB
	graphDBInfo     os.FileInfo
	storageRootMu   sync.Mutex
	storageRoot     string
	storageRootInfo os.FileInfo
	storageRootErr  error
	casMu           sync.RWMutex
	casRoot         string
	casWriter       KnowledgeCASPutFunc
	casPurger       KnowledgeCASPurgeFunc
	// ReleaseIdleChat, set by the daemon, stops its chat server when no request holds it.
	ReleaseIdleChat func() bool
	// ReadMedia, set by the daemon, reads an image's text with the local OCR so the gate can screen it;
	// ok is false when no OCR can read it, and the bytes are then not stored. ctx ends with the sweep's budget.
	ReadMedia func(ctx context.Context, mediaType string, raw []byte) (text string, ok bool)
}

// DefaultStoreDir returns DATA_FACTORY_HOME if set, else ~/.data-factory.
func DefaultStoreDir() string {
	if env := strings.TrimSpace(os.Getenv("DATA_FACTORY_HOME")); env != "" {
		return expandTilde(env)
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ".data-factory"
	}
	return filepath.Join(home, ".data-factory")
}

// NewStore creates a Store rooted at root (or DefaultStoreDir when empty).
func NewStore(root string) *Store {
	trimmed := strings.TrimSpace(root)
	if trimmed == "" {
		trimmed = DefaultStoreDir()
	} else {
		trimmed = expandTilde(trimmed)
	}
	phiguard.ServerRoot(trimmed) // the store path is shown to staff; its digits are no patient ID (D3i)
	path, info, err := locateStoreRoot(trimmed)
	return &Store{Root: trimmed, storageRoot: path, storageRootInfo: info, storageRootErr: err}
}

func (s *Store) SessionsDir() string          { return filepath.Join(s.Root, "sessions") }
func (s *Store) MediaDir() string             { return filepath.Join(s.Root, "media") }
func (s *Store) OCRDir() string               { return filepath.Join(s.Root, "ocr") }
func (s *Store) KnowledgeDir() string         { return filepath.Join(s.Root, "knowledge") }
func (s *Store) ExcludeFile() string          { return filepath.Join(s.Root, "exclude.txt") }
func (s *Store) TrustedMLXModelsFile() string { return filepath.Join(s.Root, "trusted_mlx_models.txt") }
func (s *Store) TrustedMLXRuntimeFile() string {
	return filepath.Join(s.Root, "trusted_mlx_runtime.txt")
}

// MCPClientsFile lists, one per line, the MCP clientInfo names that may use the Data Factory tools.
func (s *Store) MCPClientsFile() string  { return filepath.Join(s.Root, "mcp_clients.txt") }
func (s *Store) ProfileFile() string     { return filepath.Join(s.Root, "profile.json") }
func (s *Store) VersionFile() string     { return filepath.Join(s.Root, "version") }
func (s *Store) TrainFile() string       { return filepath.Join(s.Root, "train.jsonl") }
func (s *Store) TrainBriefsFile() string { return filepath.Join(s.Root, "train_briefs.jsonl") }
func (s *Store) GraphDBFile() string     { return filepath.Join(s.Root, "graph_vector.db") }

// Close stops resident workers and closes the Graph-Vector SQLite handle.
func (s *Store) Close() error {
	for _, slot := range s.workerSlots() {
		slot.mu.Lock()
		stopWorker(slot.w)
		slot.mu.Unlock()
	}
	s.graphMu.Lock()
	defer s.graphMu.Unlock()
	if s.graphDB == nil {
		return nil
	}
	err := errors.Join(s.checkOpenGraphStorage(s.graphDBInfo), s.graphDB.Close())
	s.graphDB = nil
	s.graphDBInfo = nil
	return err
}

// Record is one canonical message line in sessions/<source>/<session>.jsonl.
type Record struct {
	Source  string   `json:"source"`
	Session string   `json:"session"`
	Role    string   `json:"role"`
	Text    string   `json:"text"`
	TS      *string  `json:"ts"`
	Model   *string  `json:"model"`
	CWD     *string  `json:"cwd"`
	Media   []string `json:"media,omitempty"`
}

// PastedMedia carries one base64 attachment extracted from a user message.
type PastedMedia struct {
	MediaType string
	Data      string
}

// ParsedMessage is a normalized message yielded by a transcript parser.
type ParsedMessage struct {
	Role  string
	Text  string
	TS    *string
	Model *string
	CWD   *string
	Media []PastedMedia
}

// CollectSourceStats summarizes collection counts for one agent source.
type CollectSourceStats struct {
	Source   string `json:"source"`
	Label    string `json:"label"`
	Found    int    `json:"found"`
	Updated  int    `json:"updated"`
	Messages int    `json:"messages"`
	// SkippedPatientData counts sessions the patient-data gate held; none of their text is kept.
	SkippedPatientData int `json:"skipped_patient_data"`
	// Failed counts transcripts that could not be read or saved.
	Failed int `json:"failed"`
	// MediaNotSaved counts pasted files not stored because they could not be read or screened for patient data.
	MediaNotSaved int `json:"media_not_saved"`
}

// CollectResult summarizes a local transcript sweep.
type CollectResult struct {
	ReReadAll bool                 `json:"reread_all"`
	Sources   []CollectSourceStats `json:"sources"`
	Export    ExportResult         `json:"export"`
}

// ImportResult summarizes a ChatGPT or Claude.ai export import.
type ImportResult struct {
	TotalConversations int `json:"total_conversations"`
	Imported           int `json:"imported"`
	Messages           int `json:"messages"`
	// SkippedPatientData counts conversations held back by phiguard.Check; none of their text is kept.
	SkippedPatientData int          `json:"skipped_patient_data"`
	MediaNotSaved      int          `json:"media_not_saved"`
	Export             ExportResult `json:"export"`
}

// OCRResult summarizes indexing an OCR image+text manifest folder.
type OCRResult struct {
	OutputFile  string `json:"output_file"`
	Total       int    `json:"total"`
	Train       int    `json:"train"`
	Val         int    `json:"val"`
	Test        int    `json:"test"`
	Missing     int    `json:"missing"`
	PatientData int    `json:"patient_data"`
}

// ExportResult summarizes train.jsonl and train_briefs.jsonl generation.
type ExportResult struct {
	Asked           int    `json:"asked"`
	Brief           int    `json:"brief"`
	Duplicate       int    `json:"duplicate"`
	Steer           int    `json:"steer"`
	Machine         int    `json:"machine"`
	Summary         int    `json:"summary"`
	OCR             int    `json:"ocr"`
	PatientData     int    `json:"patient_data"`
	TrainFile       string `json:"train_file"`
	TrainBriefsFile string `json:"train_briefs_file"`
}

// ExcludeResult summarizes updating exclude.txt and pruning stored sessions.
type ExcludeResult struct {
	Folder          string   `json:"folder,omitempty"`
	Removed         bool     `json:"removed,omitempty"`
	SessionsDeleted int      `json:"sessions_deleted"`
	MediaDeleted    int      `json:"media_deleted"`
	Excluded        []string `json:"excluded"`
}

// SearchHit is one matched message returned by Store.Search.
type SearchHit struct {
	Source  string `json:"source"`
	Label   string `json:"label"`
	Session string `json:"session"`
	TS      string `json:"ts,omitempty"`
	Role    string `json:"role"`
	Snippet string `json:"snippet"`
}

// ProfileCounts holds example counts by category for training readiness advice.
type ProfileCounts struct {
	Asked    int `json:"asked"`
	Thai     int `json:"thai"`
	Steer    int `json:"steer"`
	Brief    int `json:"brief"`
	Review   int `json:"review"`
	Summary  int `json:"summary"`
	OCR      int `json:"ocr"`
	OCRPairs int `json:"ocr_pairs"`
	OCRTest  int `json:"ocr_test"`
}

// Recommendation describes one fine-tuning or local AI capability readiness row.
type Recommendation struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	What     string `json:"what"`
	Have     int    `json:"have"`
	Target   int    `json:"target"`
	Status   string `json:"status"`
	StatusEn string `json:"status_label"`
	Model    string `json:"model"`
	NextStep string `json:"next_step"`
}

// AgentSummary holds per-agent totals for the UI table and 3D factory floor.
type AgentSummary struct {
	Source   string `json:"source"`
	Label    string `json:"label"`
	Sessions int    `json:"sessions"`
	Messages int    `json:"messages"`
	Color    string `json:"color"`
}

// RecentSession describes one recently updated conversation in the store.
type RecentSession struct {
	Source  string `json:"source"`
	Label   string `json:"label"`
	Session string `json:"session"`
	Color   string `json:"color"`
	MTime   int64  `json:"mtime"`
	Snippet string `json:"snippet"`
}

// MCPClientStatus reports whether an AI client is installed and wired to data-factory.
type MCPClientStatus struct {
	Name       string `json:"name"`
	Key        string `json:"key"`
	Installed  bool   `json:"installed"`
	Configured bool   `json:"configured"`
	Detail     string `json:"detail,omitempty"`
}

// MCPInstallResult reports the outcome of wiring one AI client to data-factory MCP.
type MCPInstallResult struct {
	Name      string `json:"name"`
	Key       string `json:"key"`
	Installed bool   `json:"installed"`
	Connected bool   `json:"connected"`
	Message   string `json:"message"`
}

// Overview is the complete state payload for the Cream Ledger Data Factory view.
type Overview struct {
	UpdatedAt       string            `json:"updated_at"`
	Platform        string            `json:"platform"`
	StoreDir        string            `json:"store_dir"`
	Sessions        int               `json:"sessions"`
	Messages        int               `json:"messages"`
	Pairs           int               `json:"pairs"`
	TrainPairs      int               `json:"train_pairs"`
	BriefPairs      int               `json:"brief_pairs"`
	SourcesCount    int               `json:"sources_count"`
	MediaCount      int               `json:"media_count"`
	Agents          []AgentSummary    `json:"agents"`
	Recent          []RecentSession   `json:"recent"`
	Profile         ProfileCounts     `json:"profile"`
	Recommendations []Recommendation  `json:"recommendations"`
	Excluded        []string          `json:"excluded"`
	MCPClients      []MCPClientStatus `json:"mcp_clients"`
	TrainReady      bool              `json:"train_ready"`
	BriefsReady     bool              `json:"briefs_ready"`
}

// CleanName sanitizes source/session identifiers into safe single filename components.
func CleanName(s string) string {
	cleaned := cleanNamePattern.ReplaceAllString(s, "-")
	cleaned = strings.Trim(cleaned, ".-")
	if len(cleaned) > 120 {
		cleaned = cleaned[:120]
	}
	if cleaned == "" {
		return "unknown"
	}
	return cleaned
}

// NiceName returns the human label for an agent source key.
func NiceName(source string) string {
	if label, ok := sourceDisplayNames[source]; ok {
		return label
	}
	return source
}

// Redact masks common credentials, then email addresses and labeled patient identifiers
// through phiguard. Masking does not decide what may be kept: phiguard.Check does.
func Redact(s string) string {
	out := secretValuePattern.ReplaceAllString(s, "[REDACTED]")
	out = bearerSecretPattern.ReplaceAllString(out, "${1}[REDACTED]")
	return phiguard.Redact(out)
}

// IsHarnessChatter reports whether a user-role string starts with a harness XML tag.
func IsHarnessChatter(text string) bool {
	return harnessTagPattern.MatchString(text)
}

// IsOrchestrationNoise reports whether text is agent orchestration, worker preamble,
// compaction handoff, or harness chatter that should stay out of domain role datasets.
func IsOrchestrationNoise(text string) bool {
	if strings.TrimSpace(text) == "" {
		return false
	}
	if IsHarnessChatter(text) {
		return true
	}
	lo := strings.ToLower(strings.Join(strings.Fields(text), " "))
	if machinePattern.MatchString(lo) {
		return true
	}
	for _, prefix := range []string{
		"this session is being continued",
		"the following is a <system_message>",
		"the following is a summary of the conversation",
	} {
		if strings.HasPrefix(lo, prefix) {
			return true
		}
	}
	for _, marker := range []string{
		"──── from:",
		"[reply: orca orchestration",
		"you are working inside orca",
		"you are a dispatched worker",
		"your coordinator's orca session id is:",
		"(worker_done) ────",
		"(status) ────",
		"(handoff) ────",
		"(question) ────",
		"(escalation) ────",
	} {
		if strings.Contains(lo, marker) {
			return true
		}
	}
	return strings.Contains(lo, "task id:") && strings.Contains(lo, "dispatch id:")
}

func expandTilde(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if path == "~" {
				return home
			}
			return filepath.Join(home, path[2:])
		}
	}
	return path
}

// readJSONLLines streams a JSONL file without fixed small-line limits so
// transcripts carrying pasted base64 images are parsed cleanly.
func readJSONLLines(path string, fn func(map[string]any) bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	return scanJSONLLines(f, fn)
}

func (s *Store) scanListedJSONL(file fileWithMTime, fn func(map[string]any) bool) error {
	f, err := s.openListedStorageFile(file)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := scanJSONLLines(f, fn); err != nil {
		return errStoreStorage
	}
	return nil
}

func scanJSONLLines(f *os.File, fn func(map[string]any) bool) error {
	reader := bufio.NewReaderSize(f, 64*1024)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 && len(line) <= MaxJSONLLineBytes {
			trimmed := strings.TrimSpace(string(line))
			if strings.HasPrefix(trimmed, "{") {
				var row map[string]any
				if jsonErr := json.Unmarshal([]byte(trimmed), &row); jsonErr == nil && row != nil {
					if !fn(row) {
						return nil
					}
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

// sessionMediaInventory reads only the fields needed for exclusion cleanup.
// An invalid row leaves the inventory incomplete, even if the owner can read
// other rows in the file.
func (s *Store) sessionMediaInventory(file fileWithMTime, folders []string) (matched bool, refs []string, err error) {
	f, err := s.openListedStorageFile(file)
	if err != nil {
		return false, nil, err
	}
	defer f.Close()

	reader := bufio.NewReaderSize(f, 64*1024)
	for {
		line, _, readErr := readBoundedLine(reader, MaxJSONLLineBytes)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return false, nil, errStoreStorage
		}
		if line = bytes.TrimSpace(line); len(line) > 0 {
			var row *struct {
				CWD   *string  `json:"cwd"`
				Media []string `json:"media"`
			}
			if err := json.Unmarshal(line, &row); err != nil || row == nil {
				return false, nil, errors.New("invalid JSONL in Data Factory session inventory")
			}
			matched = matched || row.CWD != nil && IsExcluded(*row.CWD, folders)
			refs = append(refs, row.Media...)
		}
		if errors.Is(readErr, io.EOF) {
			return matched, refs, nil
		}
	}
}

type jsonlStreamMeta struct {
	size   int64
	mtime  int64
	sha256 string
	rows   int
}

func readBoundedLine(reader *bufio.Reader, maxBytes int) ([]byte, int64, error) {
	var (
		buf   []byte
		total int64
	)
	for {
		frag, err := reader.ReadSlice('\n')
		total += int64(len(frag))
		if total > int64(maxBytes) {
			return nil, total, errors.New("JSONL line exceeds max size")
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			if len(buf) == 0 {
				return frag, total, err
			}
			buf = append(buf, frag...)
			return buf, total, err
		}
		buf = append(buf, frag...)
	}
}

// streamStrictJSONL opens path once, stats the open descriptor, and computes SHA-256 and
// byte size over the exact byte stream being strictly parsed into JSON objects.
func streamStrictJSONL(path string, fn func(rawLine []byte, row map[string]any) bool) (jsonlStreamMeta, error) {
	return streamStrictJSONLWithLimit(path, MaxJSONLLineBytes, fn)
}

// listOCRManifests keeps the existing OCR exclusions, including symbolic links
// and directories bearing a manifest name.
func (s *Store) listOCRManifests(excluded []string) ([]fileWithMTime, error) {
	root, err := s.openStorageRoot()
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	named, err := root.Lstat("ocr")
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, errStoreStorage
	}
	if named.Mode()&os.ModeSymlink != 0 || IsExcluded(filepath.Join(root.Name(), "ocr"), excluded) {
		return nil, nil
	}
	dir, err := openStorageDir(root, "ocr", named)
	if err != nil {
		return nil, errStoreStorage
	}
	defer dir.Close()
	files, err := listStorageDir(dir, s.OCRDir(), ".jsonl", excluded, true)
	sort.Slice(files, func(i, j int) bool { return files[i].path < files[j].path })
	return files, err
}

func (s *Store) ocrManifests(excluded []string) []string {
	files, _ := s.listOCRManifests(excluded)
	var paths []string
	for _, file := range files {
		paths = append(paths, file.path)
	}
	return paths
}

func (s *Store) streamListedJSONL(file fileWithMTime, fn func([]byte, map[string]any) bool) (jsonlStreamMeta, error) {
	f, err := s.openListedStorageFile(file)
	if err != nil {
		return jsonlStreamMeta{}, err
	}
	defer f.Close()
	meta, err := streamStrictJSONLFile(f, MaxJSONLLineBytes, fn)
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return meta, errStoreStorage
	}
	return meta, err
}

func streamStrictJSONLWithLimit(path string, maxLineBytes int, fn func(rawLine []byte, row map[string]any) bool) (jsonlStreamMeta, error) {
	// The store never makes links, so a named file that is one leads to data the listing did not check.
	if named, err := os.Lstat(path); err != nil {
		return jsonlStreamMeta{}, err
	} else if named.Mode()&os.ModeSymlink != 0 {
		return jsonlStreamMeta{}, errors.New("JSONL path must be a regular file, not a link")
	}
	f, err := os.Open(path)
	if err != nil {
		return jsonlStreamMeta{}, err
	}
	defer f.Close()

	return streamStrictJSONLFile(f, maxLineBytes, fn)
}

func streamStrictJSONLFile(f *os.File, maxLineBytes int, fn func([]byte, map[string]any) bool) (jsonlStreamMeta, error) {
	info, err := f.Stat()
	if err != nil {
		return jsonlStreamMeta{}, err
	}
	if !info.Mode().IsRegular() {
		return jsonlStreamMeta{}, errors.New("JSONL path must be a regular file")
	}

	hasher := sha256.New()
	var totalBytes int64
	reader := bufio.NewReaderSize(io.TeeReader(f, hasher), 64*1024)
	meta := jsonlStreamMeta{mtime: info.ModTime().Unix()}
	stoppedEarly := false
	for {
		line, lineBytes, readErr := readBoundedLine(reader, maxLineBytes)
		totalBytes += lineBytes
		meta.size = totalBytes
		if len(line) > 0 {
			if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
				var row map[string]any
				if jsonErr := json.Unmarshal(trimmed, &row); jsonErr != nil {
					return meta, jsonErr
				}
				if row == nil {
					return meta, errors.New("JSONL line must be an object")
				}
				meta.rows++
				if !fn(trimmed, row) {
					stoppedEarly = true
					break
				}
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return meta, readErr
		}
	}
	if !stoppedEarly && meta.rows == 0 {
		return meta, errors.New("empty JSONL file")
	}
	if !stoppedEarly {
		meta.sha256 = "file-sha256:" + hex.EncodeToString(hasher.Sum(nil))
	}
	return meta, nil
}

func readRecords(path string, limit int) ([]Record, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	return readSessionRecords(f, limit)
}

func readSessionRecords(f *os.File, limit int) ([]Record, error) {
	var recs []Record
	reader := bufio.NewReaderSize(f, 64*1024)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 && len(line) <= MaxJSONLLineBytes {
			trimmed := strings.TrimSpace(string(line))
			if strings.HasPrefix(trimmed, "{") {
				var rec Record
				if jsonErr := json.Unmarshal([]byte(trimmed), &rec); jsonErr == nil && rec.Role != "" {
					if !holdsPatientData(rec.Text) { // a held record stays whole, so every reader's Check still holds it
						rec.Text = Redact(rec.Text)
					}
					recs = append(recs, rec)
					if limit > 0 && len(recs) >= limit {
						return recs, nil
					}
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return recs, nil
			}
			return recs, err
		}
	}
}

func scanNewlines(f *os.File) (int, error) {
	buf := make([]byte, 32*1024)
	total := 0
	for {
		n, err := f.Read(buf)
		for i := 0; i < n; i++ {
			if buf[i] == '\n' {
				total++
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return total, nil
			}
			return total, err
		}
	}
}

func promptDigest(prompt string) [16]byte {
	collapsed := strings.ToLower(strings.Join(strings.Fields(prompt), " "))
	return md5.Sum([]byte(collapsed))
}
