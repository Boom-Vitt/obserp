package datafactory

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"hash/fnv"
	"io"
	"io/fs"
	"maps"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/Boom-Vitt/obserp/internal/localai"
	"github.com/google/uuid"
	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"
)

const (
	hashVecDim             = 256
	defaultPipeMaxDepth    = 8
	defaultPipeMaxFiles    = 250_000
	defaultPipeContentMax  = 64 * 1024
	defaultPipeMaxTextFile = 4_000
	maxChunkRunes          = 1200
	chunkOverlapRunes      = 150
	defaultContextBudget   = 3072
	maxKNNTargets          = 1200
)

var graphTextExts = map[string]bool{
	".go": true, ".ts": true, ".tsx": true, ".js": true, ".jsx": true,
	".py": true, ".dart": true, ".sql": true, ".swift": true, ".m": true,
	".rs": true, ".md": true, ".txt": true, ".json": true, ".yaml": true,
	".yml": true, ".toml": true, ".sh": true, ".csv": true, ".jsonl": true,
	".tsv": true, ".css": true, ".html": true,
}

// EmbedderFunc computes dense local embeddings (e.g. MLX, llama.cpp or vLLM /v1/embeddings).
type EmbedderFunc func(ctx context.Context, texts []string) (vecs [][]float32, model string, ok bool)

// GraphNode represents one indexed entity, chunk, community, session, or task memory inside graph_vector.db.
type GraphNode struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"` // "file" | "chunk" | "folder" | "community" | "session" | "agent" | "project" | "ocr" | "dataset" | "task" | "task_memory"
	Label     string    `json:"label"`
	Path      string    `json:"path,omitempty"`
	Source    string    `json:"source,omitempty"`
	Content   string    `json:"content,omitempty"`
	Summary   string    `json:"summary,omitempty"`
	MTime     int64     `json:"mtime,omitempty"`
	Size      int64     `json:"size,omitempty"`
	SHA256    string    `json:"sha256,omitempty"`
	TokenEst  int       `json:"token_est"`
	EmbedMode string    `json:"embed_mode"`
	Vec       []float32 `json:"-"`
	UpdatedAt string    `json:"updated_at"`
}

// GraphEdge represents a directed typed relation between two GraphNodes.
type GraphEdge struct {
	SrcID     string  `json:"src_id"`
	DstID     string  `json:"dst_id"`
	Relation  string  `json:"relation"` // "CONTAINS" | "BELONGS_TO" | "USES_AGENT" | "REFERENCES" | "SIMILAR_TO" | "CHECKPOINT_OF"
	Weight    float64 `json:"weight"`
	UpdatedAt string  `json:"updated_at"`
}

// CommunityHub summarizes one high-signal workspace or project community hub.
type CommunityHub struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Path      string `json:"path,omitempty"`
	NodeCount int    `json:"node_count"`
	Summary   string `json:"summary"`
}

// PipelineRun tracks progress and incremental delta metrics for one 5-stage indexing pass.
type PipelineRun struct {
	ID               string   `json:"id"`
	Status           string   `json:"status"` // "running" | "completed" | "paused" | "failed"
	Stage            string   `json:"stage"`  // "discover" | "chunk_graph" | "vector_index" | "community_link" | "summarize" | "done"
	Roots            []string `json:"roots"`
	TotalItems       int      `json:"total_items"`
	ProcessedItems   int      `json:"processed_items"`
	SkippedUnchanged int      `json:"skipped_unchanged"`
	// SkippedPatientData counts items phiguard.Check held back: never stored, indexed or sent to a model.
	SkippedPatientData int    `json:"skipped_patient_data"`
	NodesWritten       int    `json:"nodes_written"`
	EdgesWritten       int    `json:"edges_written"`
	VectorsIndexed     int    `json:"vectors_indexed"`
	EmbedMode          string `json:"embed_mode"`
	DurationMS         int64  `json:"duration_ms"`
	Error              string `json:"error,omitempty"`
	StartedAt          string `json:"started_at"`
	UpdatedAt          string `json:"updated_at"`
	FinishedAt         string `json:"finished_at,omitempty"`
	// owner is the share of the counters above that came from the owner's sessions; see forView.
	owner ownerCounts
}

// GraphStats summarizes the persistent Graph-Vector index state.
type GraphStats struct {
	DBPath         string          `json:"db_path"`
	DBBytes        int64           `json:"db_bytes"`
	TotalNodes     int             `json:"total_nodes"`
	TotalEdges     int             `json:"total_edges"`
	VectorsIndexed int             `json:"vectors_indexed"`
	EmbedMode      string          `json:"embed_mode"`
	NodesByKind    map[string]int  `json:"nodes_by_kind"`
	LastRun        *PipelineRun    `json:"last_run,omitempty"`
	TopCommunities []CommunityHub  `json:"top_communities"`
	TopEntities    []CommunityHub  `json:"top_entities,omitempty"`
	SampleEdges    []GraphEdgeView `json:"sample_edges,omitempty"`
}

// PipelineOptions configures the incremental Graph-Vector workflow pipeline.
type PipelineOptions struct {
	HomeDir             string
	Roots               []string
	MaxDepth            int
	MaxFiles            int
	MaxContentBytes     int64
	IncludeDisk         bool
	IncludeSessions     bool
	IncludeOCR          bool
	BuildSemanticLinks  bool
	SummarizeTopN       int
	ContextBudgetTokens int
	Embedder            EmbedderFunc
	SummarizeFunc       func(ctx context.Context, systemPrompt, userPrompt string) (string, error)
	OnProgress          func(PipelineRun)
}

// ContextPackOptions configures short-context hybrid Graph-Vector retrieval and token packing.
type ContextPackOptions struct {
	BudgetTokens int
	MaxHops      int
	SeedLimit    int
	IncludeKinds []string
	Embedder     EmbedderFunc
}

// GraphRetrievedNode is one ranked evidence node included in a budgeted ContextPack.
type GraphRetrievedNode struct {
	ID         string   `json:"id"`
	Kind       string   `json:"kind"`
	Label      string   `json:"label"`
	Path       string   `json:"path,omitempty"`
	Source     string   `json:"source,omitempty"`
	Snippet    string   `json:"snippet"`
	Score      float64  `json:"score"`
	MatchKinds []string `json:"match_kinds"`
	Hop        int      `json:"hop"`
	TokenEst   int      `json:"token_est"`
}

// GraphEdgeView renders one human-readable relationship triple connecting retrieved nodes.
type GraphEdgeView struct {
	SrcID    string  `json:"src_id"`
	SrcLabel string  `json:"src_label"`
	Relation string  `json:"relation"`
	DstID    string  `json:"dst_id"`
	DstLabel string  `json:"dst_label"`
	Weight   float64 `json:"weight"`
}

// ContextPack holds the strictly budgeted context assembled for short-context local models.
type ContextPack struct {
	Query           string               `json:"query"`
	BudgetTokens    int                  `json:"budget_tokens"`
	UsedTokens      int                  `json:"used_tokens"`
	EmbedMode       string               `json:"embed_mode"`
	VectorHits      int                  `json:"vector_hits"`
	FTSHits         int                  `json:"fts_hits"`
	GraphExpanded   int                  `json:"graph_expanded"`
	Nodes           []GraphRetrievedNode `json:"nodes"`
	Edges           []GraphEdgeView      `json:"edges"`
	FormattedPrompt string               `json:"formatted_prompt"`
	// held: the gate held a node or edge label before Redact masked it; packHoldsPatientData reads it.
	held bool
}

func newUniqueID(prefix string) string {
	var buf [6]byte
	_, _ = rand.Read(buf[:])
	// Base 36 time and an "r" before the hex: no run of 13 digits, which the gate reads as a national ID.
	return fmt.Sprintf("%s-%s-r%s", prefix, strconv.FormatInt(time.Now().UTC().UnixMilli(), 36), hex.EncodeToString(buf[:]))
}

func (s *Store) openGraphDB() (*sql.DB, error) {
	s.graphMu.Lock()
	defer s.graphMu.Unlock()

	root, rootInfo, err := s.checkedStorageRoot()
	if err != nil {
		return nil, err
	}
	absPath := filepath.Join(root, filepath.Base(s.GraphDBFile()))
	// SQLite accesses these names independently of the main database, including
	// on an already-open connection. Check them before creating or chmodding it.
	dbInfo, err := checkGraphFiles(absPath)
	if err != nil {
		return nil, err
	}
	if s.graphDB != nil {
		if dbInfo == nil || !os.SameFile(s.graphDBInfo, dbInfo) {
			return nil, errStoreStorage
		}
		return s.graphDB, nil
	}
	if rootInfo == nil {
		if err := phiguard.MkdirAll(root, "", 0o700); err != nil {
			return nil, errStoreStorage
		}
		var checked string
		checked, rootInfo, err = s.checkedStorageRoot()
		if err != nil || checked != root || rootInfo == nil {
			return nil, errStoreStorage
		}
	}
	// A private ancestor also protects legacy stores and SQLite-created WAL/SHM files.
	if runtime.GOOS != "windows" {
		for dir := root; rootInfo.Mode().Perm()&0o077 != 0; {
			parent := filepath.Dir(dir)
			if parent == dir {
				return nil, errors.New("graph storage requires a private directory (0700)")
			}
			dir = parent
			rootInfo, err = os.Stat(dir)
			if err != nil {
				return nil, errStoreStorage
			}
		}
	}
	file, err := phiguard.OpenFile(root, filepath.Base(absPath), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, errStoreStorage
	}
	openedInfo, statErr := file.Stat()
	dbInfo, err = checkGraphFiles(absPath)
	if statErr != nil || err != nil || dbInfo == nil || !os.SameFile(openedInfo, dbInfo) ||
		!singleStorageLink(absPath, file, openedInfo) {
		_ = file.Close()
		return nil, errStoreStorage
	}
	if err := file.Chmod(0o600); err != nil {
		_ = file.Close()
		return nil, errStoreStorage
	}
	if err := file.Close(); err != nil {
		return nil, errStoreStorage
	}
	u := (&url.URL{
		Scheme:   "file",
		Path:     filepath.ToSlash(absPath),
		RawQuery: "_pragma=busy_timeout(5000)&_txlock=immediate",
	}).String()

	// The driver can close pooled connections on its own. Start with the
	// implicit WAL checkpoint disabled and enable it only for a checked close.
	db, err := driver.Open(u, func(conn *sqlite3.Conn) error {
		if _, err := conn.Config(sqlite3.DBCONFIG_NO_CKPT_ON_CLOSE, true); err != nil {
			return err
		}
		return fts5.Register(conn)
	}, func(conn *sqlite3.Conn) error {
		unsafeStorage := s.checkOpenGraphStorage(dbInfo) != nil
		_, err := conn.Config(sqlite3.DBCONFIG_NO_CKPT_ON_CLOSE, unsafeStorage)
		return err
	})
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)

	var jm string
	_ = db.QueryRow(`PRAGMA journal_mode`).Scan(&jm)
	if !strings.EqualFold(jm, "wal") {
		// Retry brief lock contention when multiple processes switch a new DB from DELETE to WAL concurrently.
		for attempt := 0; attempt < 8; attempt++ {
			var pErr error
			if _, pErr = db.Exec(`PRAGMA journal_mode = WAL;`); pErr == nil {
				break
			}
			if !strings.Contains(pErr.Error(), "database is locked") || attempt == 7 {
				_ = db.Close()
				return nil, pErr
			}
			time.Sleep(time.Duration(10*(attempt+1)) * time.Millisecond)
		}
	}

	pragmas := []string{
		`PRAGMA synchronous = NORMAL;`,
		`PRAGMA foreign_keys = ON;`,
	}
	for _, p := range pragmas {
		if _, pErr := phiguard.Exec(context.Background(), db, p); pErr != nil {
			_ = db.Close()
			return nil, pErr
		}
	}

	schema := []string{
		`CREATE TABLE IF NOT EXISTS df_workspace (
			singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
			org_id TEXT NOT NULL,
			confirmed_roots_json TEXT NOT NULL DEFAULT '[]'
		)`,
		`CREATE TABLE IF NOT EXISTS gv_nodes (
			id TEXT PRIMARY KEY,
			kind TEXT NOT NULL,
			label TEXT NOT NULL,
			path TEXT NOT NULL DEFAULT '',
			source TEXT NOT NULL DEFAULT '',
			content TEXT NOT NULL DEFAULT '',
			summary TEXT NOT NULL DEFAULT '',
			mtime INTEGER NOT NULL DEFAULT 0,
			size INTEGER NOT NULL DEFAULT 0,
			sha256 TEXT NOT NULL DEFAULT '',
			token_est INTEGER NOT NULL DEFAULT 0,
			embed_mode TEXT NOT NULL DEFAULT '',
			embedding BLOB,
			updated_at TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_gv_nodes_kind ON gv_nodes(kind)`,
		`CREATE INDEX IF NOT EXISTS idx_gv_nodes_path ON gv_nodes(path)`,
		`CREATE TABLE IF NOT EXISTS gv_edges (
			src_id TEXT NOT NULL,
			dst_id TEXT NOT NULL,
			relation TEXT NOT NULL,
			weight REAL NOT NULL DEFAULT 1.0,
			updated_at TEXT NOT NULL,
			PRIMARY KEY(src_id, dst_id, relation)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_gv_edges_src ON gv_edges(src_id)`,
		`CREATE INDEX IF NOT EXISTS idx_gv_edges_dst ON gv_edges(dst_id)`,
		`CREATE VIRTUAL TABLE IF NOT EXISTS gv_fts USING fts5(node_id UNINDEXED, label, content, summary)`,
		`CREATE VIRTUAL TABLE IF NOT EXISTS gv_fts_owner USING fts5(node_id UNINDEXED, label, content, summary)`,
		`CREATE TABLE IF NOT EXISTS gv_pipeline_runs (
			id TEXT PRIMARY KEY,
			status TEXT NOT NULL,
			stage TEXT NOT NULL,
			roots_json TEXT NOT NULL DEFAULT '[]',
			total_items INTEGER NOT NULL DEFAULT 0,
			processed_items INTEGER NOT NULL DEFAULT 0,
			skipped_unchanged INTEGER NOT NULL DEFAULT 0,
			nodes_written INTEGER NOT NULL DEFAULT 0,
			edges_written INTEGER NOT NULL DEFAULT 0,
			vectors_indexed INTEGER NOT NULL DEFAULT 0,
			embed_mode TEXT NOT NULL DEFAULT 'hash256',
			duration_ms INTEGER NOT NULL DEFAULT 0,
			error TEXT NOT NULL DEFAULT '',
			started_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			finished_at TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE IF NOT EXISTS gv_tasks (
			id TEXT PRIMARY KEY,
			title TEXT NOT NULL,
			goal TEXT NOT NULL,
			status TEXT NOT NULL,
			model TEXT NOT NULL DEFAULT '',
			locale TEXT NOT NULL DEFAULT 'en',
			context_budget_tokens INTEGER NOT NULL DEFAULT 3072,
			current_step INTEGER NOT NULL DEFAULT 0,
			total_steps INTEGER NOT NULL DEFAULT 0,
			working_memory TEXT NOT NULL DEFAULT '',
			final_output TEXT NOT NULL DEFAULT '',
			error TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS gv_task_steps (
			id TEXT PRIMARY KEY,
			task_id TEXT NOT NULL,
			step_index INTEGER NOT NULL,
			title TEXT NOT NULL,
			query TEXT NOT NULL,
			status TEXT NOT NULL,
			context_tokens_used INTEGER NOT NULL DEFAULT 0,
			retrieved_nodes_json TEXT NOT NULL DEFAULT '[]',
			output TEXT NOT NULL DEFAULT '',
			error TEXT NOT NULL DEFAULT '',
			started_at TEXT NOT NULL DEFAULT '',
			finished_at TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_gv_task_steps_task ON gv_task_steps(task_id, step_index)`,
		`CREATE TABLE IF NOT EXISTS gv_bot_roles (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			domain TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			system_prompt TEXT NOT NULL,
			base_model TEXT NOT NULL DEFAULT '',
			active_model TEXT NOT NULL DEFAULT '',
			is_baseline INTEGER NOT NULL DEFAULT 0,
			filter_keywords_json TEXT NOT NULL DEFAULT '[]',
			graph_budget_tokens INTEGER NOT NULL DEFAULT 2048,
			temperature REAL NOT NULL DEFAULT 0.25,
			train_examples INTEGER NOT NULL DEFAULT 0,
			valid_examples INTEGER NOT NULL DEFAULT 0,
			feedback_count INTEGER NOT NULL DEFAULT 0,
			status TEXT NOT NULL DEFAULT 'ready',
			last_finetuned_at TEXT NOT NULL DEFAULT '',
			updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS gv_finetune_runs (
			id TEXT PRIMARY KEY,
			role_id TEXT NOT NULL,
			method TEXT NOT NULL,
			base_model TEXT NOT NULL,
			output_model TEXT NOT NULL,
			status TEXT NOT NULL,
			train_examples INTEGER NOT NULL DEFAULT 0,
			valid_examples INTEGER NOT NULL DEFAULT 0,
			dataset_dir TEXT NOT NULL DEFAULT '',
			artifact_path TEXT NOT NULL DEFAULT '',
			log_text TEXT NOT NULL DEFAULT '',
			error TEXT NOT NULL DEFAULT '',
			duration_ms INTEGER NOT NULL DEFAULT 0,
			started_at TEXT NOT NULL,
			finished_at TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE IF NOT EXISTS gv_benchmark_runs (
			id TEXT PRIMARY KEY,
			role_id TEXT NOT NULL,
			base_model TEXT NOT NULL,
			finetuned_model TEXT NOT NULL,
			sample_count INTEGER NOT NULL DEFAULT 0,
			report_json TEXT NOT NULL,
			created_at TEXT NOT NULL
		)`,
	}
	// Run DDL inside a single IMMEDIATE transaction so concurrent openers wait on busy_timeout cleanly.
	tx, err := db.Begin()
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	for _, stmt := range schema {
		if _, sErr := phiguard.Exec(context.Background(), tx, stmt); sErr != nil {
			_ = tx.Rollback()
			_ = db.Close()
			return nil, sErr
		}
	}
	if err := tx.Commit(); err != nil {
		_ = db.Close()
		return nil, err
	}

	hasConfirmedCol := false
	rows, pErr := db.Query(`PRAGMA table_info(df_workspace)`)
	if pErr != nil {
		_ = db.Close()
		return nil, pErr
	}
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull int
		var dflt sql.NullString
		var pk int
		if sErr := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); sErr == nil && name == "confirmed_roots_json" {
			hasConfirmedCol = true
		}
	}
	_ = rows.Close()
	if _, aErr := db.Exec(`ALTER TABLE gv_pipeline_runs ADD COLUMN skipped_patient_data INTEGER NOT NULL DEFAULT 0`); aErr != nil && !strings.Contains(aErr.Error(), "duplicate column") {
		_ = db.Close()
		return nil, aErr
	}
	for _, q := range []string{
		`ALTER TABLE gv_pipeline_runs ADD COLUMN owner_counts_json TEXT NOT NULL DEFAULT ''`,
		// Counts a shared viewer may read, built from shared sources only; the plain columns are the owner's.
		`ALTER TABLE gv_bot_roles ADD COLUMN shared_train_examples INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE gv_bot_roles ADD COLUMN shared_valid_examples INTEGER NOT NULL DEFAULT 0`,
		// Role metadata a shared viewer may read, written by shared builds only; the plain columns are the owner's.
		`ALTER TABLE gv_bot_roles ADD COLUMN shared_base_model TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE gv_bot_roles ADD COLUMN shared_status TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE gv_bot_roles ADD COLUMN shared_last_finetuned_at TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE gv_bot_roles ADD COLUMN shared_updated_at TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE gv_finetune_runs ADD COLUMN shared_view INTEGER NOT NULL DEFAULT 0`,
		// Owner uid of each confirmed folder when it was confirmed; a later owner change voids the confirmation.
		`ALTER TABLE df_workspace ADD COLUMN confirmed_root_owners_json TEXT NOT NULL DEFAULT '{}'`,
	} {
		if _, aErr := phiguard.Exec(context.Background(), db, q); aErr != nil && !strings.Contains(aErr.Error(), "duplicate column") {
			_ = db.Close()
			return nil, aErr
		}
	}
	// Role metadata a shared viewer reads comes from shared builds only. Roles from older builds hold owner tuning: before
	// the split the shared columns were empty, and the r4 upgrade filled them from the owner's columns and set
	// shared_updated_at, so that time proves nothing. Every role a build before schema version 1 left is re-derived once:
	// any trace of tuning (a tuned status, an active model, a fine-tune time) may come from owner records, so shared
	// viewers get no base and a plain status until a shared build runs, and the upgrade time instead of owner times.
	if mErr := migrateSharedRoleMeta(db); mErr != nil {
		_ = db.Close()
		return nil, mErr
	}
	// Graphs built before owner-only derivation was split may hold session-derived text under shared IDs.
	if lErr := markLegacyGraph(db); lErr != nil {
		_ = db.Close()
		return nil, lErr
	}
	if !hasConfirmedCol {
		if _, aErr := db.Exec(`ALTER TABLE df_workspace ADD COLUMN confirmed_roots_json TEXT NOT NULL DEFAULT '[]'`); aErr != nil {
			_ = db.Close()
			return nil, aErr
		}
	}

	s.graphDB = db
	s.graphDBInfo = dbInfo
	return db, nil
}

// BindWorkspace grants one workspace HTTP access to this machine-local corpus.
// Only the local CLI calls this. A second daemon or concurrent CLI cannot replace the binding.
func (s *Store) BindWorkspace(ctx context.Context, orgID string) error {
	id, err := uuid.Parse(orgID)
	if err != nil || id == uuid.Nil {
		return errors.New("expected a workspace UUID")
	}
	db, err := s.openGraphDB()
	if err != nil {
		return err
	}
	if _, err = phiguard.Exec(ctx, db, `INSERT INTO df_workspace(singleton,org_id) VALUES (1,?) ON CONFLICT(singleton) DO NOTHING`, id.String()); err != nil {
		return err
	}
	bound, err := s.BoundToWorkspace(ctx, id.String())
	if err == nil && !bound {
		return errors.New("this Data Factory is already bound to another workspace")
	}
	return err
}

func (s *Store) BoundToWorkspace(ctx context.Context, orgID string) (bool, error) {
	db, err := s.openGraphDB()
	if err != nil {
		return false, err
	}
	var bound bool
	err = db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM df_workspace WHERE singleton=1 AND org_id=?)`, strings.ToLower(orgID)).Scan(&bound)
	return bound, err
}

func (s *Store) rawConfirmedWorkspaceRoots(ctx context.Context) ([]string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	db, err := s.openGraphDB()
	if err != nil {
		return nil, err
	}
	var raw string
	err = db.QueryRowContext(ctx, `SELECT confirmed_roots_json FROM df_workspace WHERE singleton=1`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	var stored []string
	if strings.TrimSpace(raw) != "" {
		if jErr := json.Unmarshal([]byte(raw), &stored); jErr != nil {
			return nil, jErr
		}
	}
	if stored == nil {
		stored = []string{}
	}
	sort.Strings(stored)
	return stored, nil
}

// ConfirmedWorkspaceRoots returns the sorted list of non-excluded canonical scan folders confirmed on df_workspace.
func (s *Store) ConfirmedWorkspaceRoots(ctx context.Context) ([]string, error) {
	excluded, err := s.readExclusions()
	if err != nil {
		return nil, err
	}
	stored, err := s.rawConfirmedWorkspaceRoots(ctx)
	if err != nil {
		return nil, err
	}
	filtered := filterAllowedPaths(stored, excluded)
	if filtered == nil {
		filtered = []string{}
	}
	return filtered, nil
}

// ConfirmWorkspaceRoots validates and records explicit scan folders on df_workspace for subsequent pipeline runs.
func (s *Store) ConfirmWorkspaceRoots(ctx context.Context, roots []string) ([]string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(roots) == 0 {
		return nil, ErrScanRootsRequired
	}
	canonical := make([]string, 0, len(roots))
	for _, r := range roots {
		resolved, err := CanonicalScanRoot(r)
		if err != nil {
			return nil, err
		}
		canonical = append(canonical, resolved)
	}
	db, err := s.openGraphDB()
	if err != nil {
		return nil, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	var raw, rawOwners string
	err = tx.QueryRowContext(ctx, `SELECT confirmed_roots_json, confirmed_root_owners_json FROM df_workspace WHERE singleton=1`).Scan(&raw, &rawOwners)
	if errors.Is(err, sql.ErrNoRows) {
		_ = tx.Rollback()
		return nil, ErrWorkspaceNotBound
	}
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	var existing []string
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &existing)
	}
	owners := map[string]int{}
	_ = json.Unmarshal([]byte(rawOwners), &owners)
	// Stored folders stay as confirmed: re-resolving them here would confirm wherever they now point.
	seen := make(map[string]struct{}, len(existing)+len(canonical))
	for _, item := range existing {
		seen[item] = struct{}{}
	}
	for _, item := range canonical {
		seen[item] = struct{}{}
		if info, sErr := os.Stat(item); sErr == nil {
			if uid, ok := fileOwnerUID(info); ok {
				owners[item] = uid
			}
		}
	}
	merged := make([]string, 0, len(seen))
	for item := range seen {
		merged = append(merged, item)
	}
	sort.Strings(merged)
	encoded, err := json.Marshal(merged)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	encodedOwners, err := json.Marshal(owners)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	if _, err := phiguard.Exec(ctx, tx, `UPDATE df_workspace SET confirmed_roots_json=?, confirmed_root_owners_json=? WHERE singleton=1`, string(encoded), string(encodedOwners)); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return merged, nil
}

// RequireConfirmedRoots maps each requested folder to the confirmed folder it names and returns those
// still in place: same resolved path and owner as when confirmed. A missing or changed folder is skipped.
func (s *Store) RequireConfirmedRoots(ctx context.Context, requested []string) ([]string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(requested) == 0 {
		return nil, ErrScanRootsRequired
	}
	db, err := s.openGraphDB()
	if err != nil {
		return nil, err
	}
	var raw, rawOwners string
	err = db.QueryRowContext(ctx, `SELECT confirmed_roots_json, confirmed_root_owners_json FROM df_workspace WHERE singleton=1`).Scan(&raw, &rawOwners)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	var confirmed []string
	_ = json.Unmarshal([]byte(raw), &confirmed)
	owners := map[string]int{}
	_ = json.Unmarshal([]byte(rawOwners), &owners)
	allowed := make(map[string]struct{}, len(confirmed))
	for _, c := range confirmed {
		allowed[c] = struct{}{}
	}
	seenWant := make(map[string]struct{}, len(requested))
	want := make([]string, 0, len(requested))
	for _, r := range requested {
		key := filepath.Clean(strings.TrimSpace(r))
		if _, ok := allowed[key]; !ok {
			// Another spelling of a confirmed folder resolves to it; a folder a confirmed one now points at does not.
			resolved, cErr := CanonicalScanRoot(r)
			if cErr != nil {
				return nil, cErr
			}
			if _, ok := allowed[resolved]; !ok {
				return nil, ErrUnconfirmedScanRoot // the resolved folder is never named
			}
			key = resolved
		}
		if _, ok := seenWant[key]; ok {
			continue
		}
		seenWant[key] = struct{}{}
		if confirmedRootInPlace(key, owners) {
			want = append(want, key)
		}
	}
	if len(want) == 0 {
		return nil, ErrScanRootUnavailable
	}
	sort.Strings(want)
	return want, nil
}

// confirmedRootInPlace reports whether root still resolves to itself and keeps the owner it was confirmed
// with; a folder confirmed before owners were recorded must belong to root or the current user.
func confirmedRootInPlace(root string, owners map[string]int) bool {
	if resolved, err := CanonicalScanRoot(root); err != nil || resolved != root {
		return false
	}
	info, err := os.Stat(root)
	if err != nil {
		return false
	}
	uid, ok := fileOwnerUID(info)
	if !ok {
		return true
	}
	if want, recorded := owners[root]; recorded {
		return uid == want
	}
	return uid == 0 || uid == os.Getuid()
}

// RemoveConfirmedWorkspaceRoots removes explicit folders from df_workspace.confirmed_roots_json.
func (s *Store) RemoveConfirmedWorkspaceRoots(ctx context.Context, roots []string) ([]string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(roots) == 0 {
		return nil, ErrScanRootsRequired
	}
	drop := make(map[string]struct{}, len(roots)*2)
	addDropForms := func(raw string) error {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.IndexByte(trimmed, 0) >= 0 || !filepath.IsAbs(trimmed) {
			return errors.New("invalid workspace root")
		}
		clean := filepath.Clean(trimmed)
		drop[clean] = struct{}{}
		if resolved, err := filepath.EvalSymlinks(clean); err == nil {
			drop[filepath.Clean(resolved)] = struct{}{}
		} else if pResolved, pErr := filepath.EvalSymlinks(filepath.Dir(clean)); pErr == nil {
			drop[filepath.Join(filepath.Clean(pResolved), filepath.Base(clean))] = struct{}{}
		}
		return nil
	}
	for _, r := range roots {
		if err := addDropForms(r); err != nil {
			return nil, err
		}
	}
	db, err := s.openGraphDB()
	if err != nil {
		return nil, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	var raw string
	err = tx.QueryRowContext(ctx, `SELECT confirmed_roots_json FROM df_workspace WHERE singleton=1`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		_ = tx.Rollback()
		return nil, ErrWorkspaceNotBound
	}
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	var existing []string
	if strings.TrimSpace(raw) != "" {
		if jErr := json.Unmarshal([]byte(raw), &existing); jErr != nil {
			_ = tx.Rollback()
			return nil, jErr
		}
	}
	remaining := make([]string, 0, len(existing))
	for _, item := range existing {
		cleanItem := filepath.Clean(item)
		_, dropRaw := drop[item]
		_, dropClean := drop[cleanItem]
		dropResolved := false
		if resolved, rErr := filepath.EvalSymlinks(cleanItem); rErr == nil {
			_, dropResolved = drop[filepath.Clean(resolved)]
		}
		if dropRaw || dropClean || dropResolved {
			continue
		}
		remaining = append(remaining, item)
	}
	sort.Strings(remaining)
	encoded, err := json.Marshal(remaining)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	if _, err := phiguard.Exec(ctx, tx, `UPDATE df_workspace SET confirmed_roots_json=? WHERE singleton=1`, string(encoded)); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.ConfirmedWorkspaceRoots(ctx)
}

// testScanFSHook allows unit tests to assert that unconfirmed folders are never listed or read.
var testScanFSHook atomic.Pointer[func(op, path string)]

func recordScanFS(op, path string) {
	if fn := testScanFSHook.Load(); fn != nil && *fn != nil {
		(*fn)(op, path)
	}
}

// RecoverInterruptedJobs resets stale running pipeline/task records after an unexpected exit.
func (s *Store) RecoverInterruptedJobs(ctx context.Context) error {
	db, err := s.openGraphDB()
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := phiguard.Exec(ctx, db, `UPDATE gv_pipeline_runs SET status='paused', updated_at=?, finished_at=? WHERE status='running'`, now, now); err != nil {
		return err
	}
	if _, err := phiguard.Exec(ctx, db, `UPDATE gv_tasks SET status='paused', updated_at=? WHERE status='running'`, now); err != nil {
		return err
	}
	if _, err := phiguard.Exec(ctx, db, `UPDATE gv_task_steps SET status='pending' WHERE status='running'`); err != nil {
		return err
	}
	return nil
}

// tokenizeForGraph extracts Thai dictionary words, Unicode words, and code identifiers.
func tokenizeForGraph(text string) []string {
	lower := strings.ToLower(strings.TrimSpace(text))
	if lower == "" {
		return nil
	}
	seen := make(map[string]struct{}, 32)
	out := make([]string, 0, 32)
	add := func(tok string) {
		tok = strings.TrimSpace(tok)
		if tok == "" || utf8.RuneCountInString(tok) > 64 {
			return
		}
		if _, ok := seen[tok]; ok {
			return
		}
		seen[tok] = struct{}{}
		out = append(out, tok)
	}
	for _, w := range localai.LexicalWords(lower) {
		add(w)
	}
	for _, field := range strings.Fields(lower) {
		clean := strings.Trim(field, `"'()[]{}.,;:!?<>`)
		if utf8.RuneCountInString(clean) >= 2 && strings.ContainsAny(clean, "-_/.") {
			add(clean)
		}
	}
	return out
}

func accumulateHashedTerms(vec *[hashVecDim]float64, text string, weight float64) {
	lower := strings.ToLower(strings.TrimSpace(text))
	if lower == "" {
		return
	}
	tf := make(map[string]int, 32)
	for _, w := range localai.LexicalWords(lower) {
		tf[w]++
	}
	for _, field := range strings.Fields(lower) {
		clean := strings.Trim(field, `"'()[]{}.,;:!?<>`)
		if utf8.RuneCountInString(clean) >= 2 && strings.ContainsAny(clean, "-_/.") {
			tf[clean]++
		}
	}

	hashInto := func(tok string, w float64) {
		h := fnv.New64a()
		_, _ = h.Write([]byte(tok))
		sum := h.Sum64()
		bucket := int(sum % hashVecDim)
		sign := 1.0
		if (sum >> 63) == 1 {
			sign = -1.0
		}
		vec[bucket] += sign * w
	}

	for tok, cnt := range tf {
		tfW := weight * (1.0 + math.Log(float64(cnt)))
		hashInto(tok, tfW)
		runes := []rune(tok)
		if len(runes) >= 4 && len(runes) <= 32 {
			subW := weight * 0.35
			for i := 0; i <= len(runes)-3; i++ {
				hashInto(string(runes[i:i+3]), subW)
			}
		}
	}
}

// ComputeHashVector creates a normalized 256-dim signed FNV-1a feature vector supporting Thai, English, and code identifiers.
func ComputeHashVector(label, text string) []float32 {
	var raw [hashVecDim]float64
	accumulateHashedTerms(&raw, label, 2.0)
	accumulateHashedTerms(&raw, text, 1.0)
	var normSq float64
	for _, v := range raw {
		normSq += v * v
	}
	out := make([]float32, hashVecDim)
	if normSq <= 0 {
		return out
	}
	invNorm := 1.0 / math.Sqrt(normSq)
	for i, v := range raw {
		out[i] = float32(v * invNorm)
	}
	return out
}

func normalizeVec32(vec []float32) []float32 {
	if len(vec) == 0 {
		return nil
	}
	var normSq float64
	for _, v := range vec {
		fv := float64(v)
		normSq += fv * fv
	}
	out := make([]float32, len(vec))
	if normSq <= 0 {
		copy(out, vec)
		return out
	}
	invNorm := 1.0 / math.Sqrt(normSq)
	for i, v := range vec {
		out[i] = float32(float64(v) * invNorm)
	}
	return out
}

func dotProduct32(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var sum float64
	for i := range a {
		sum += float64(a[i]) * float64(b[i])
	}
	return sum
}

// embedSnippet is the text a node sends to the embedder: label, summary and the first 900 runes of content.
func embedSnippet(n GraphNode) string {
	snippet := n.Label + "\n" + n.Summary
	if n.Content != "" {
		cRunes := []rune(n.Content)
		if len(cRunes) > 900 {
			cRunes = cRunes[:900]
		}
		snippet += "\n" + string(cRunes)
	}
	return snippet
}

func encodeFloat32Vec(vec []float32) []byte {
	if len(vec) == 0 {
		return nil
	}
	buf := make([]byte, len(vec)*4)
	for i, v := range vec {
		binary.LittleEndian.PutUint32(buf[i*4:(i+1)*4], math.Float32bits(v))
	}
	return buf
}

func decodeFloat32Vec(raw []byte) []float32 {
	if len(raw) == 0 || len(raw)%4 != 0 {
		return nil
	}
	n := len(raw) / 4
	out := make([]float32, n)
	for i := 0; i < n; i++ {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[i*4 : (i+1)*4]))
	}
	return out
}

func ftsSummaryText(label, content, summary string) string {
	joined := label + " " + content + " " + summary
	if !thaiRunePattern.MatchString(joined) {
		return summary
	}
	toks := tokenizeForGraph(joined)
	if len(toks) > 48 {
		toks = toks[:48]
	}
	out := summary + "\n" + strings.Join(toks, " ")
	if summary == "" {
		out = strings.Join(toks, " ")
	}
	// Splitting a Thai label off its number ("เลขประจำตัวผู้เสียภาษี 31099…") can leave a bare ID-shaped
	// number; the search row then keeps the text as written, which the node already passed.
	if holdsPatientData(out) && !holdsPatientData(summary) {
		return summary
	}
	return out
}

func splitTextChunks(text string, maxRunes, overlap, maxChunks int) []string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) == 0 {
		return nil
	}
	if maxRunes <= 0 {
		maxRunes = maxChunkRunes
	}
	if overlap < 0 || overlap >= maxRunes {
		overlap = chunkOverlapRunes
	}
	if maxChunks <= 0 {
		maxChunks = 8
	}
	var chunks []string
	start := 0
	for start < len(runes) && len(chunks) < maxChunks {
		end := start + maxRunes
		if end > len(runes) {
			end = len(runes)
		}
		chunk := strings.TrimSpace(string(runes[start:end]))
		if chunk != "" {
			chunks = append(chunks, chunk)
		}
		if end >= len(runes) {
			break
		}
		next := end - overlap
		if next <= start {
			next = end
		}
		start = next
	}
	return chunks
}

func extractFileSummary(name, text string) string {
	lines := strings.Split(text, "\n")
	var picks []string
	for _, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if len(picks) < 3 ||
			strings.HasPrefix(trimmed, "#") ||
			strings.HasPrefix(trimmed, "package ") ||
			strings.HasPrefix(trimmed, "func ") ||
			strings.HasPrefix(trimmed, "type ") ||
			strings.HasPrefix(trimmed, "export ") ||
			strings.HasPrefix(trimmed, "class ") ||
			strings.HasPrefix(trimmed, "def ") ||
			strings.HasPrefix(trimmed, "CREATE TABLE") {
			if len([]rune(trimmed)) > 140 {
				trimmed = string([]rune(trimmed)[:140]) + "..."
			}
			picks = append(picks, trimmed)
			if len(picks) >= 8 {
				break
			}
		}
	}
	if len(picks) == 0 {
		return name
	}
	return name + " | " + strings.Join(picks, " ; ")
}

func bucketForDiskPath(p, rootClean, rootSlash string, useChildrenAsBuckets bool) (string, string) {
	bucketPath := rootClean
	bucketName := filepath.Base(rootClean)
	if useChildrenAsBuckets {
		if rel, err := filepath.Rel(rootClean, p); err == nil {
			parts := strings.Split(filepath.ToSlash(rel), "/")
			if len(parts) > 1 && parts[0] != "" {
				bucketName = parts[0]
				bucketPath = filepath.Join(rootClean, parts[0])
			}
		}
	} else if strings.HasPrefix(filepath.ToSlash(p), rootSlash+"/projects/") {
		if rel, err := filepath.Rel(filepath.Join(rootClean, "projects"), p); err == nil {
			parts := strings.Split(filepath.ToSlash(rel), "/")
			if len(parts) > 1 && parts[0] != "" {
				bucketName = filepath.Base(rootClean) + "/" + parts[0]
				bucketPath = filepath.Join(rootClean, "projects", parts[0])
			}
		}
	}
	return bucketName, bucketPath
}

func shortSHA256(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

// reDigestNodeID matches a node ID built only from a fixed prefix and a shortSHA256 digest (plus a chunk number).
var reDigestNodeID = regexp.MustCompile(`^(?:owner:)?(?:chunk:)?(?:file|dataset|folder|community|community:cat|entity:[a-z]+):[0-9a-f]{16}(?::[0-9]{1,6})?$`)

// gateNodeID is a node ID as the patient gate reads it. A digest ID holds no caller text, but about one
// digest in 5,000 holds a 13-digit run that passes the national-ID checksum, so it goes to the gate as
// opaque; an ID that carries a name (session, OCR, agent, project) is still screened.
func gateNodeID(id string) any {
	if reDigestNodeID.MatchString(id) {
		return phiguard.OpaqueText(id)
	}
	return id
}

// gateNodeIDs is gateNodeID for each ID, as query args.
func gateNodeIDs(ids []string) []any {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = gateNodeID(id)
	}
	return args
}

func upsertPipelineRun(ctx context.Context, db *sql.DB, run PipelineRun, cb func(PipelineRun)) {
	run.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	rootsRaw, _ := json.Marshal(run.Roots)
	ownerRaw, _ := json.Marshal(run.owner)
	_, _ = phiguard.Exec(ctx, db, `
		INSERT INTO gv_pipeline_runs(
			id, status, stage, roots_json, total_items, processed_items,
			skipped_unchanged, nodes_written, edges_written, vectors_indexed,
			embed_mode, duration_ms, error, started_at, updated_at, finished_at,
			skipped_patient_data, owner_counts_json
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			status=excluded.status, stage=excluded.stage, roots_json=excluded.roots_json,
			total_items=excluded.total_items, processed_items=excluded.processed_items,
			skipped_unchanged=excluded.skipped_unchanged, nodes_written=excluded.nodes_written,
			edges_written=excluded.edges_written, vectors_indexed=excluded.vectors_indexed,
			embed_mode=excluded.embed_mode, duration_ms=excluded.duration_ms,
			error=excluded.error, updated_at=excluded.updated_at, finished_at=excluded.finished_at,
			skipped_patient_data=excluded.skipped_patient_data, owner_counts_json=excluded.owner_counts_json`,
		run.ID, run.Status, run.Stage, string(rootsRaw), run.TotalItems, run.ProcessedItems,
		run.SkippedUnchanged, run.NodesWritten, run.EdgesWritten, run.VectorsIndexed,
		run.EmbedMode, run.DurationMS, run.Error, run.StartedAt, run.UpdatedAt, run.FinishedAt,
		run.SkippedPatientData, string(ownerRaw),
	)
	if cb != nil {
		cb(run.forView(ctx))
	}
}

func flushNodesBatch(ctx context.Context, db *sql.DB, nodes []GraphNode) error {
	if len(nodes) == 0 {
		return nil
	}
	const batchSize = 500
	for start := 0; start < len(nodes); start += batchSize {
		end := min(len(nodes), start+batchSize)
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		stmtNode, err := phiguard.Prepare(ctx, tx, `
			INSERT INTO gv_nodes(id, kind, label, path, source, content, summary, mtime, size, sha256, token_est, embed_mode, embedding, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				kind=excluded.kind, label=excluded.label, path=excluded.path, source=excluded.source,
				content=excluded.content, summary=excluded.summary, mtime=excluded.mtime, size=excluded.size,
				sha256=excluded.sha256, token_est=excluded.token_est, embed_mode=excluded.embed_mode,
				embedding=excluded.embedding, updated_at=excluded.updated_at, owner_legacy=0`)
		if err != nil {
			_ = tx.Rollback()
			return err
		}
		for _, n := range nodes[start:end] {
			blob := phiguard.Opaque(encodeFloat32Vec(n.Vec))
			if _, e := stmtNode.Exec(ctx, gateNodeID(n.ID), n.Kind, n.Label, n.Path, n.Source, n.Content, n.Summary, n.MTime, n.Size, phiguard.OpaqueText(n.SHA256), n.TokenEst, n.EmbedMode, blob, n.UpdatedAt); e != nil {
				_ = stmtNode.Close()
				_ = tx.Rollback()
				return e
			}
			if e := writeFTS(ctx, tx, n.ID, n.Kind, n.Label, n.Content, ftsSummaryText(n.Label, n.Content, n.Summary)); e != nil {
				_ = stmtNode.Close()
				_ = tx.Rollback()
				return e
			}
		}
		_ = stmtNode.Close()
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func flushEdgesBatch(ctx context.Context, db *sql.DB, edges []GraphEdge) error {
	if len(edges) == 0 {
		return nil
	}
	const batchSize = 500
	for start := 0; start < len(edges); start += batchSize {
		end := min(len(edges), start+batchSize)
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		stmt, err := phiguard.Prepare(ctx, tx, `
			INSERT INTO gv_edges(src_id, dst_id, relation, weight, updated_at)
			VALUES (?, ?, ?, ?, ?)
			ON CONFLICT(src_id, dst_id, relation) DO UPDATE SET
				weight=excluded.weight, updated_at=excluded.updated_at, owner_legacy=0`)
		if err != nil {
			_ = tx.Rollback()
			return err
		}
		for _, ed := range edges[start:end] {
			if _, e := stmt.Exec(ctx, gateNodeID(ed.SrcID), gateNodeID(ed.DstID), ed.Relation, ed.Weight, ed.UpdatedAt); e != nil {
				_ = stmt.Close()
				_ = tx.Rollback()
				return e
			}
		}
		_ = stmt.Close()
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// RunWorkflowPipeline executes the 5-stage incremental Graph-Vector indexing pipeline
// across local workspace files, agent sessions, and OCR manifests.
func (s *Store) RunWorkflowPipeline(ctx context.Context, opts PipelineOptions) (PipelineRun, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	db, err := s.openGraphDB()
	if err != nil {
		return PipelineRun{}, err
	}

	started := time.Now()
	maxDepth := opts.MaxDepth
	if maxDepth <= 0 {
		maxDepth = defaultPipeMaxDepth
	}
	maxFiles := opts.MaxFiles
	if maxFiles <= 0 {
		maxFiles = defaultPipeMaxFiles
	}
	maxContent := opts.MaxContentBytes
	if maxContent <= 0 {
		maxContent = defaultPipeContentMax
	}
	includeDisk := opts.IncludeDisk
	includeSessions := opts.IncludeSessions
	includeOCR := opts.IncludeOCR
	if !includeDisk && !includeSessions && !includeOCR {
		includeDisk = true
		includeSessions = true
		includeOCR = true
	}

	excluded, err := s.readExclusions()
	if err != nil {
		return PipelineRun{}, err
	}
	if len(excluded) > 0 {
		if pErr := s.pruneExcludedGraphNodes(excluded); pErr != nil {
			return PipelineRun{}, pErr
		}
	}
	// The disk scan also skips owner-only folders; they stay out of the prune above, which matches by text too.
	skip := s.sharedScanSkip(opts.HomeDir, excluded)
	roots := []string{}
	if includeDisk || len(opts.Roots) > 0 {
		confirmedRoots, rErr := s.RequireConfirmedRoots(ctx, opts.Roots)
		if rErr != nil {
			return PipelineRun{}, rErr
		}
		roots = slices.DeleteFunc(filterAllowedPaths(confirmedRoots, excluded), skip) // confirmed roots are canonical
	}
	// A file or folder deleted since the last run leaves the graph the same way an excluded one does.
	if gone, gErr := missingGraphPaths(ctx, db, roots); gErr != nil {
		return PipelineRun{}, gErr
	} else if len(gone) > 0 {
		if pErr := s.pruneExcludedGraphNodes(gone); pErr != nil {
			return PipelineRun{}, pErr
		}
	}

	run := PipelineRun{
		ID:        newUniqueID("pipe"),
		Status:    "running",
		Stage:     "discover",
		Roots:     slices.DeleteFunc(slices.Clone(roots), pathHoldsPatientData), // a folder name is content
		EmbedMode: "hash256",
		StartedAt: started.UTC().Format(time.RFC3339),
		owner:     ownerCounts{HeldOwnerNodes: true},
	}
	upsertPipelineRun(ctx, db, run, opts.OnProgress)

	finishErr := func(stageErr error) (PipelineRun, error) {
		if curExcl, exErr := s.readExclusions(); exErr == nil {
			run.Roots = filterAllowedPaths(run.Roots, curExcl)
		} else {
			run.Roots = []string{}
		}
		run.DurationMS = time.Since(started).Milliseconds()
		run.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		if errors.Is(stageErr, context.Canceled) || errors.Is(stageErr, context.DeadlineExceeded) || ctx.Err() != nil {
			run.Status = "paused"
			run.Error = "paused: " + stageErr.Error()
		} else {
			run.Status = "failed"
			run.Error = stageErr.Error()
		}
		upsertPipelineRun(context.WithoutCancel(ctx), db, run, opts.OnProgress)
		return run.forView(ctx), stageErr
	}

	type existingMeta struct {
		kind      string
		label     string
		path      string
		mtime     int64
		size      int64
		embedMode string
		sha256    string
		legacy    bool // written before the owner-only split: rebuild it instead of skipping
	}
	existing := make(map[string]existingMeta, 4096)
	policyByCode := make(map[string]thaiPolicyRef)
	if rows, qErr := db.QueryContext(ctx, `SELECT id, kind, label, path, mtime, size, embed_mode, sha256, owner_legacy FROM gv_nodes`); qErr == nil {
		for rows.Next() {
			var id, kind, lbl, p, em, sha string
			var mt, sz int64
			var legacy bool
			if rows.Scan(&id, &kind, &lbl, &p, &mt, &sz, &em, &sha, &legacy) == nil {
				existing[id] = existingMeta{kind: kind, label: lbl, path: p, mtime: mt, size: sz, embedMode: em, sha256: sha, legacy: legacy}
				if kind == "file" {
					baseName := filepath.Base(p)
					if strings.HasPrefix(strings.ToUpper(baseName), "HDG-") && strings.HasSuffix(strings.ToLower(baseName), ".md") && lbl != baseName {
						code := strings.ToUpper(baseName[4 : len(baseName)-3])
						registerThaiPolicy(policyByCode, thaiPolicyRef{Code: code, Title: lbl, NodeID: id})
					}
				}
			}
		}
		_ = rows.Close()
	}

	type discoveredFile struct {
		path       string
		info       fs.FileInfo
		name       string
		ext        string
		size       int64
		mtime      int64
		bucketName string
		bucketPath string
		isText     bool
		isDataset  bool
		isWeight   bool
		isPDF      bool
	}
	type bucketAgg struct {
		id             string
		name           string
		path           string
		files          int
		structuredDocs int
		bytes          int64
		code           int
		datasets       int
		images         int
		pdfs           int
		audio          int
		weights        int
		langs          map[string]int
		dirty          bool
	}

	bucketMap := make(map[string]*bucketAgg)
	var diskFiles []discoveredFile

	// Stage 1: Discover (bounded parallel file tree walk + session/OCR enumeration).
	if includeDisk && len(roots) > 0 {
		type walkTask struct {
			walkPath     string
			rootClean    string
			rootSlash    string
			useChildren  bool
			initialDepth int
		}
		var tasks []walkTask
		var topFiles []discoveredFile

		for _, r := range roots {
			rootClean := filepath.Clean(r)
			rootSlash := filepath.ToSlash(rootClean)
			useChildren := len(roots) > 0
			recordScanFS("readdir", rootClean)
			entries, rErr := os.ReadDir(rootClean)
			if rErr != nil {
				continue
			}
			for _, ent := range entries {
				name := ent.Name()
				full := filepath.Join(rootClean, name)
				if skip(full) || ent.Type()&os.ModeSymlink != 0 {
					continue
				}
				if ent.IsDir() {
					if shouldSkipDirName(name) {
						continue
					}
					tasks = append(tasks, walkTask{
						walkPath:     full,
						rootClean:    rootClean,
						rootSlash:    rootSlash,
						useChildren:  useChildren,
						initialDepth: 1,
					})
					continue
				}
				info, iErr := ent.Info()
				if iErr != nil || !info.Mode().IsRegular() {
					continue
				}
				ext := strings.ToLower(filepath.Ext(name))
				bName, bPath := bucketForDiskPath(full, rootClean, rootSlash, useChildren)
				topFiles = append(topFiles, discoveredFile{
					path: full, info: info, name: name, ext: ext, size: info.Size(), mtime: info.ModTime().Unix(),
					bucketName: bName, bucketPath: bPath,
					isText: graphTextExts[ext], isDataset: datasetExts[ext], isWeight: weightExts[ext], isPDF: ext == ".pdf",
				})
			}
		}

		workers := min(8, max(2, runtime.NumCPU()))
		if len(tasks) < workers && len(tasks) > 0 {
			workers = len(tasks)
		}
		var filesCount atomic.Int64
		filesCount.Store(int64(len(topFiles)))
		taskCh := make(chan walkTask, len(tasks))
		for _, t := range tasks {
			taskCh <- t
		}
		close(taskCh)

		var mu sync.Mutex
		localBuckets := make(map[string]*bucketAgg)
		addToBucket := func(df discoveredFile) {
			bID := "folder:" + shortSHA256(df.bucketPath)
			b, ok := localBuckets[bID]
			if !ok {
				b = &bucketAgg{id: bID, name: df.bucketName, path: df.bucketPath, langs: make(map[string]int)}
				localBuckets[bID] = b
			}
			b.files++
			b.bytes += df.size
			if lang, ok := codeLangExt[df.ext]; ok {
				b.code++
				b.langs[lang]++
			}
			if df.isDataset {
				b.datasets++
			}
			if imageExts[df.ext] {
				b.images++
			}
			if df.isPDF {
				b.pdfs++
			}
			if audioExts[df.ext] {
				b.audio++
			}
			if df.isWeight {
				b.weights++
			}
		}
		for _, tf := range topFiles {
			addToBucket(tf)
			if tf.isText || tf.isDataset || tf.isWeight || tf.isPDF {
				diskFiles = append(diskFiles, tf)
			}
		}

		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				var batch []discoveredFile
				localB := make(map[string]*bucketAgg)
				for task := range taskCh {
					if ctx.Err() != nil || filesCount.Load() >= int64(maxFiles) {
						return
					}
					recordScanFS("walkdir", task.walkPath)
					_ = filepath.WalkDir(task.walkPath, func(p string, d fs.DirEntry, wErr error) error {
						recordScanFS("walk", p)
						if wErr != nil {
							if d != nil && d.IsDir() {
								return filepath.SkipDir
							}
							return nil
						}
						if ctx.Err() != nil || filesCount.Load() >= int64(maxFiles) {
							return filepath.SkipAll
						}
						if d.IsDir() {
							if p != task.walkPath && (shouldSkipDirName(d.Name()) || skip(p)) {
								return filepath.SkipDir
							}
							rel, _ := filepath.Rel(task.rootClean, p)
							depth := strings.Count(filepath.ToSlash(rel), "/") + 1
							if depth > maxDepth {
								return filepath.SkipDir
							}
							return nil
						}
						if skip(p) || d.Type()&os.ModeSymlink != 0 {
							return nil
						}
						if filesCount.Add(1) > int64(maxFiles) {
							return filepath.SkipAll
						}
						info, iErr := d.Info()
						if iErr != nil || !info.Mode().IsRegular() {
							return nil
						}
						ext := strings.ToLower(filepath.Ext(d.Name()))
						bName, bPath := bucketForDiskPath(p, task.rootClean, task.rootSlash, task.useChildren)
						df := discoveredFile{
							path: p, info: info, name: d.Name(), ext: ext, size: info.Size(), mtime: info.ModTime().Unix(),
							bucketName: bName, bucketPath: bPath,
							isText: graphTextExts[ext], isDataset: datasetExts[ext], isWeight: weightExts[ext], isPDF: ext == ".pdf",
						}
						bID := "folder:" + shortSHA256(bPath)
						b, ok := localB[bID]
						if !ok {
							b = &bucketAgg{id: bID, name: bName, path: bPath, langs: make(map[string]int)}
							localB[bID] = b
						}
						b.files++
						b.bytes += df.size
						if lang, ok := codeLangExt[ext]; ok {
							b.code++
							b.langs[lang]++
						}
						if df.isDataset {
							b.datasets++
						}
						if imageExts[ext] {
							b.images++
						}
						if df.isPDF {
							b.pdfs++
						}
						if audioExts[ext] {
							b.audio++
						}
						if df.isWeight {
							b.weights++
						}
						if df.isText || df.isDataset || df.isWeight || df.isPDF {
							batch = append(batch, df)
						}
						return nil
					})
				}
				mu.Lock()
				diskFiles = append(diskFiles, batch...)
				for bID, lb := range localB {
					if gb, ok := localBuckets[bID]; !ok {
						localBuckets[bID] = lb
					} else {
						gb.files += lb.files
						gb.bytes += lb.bytes
						gb.code += lb.code
						gb.datasets += lb.datasets
						gb.images += lb.images
						gb.pdfs += lb.pdfs
						gb.audio += lb.audio
						gb.weights += lb.weights
						for k, v := range lb.langs {
							gb.langs[k] += v
						}
					}
				}
				mu.Unlock()
			}()
		}
		wg.Wait()
		bucketMap = localBuckets
	}

	if ctx.Err() != nil {
		return finishErr(ctx.Err())
	}

	// Sort candidate disk files so code/docs/datasets & newest files stay prioritized within text cap.
	sort.Slice(diskFiles, func(i, j int) bool {
		if diskFiles[i].mtime != diskFiles[j].mtime {
			return diskFiles[i].mtime > diskFiles[j].mtime
		}
		return diskFiles[i].size < diskFiles[j].size
	})
	if len(diskFiles) > defaultPipeMaxTextFile {
		diskFiles = diskFiles[:defaultPipeMaxTextFile]
	}

	var sessionFiles []fileWithMTime
	if includeSessions {
		sessionFiles, err = s.sessionFiles(true)
		if err != nil {
			return finishErr(err)
		}
	}
	var ocrFiles []fileWithMTime
	if includeOCR {
		ocrFiles, err = s.listOCRManifests(excluded)
		if err != nil {
			return finishErr(err)
		}
	}

	run.TotalItems = len(diskFiles) + len(sessionFiles) + len(ocrFiles)
	run.owner.Total = len(sessionFiles)
	run.Stage = "chunk_graph"
	upsertPipelineRun(ctx, db, run, opts.OnProgress)
	// About 50 progress records a run, so a 93-file batch reports file by file and a large scan every 500.
	progressEvery := max(1, min(500, (run.TotalItems-run.owner.Total)/50))

	nowStr := time.Now().UTC().Format(time.RFC3339)
	dirtyNodes := make([]GraphNode, 0, 512)
	dirtyNodeIndex := make(map[string]int, 512)
	dirtyEdges := make([]GraphEdge, 0, 1024)
	knownCommunities := make(map[string]string) // lowercase name -> node ID
	heldBack := make(map[string]bool)           // node IDs addNode refused as patient data

	// Every graph node passes here, so every text it stores (name, path, title, summary, body) meets the patient
	// gate: a node holding patient data is never stored or embedded, nor is an edge to it, as an ID can carry a name.
	addNode := func(n GraphNode) {
		if pathHoldsPatientData(n.Path) || slices.ContainsFunc([]string{n.Label, n.Source, n.Summary, n.Content}, holdsPatientData) {
			heldBack[n.ID] = true
			run.SkippedPatientData++
			if ownerOnlyNode(n.ID, n.Kind) { // the same filter as the stored rows, so admins never count it
				run.owner.Patient++
			}
			return
		}
		n.Label = Redact(n.Label)
		n.Summary = Redact(n.Summary)
		n.UpdatedAt = nowStr
		if n.TokenEst <= 0 {
			n.TokenEst = int(estimateTokens(n.Label + " " + n.Summary + " " + n.Content))
		}
		// The row as stored and the text sent to the embedder are screened here, so every node source
		// (files, folders, communities, sessions, OCR) is held back and counted in one place (D3h).
		if err := phiguard.ScreenRow(gateNodeID(n.ID), n.Kind, n.Label, n.Path, n.Source, n.Content, n.Summary, n.MTime, phiguard.OpaqueText(n.SHA256), embedSnippet(n)); err != nil {
			if !heldBack[n.ID] {
				heldBack[n.ID] = true
				run.SkippedPatientData++
			}
			return
		}
		if idx, ok := dirtyNodeIndex[n.ID]; ok {
			dirtyNodes[idx] = n
			return
		}
		dirtyNodeIndex[n.ID] = len(dirtyNodes)
		dirtyNodes = append(dirtyNodes, n)
	}
	addEdge := func(src, dst, rel string, weight float64) {
		if src == "" || dst == "" || src == dst || heldBack[src] || heldBack[dst] {
			return
		}
		dirtyEdges = append(dirtyEdges, GraphEdge{
			SrcID:     src,
			DstID:     dst,
			Relation:  rel,
			Weight:    weight,
			UpdatedAt: nowStr,
		})
	}

	for _, b := range bucketMap {
		knownCommunities[strings.ToLower(filepath.Base(b.name))] = "community:" + shortSHA256(b.path)
	}

	// Stage 2A: Chunk & Graph Disk Files (skipping unchanged mtime+size files).
	type pendingKBDoc struct {
		fileID string
		meta   thaiDocMeta
	}
	var pendingKBDocs []pendingKBDoc
	var extraObsoleteIDs []string
	for _, df := range diskFiles {
		if ctx.Err() != nil {
			return finishErr(ctx.Err())
		}
		run.ProcessedItems++
		fileID := "file:" + shortSHA256(df.path)
		if df.isDataset && !df.isText {
			fileID = "dataset:" + shortSHA256(df.path)
		}
		commID := "community:" + shortSHA256(df.bucketPath)
		folderID := "folder:" + shortSHA256(df.bucketPath)

		prev, hasPrev := existing[fileID]
		needsNeural := opts.Embedder != nil && !strings.HasPrefix(prev.embedMode, "neural:")
		isLegacyRawKB := hasPrev && strings.HasPrefix(strings.ToUpper(df.name), "HDG-") && strings.HasSuffix(strings.ToLower(df.name), ".md") && prev.label == df.name
		if hasPrev && !prev.legacy && prev.mtime == df.mtime && prev.size == df.size && !needsNeural && !isLegacyRawKB {
			if b, ok := bucketMap[folderID]; ok && prev.label != "" && prev.label != df.name {
				b.structuredDocs++
			}
			run.SkippedUnchanged++
			if run.ProcessedItems%progressEvery == 0 {
				upsertPipelineRun(ctx, db, run, opts.OnProgress)
			}
			continue
		}
		if b, ok := bucketMap[folderID]; ok {
			b.dirty = true
		}

		kind := "file"
		if df.isDataset {
			kind = "dataset"
		}
		if pathHoldsPatientData(df.path) { // a name is content: held here once, before the file's nodes are built
			run.SkippedPatientData++
			continue
		}
		contentText := ""
		summaryText := fmt.Sprintf("%s (%d bytes)", df.name, df.size)
		// The node stores the path, name and this summary as written (D3g).
		if pathHoldsPatientData(df.path) || holdsPatientData(summaryText) {
			run.SkippedPatientData++
			continue
		}

		if df.isText && df.size > 0 && df.size <= maxContent*4 {
			recordScanFS("open", df.path)
			if f, oErr := os.Open(df.path); oErr == nil {
				opened, err := f.Stat()
				if err != nil || !os.SameFile(df.info, opened) {
					_ = f.Close()
					continue
				}
				raw, _ := io.ReadAll(io.LimitReader(f, maxContent))
				_ = f.Close()
				head := raw[:min(512, len(raw))]
				if bytes.IndexByte(head, 0) < 0 && holdsPatientData(string(raw)) {
					run.SkippedPatientData++
					continue
				}
				if bytes.IndexByte(head, 0) < 0 {
					text := Redact(string(raw))
					contentText = text
					summaryText = extractFileSummary(df.name, text)
				}
			}
		}

		meta := parseThaiKnowledgeDoc(df.name, contentText)
		if meta.IsStructuredKBDoc {
			if b, ok := bucketMap[folderID]; ok {
				b.structuredDocs++
			}
			docSummary := meta.Title
			if meta.Category != "" {
				docSummary = meta.Title + " · " + meta.Category
			}
			chunks := splitTextChunks(meta.Body, maxChunkRunes, chunkOverlapRunes, 3)
			nodeContent := meta.Body
			if len(chunks) > 0 {
				nodeContent = chunks[0]
			}
			addNode(GraphNode{
				ID:      fileID,
				Kind:    kind,
				Label:   meta.Title,
				Path:    df.path,
				Source:  meta.Department,
				Content: nodeContent,
				Summary: docSummary,
				MTime:   df.mtime,
				Size:    df.size,
				SHA256:  shortSHA256(fmt.Sprintf("%s:%d:%d", df.path, df.mtime, df.size)),
			})
			if meta.Category != "" {
				catID := "community:cat:" + shortSHA256(meta.Category)
				addNode(GraphNode{
					ID:      catID,
					Kind:    "community",
					Label:   meta.Category,
					Summary: "หมวดความรู้: " + meta.Category,
					Content: meta.Category,
				})
				addEdge(fileID, catID, "อยู่ในหมวด", 0.92)
			}
			if meta.Department != "" {
				deptID := "entity:dept:" + shortSHA256(meta.Department)
				addNode(GraphNode{
					ID:      deptID,
					Kind:    "entity",
					Label:   meta.Department,
					Summary: "หน่วยงานเจ้าของระเบียบปฏิบัติ",
					Content: meta.Department,
				})
				addEdge(fileID, deptID, "สังกัดหน่วยงาน", 0.95)
			}
			if meta.DocCode != "" {
				registerThaiPolicy(policyByCode, thaiPolicyRef{
					Code:   meta.DocCode,
					Title:  meta.Title,
					NodeID: fileID,
				})
			}
			pendingKBDocs = append(pendingKBDocs, pendingKBDoc{fileID: fileID, meta: meta})
			if len(chunks) > 1 {
				for idx, ch := range chunks {
					chunkID := fmt.Sprintf("chunk:%s:%d", fileID, idx)
					addNode(GraphNode{
						ID:      chunkID,
						Kind:    "chunk",
						Label:   fmt.Sprintf("%s (ส่วนที่ %d)", meta.Title, idx+1),
						Path:    df.path,
						Source:  meta.Department,
						Content: ch,
						Summary: docSummary,
						MTime:   df.mtime,
						Size:    int64(len(ch)),
					})
					addEdge(fileID, chunkID, "เกี่ยวข้องกับ", 0.80)
				}
			} else {
				chunkPrefix := "chunk:" + fileID + ":"
				for exID := range existing {
					if strings.HasPrefix(exID, chunkPrefix) {
						extraObsoleteIDs = append(extraObsoleteIDs, exID)
					}
				}
			}
		} else {
			chunks := splitTextChunks(contentText, maxChunkRunes, chunkOverlapRunes, 3)
			nodeContent := contentText
			if len(chunks) > 0 {
				nodeContent = chunks[0]
			}
			addNode(GraphNode{
				ID:      fileID,
				Kind:    kind,
				Label:   df.name,
				Path:    df.path,
				Source:  df.bucketName,
				Content: nodeContent,
				Summary: summaryText,
				MTime:   df.mtime,
				Size:    df.size,
				SHA256:  shortSHA256(fmt.Sprintf("%s:%d:%d", df.path, df.mtime, df.size)),
			})
			addEdge(folderID, fileID, "CONTAINS", 0.9)
			addEdge(fileID, commID, "BELONGS_TO", 1.0)

			for idx, ch := range chunks {
				chunkID := fmt.Sprintf("chunk:%s:%d", fileID, idx)
				addNode(GraphNode{
					ID:      chunkID,
					Kind:    "chunk",
					Label:   fmt.Sprintf("%s#%d", df.name, idx+1),
					Path:    df.path,
					Source:  df.bucketName,
					Content: ch,
					Summary: summaryText,
					MTime:   df.mtime,
					Size:    int64(len(ch)),
				})
				addEdge(fileID, chunkID, "CONTAINS", 1.0)
				if len(dirtyEdges) < 12000 && len(knownCommunities) > 0 {
					toks := tokenizeForGraph(ch)
					for _, tok := range toks {
						if targetComm, ok := knownCommunities[tok]; ok && targetComm != commID {
							addEdge(chunkID, targetComm, "REFERENCES", 0.65)
							break
						}
					}
				}
			}
		}
		if run.ProcessedItems%progressEvery == 0 {
			upsertPipelineRun(ctx, db, run, opts.OnProgress)
		}
	}
	for _, doc := range pendingKBDocs {
		emitThaiProseRelations(doc.fileID, doc.meta.DocCode, doc.meta.Title+"\n"+doc.meta.Body, policyByCode, addNode, addEdge)
	}

	// Stage 2B: Sessions (~/.data-factory/sessions/*/*.jsonl).
	liveSessIDs := make(map[string]bool, len(sessionFiles))
	rebuiltSessionChunks := make(map[string]int)
	type pendingSessDoc struct {
		nodeID string
		code   string
		title  string
		body   string
	}
	var pendingSessDocs []pendingSessDoc
	// Everything this stage derives from the owner's sessions lives under owner-only IDs and in its own
	// policy map, so no shared node, counter or later stage is shaped by session text.
	ownerPolicyByCode := make(map[string]thaiPolicyRef)
	for _, sf := range sessionFiles {
		if ctx.Err() != nil {
			return finishErr(ctx.Err())
		}
		run.ProcessedItems++
		run.owner.Processed++
		src := filepath.Base(filepath.Dir(sf.path))
		sessName := strings.TrimSuffix(filepath.Base(sf.path), filepath.Ext(sf.path))
		sessID := "session:" + src + ":" + sessName

		// Hash, collect all CWDs, and read bounded transcript lines from one single stream.
		cwdSet := make(map[string]struct{})
		sessionExcluded := false
		var recs []Record
		// Save can replace a session atomically. Verify its parent and hash the
		// single checked generation that this run opens there.
		sf.info = nil
		meta, parseErr := s.streamListedJSONL(sf, func(rawLine []byte, row map[string]any) bool {
			if rawCWD, ok := row["cwd"].(string); ok && strings.TrimSpace(rawCWD) != "" {
				cleanCWD := filepath.Clean(strings.TrimSpace(rawCWD))
				cwdSet[cleanCWD] = struct{}{}
				if len(excluded) > 0 && isExcludedPath(cleanCWD, excluded) {
					sessionExcluded = true
					return false
				}
			}
			if len(recs) < 40 {
				var rec Record
				if json.Unmarshal(rawLine, &rec) == nil && rec.Role != "" {
					recs = append(recs, rec)
				}
			}
			return true
		})
		if errors.Is(parseErr, errStoreStorage) {
			return finishErr(parseErr)
		}
		if parseErr != nil || sessionExcluded || len(recs) == 0 {
			continue
		}

		cwds := make([]string, 0, len(cwdSet))
		for c := range cwdSet {
			cwds = append(cwds, c)
		}
		sort.Strings(cwds)

		held := false
		for _, rec := range recs {
			held = held || holdsPatientData(rec.Text)
		}
		if held {
			run.SkippedPatientData++
			run.owner.Patient++
			continue
		}
		projName := "general"
		var lines []string
		for _, rec := range recs {
			if rec.CWD != nil && strings.TrimSpace(*rec.CWD) != "" {
				projName = filepath.Base(filepath.Clean(*rec.CWD))
			}
			txt := Redact(strings.TrimSpace(rec.Text))
			if len([]rune(txt)) > 400 {
				txt = string([]rune(txt)[:400]) + "..."
			}
			lines = append(lines, rec.Role+": "+txt)
		}
		joined := strings.Join(lines, "\n")
		isThaiKBQASession := len(cwds) == 0 && thaiRunePattern.MatchString(joined)

		prev, hasPrev := existing[sessID]
		needsNeural := opts.Embedder != nil && !strings.HasPrefix(prev.embedMode, "neural:")
		needsSessionEntityUpgrade := isThaiKBQASession && (!hasPrev || !strings.HasPrefix(prev.label, "บทสนทนา:"))
		if hasPrev && !prev.legacy && prev.mtime == meta.mtime && prev.size == meta.size && prev.sha256 == meta.sha256 && !needsNeural && !needsSessionEntityUpgrade {
			liveSessIDs[sessID] = true
			run.SkippedUnchanged++
			run.owner.Unchanged++
			continue
		}

		sessChunks := splitTextChunks(joined, maxChunkRunes, chunkOverlapRunes, 8)
		sessSnippet := joined
		if len(sessChunks) > 0 {
			sessSnippet = sessChunks[0]
		}
		if isThaiKBQASession {
			sessMeta := parseThaiKnowledgeSession(recs)
			qaCommID := ownerNodePrefix + "community:cat:" + shortSHA256("คลังบทสนทนาถาม-ตอบพนักงาน")
			addNode(GraphNode{
				ID:      qaCommID,
				Kind:    "community",
				Label:   "คลังบทสนทนาถาม-ตอบพนักงาน",
				Summary: "หมวดบทสนทนาถาม-ตอบจากคลังความรู้",
				Content: "คลังบทสนทนาถาม-ตอบพนักงาน",
			})
			addNode(GraphNode{
				ID:      sessID,
				Kind:    "session",
				Label:   sessMeta.Label,
				Path:    sf.path,
				Source:  src,
				Content: sessSnippet,
				Summary: sessMeta.Summary,
				MTime:   meta.mtime,
				Size:    meta.size,
				SHA256:  meta.sha256,
			})
			addEdge(sessID, qaCommID, "อยู่ในหมวด", 0.90)
			if len(sessChunks) > 1 {
				for idx, sc := range sessChunks {
					scID := fmt.Sprintf("chunk:%s:%d", sessID, idx)
					addNode(GraphNode{
						ID:      scID,
						Kind:    "chunk",
						Label:   fmt.Sprintf("%s (ช่วงที่ %d)", sessMeta.Label, idx+1),
						Path:    sf.path,
						Source:  src,
						Content: sc,
						Summary: sessMeta.Summary,
						MTime:   meta.mtime,
						Size:    int64(len(sc)),
						SHA256:  meta.sha256,
					})
					addEdge(sessID, scID, "เกี่ยวข้องกับ", 0.80)
				}
				rebuiltSessionChunks[sessID] = len(sessChunks)
			} else {
				rebuiltSessionChunks[sessID] = 0
			}
			for _, cd := range sessMeta.CitedDocs {
				if cd.Code == "" && cd.Title == "" {
					continue
				}
				ref, ok := policyByCode[cd.Code]
				if !ok || ref.NodeID == "" {
					ref, ok = ownerPolicyByCode[cd.Code]
				}
				if !ok || ref.NodeID == "" {
					key := cd.Code
					if key == "" {
						key = cd.Title
					}
					polID := ownerNodePrefix + "entity:policy:" + shortSHA256(key)
					summary := cd.Title
					if cd.Code != "" {
						summary = "เอกสารระเบียบปฏิบัติ (" + cd.Code + ")"
					}
					addNode(GraphNode{
						ID:      polID,
						Kind:    "entity",
						Label:   cd.Title,
						Summary: summary,
						Content: cd.Title + "\n" + cd.Body,
					})
					ref = thaiPolicyRef{Code: cd.Code, Title: cd.Title, NodeID: polID}
					if cd.Code != "" {
						ownerPolicyByCode[cd.Code] = ref
					}
				}
				addEdge(sessID, ref.NodeID, "อ้างอิงระเบียบ", 1.0)
				if strings.HasPrefix(ref.NodeID, ownerNodePrefix) { // a shared document keeps only relations from its own text
					pendingSessDocs = append(pendingSessDocs, pendingSessDoc{nodeID: ref.NodeID, code: cd.Code, title: cd.Title, body: cd.Body})
				}
			}
			liveSessIDs[sessID] = true
			continue
		}

		agentID := "agent:" + src
		projID := ownerNodePrefix + "project:" + strings.ToLower(CleanName(projName))
		projPath := ""
		if len(cwds) > 0 {
			projID = ownerNodePrefix + "project:" + shortSHA256(cwds[0])
			projPath = strings.Join(cwds, "\n")
		}
		sessPath := sf.path
		if len(cwds) > 0 {
			sessPath = strings.Join(cwds, "\n")
		}
		addNode(GraphNode{
			ID:      agentID,
			Kind:    "agent",
			Label:   NiceName(src),
			Source:  src,
			Summary: fmt.Sprintf("AI Agent source %s", NiceName(src)),
		})
		addNode(GraphNode{
			ID:      projID,
			Kind:    "project",
			Label:   projName,
			Path:    projPath,
			Source:  src,
			Summary: fmt.Sprintf("Project activity hub for %s", projName),
		})

		addNode(GraphNode{
			ID:      sessID,
			Kind:    "session",
			Label:   fmt.Sprintf("%s / %s", NiceName(src), projName),
			Path:    sessPath,
			Source:  src,
			Content: sessSnippet,
			Summary: fmt.Sprintf("%d messages from %s on project %s", len(recs), NiceName(src), projName),
			MTime:   meta.mtime,
			Size:    meta.size,
			SHA256:  meta.sha256,
		})
		addEdge(sessID, agentID, "USES_AGENT", 0.85)
		addEdge(sessID, projID, "BELONGS_TO", 1.0)
		for idx, sc := range sessChunks {
			scID := fmt.Sprintf("chunk:%s:%d", sessID, idx)
			addNode(GraphNode{
				ID:      scID,
				Kind:    "chunk",
				Label:   fmt.Sprintf("%s [%s]#%d", projName, NiceName(src), idx+1),
				Path:    sessPath,
				Source:  src,
				Content: sc,
				Summary: sessID,
				MTime:   meta.mtime,
				Size:    int64(len(sc)),
				SHA256:  meta.sha256,
			})
			addEdge(sessID, scID, "CONTAINS", 1.0)
		}
		liveSessIDs[sessID] = true
		rebuiltSessionChunks[sessID] = len(sessChunks)
	}
	seenSessDocNode := make(map[string]bool, len(pendingSessDocs))
	sessPolicyByCode := maps.Clone(policyByCode)
	maps.Copy(sessPolicyByCode, ownerPolicyByCode)
	ownedIDs := make(map[string]bool)
	addOwnerNode := func(n GraphNode) {
		if !ownerOnlyNode(n.ID, n.Kind) {
			ownedIDs[n.ID] = true
			n.ID = ownerNodePrefix + n.ID
		}
		addNode(n)
	}
	addOwnerEdge := func(src, dst, rel string, weight float64) {
		if ownedIDs[dst] {
			dst = ownerNodePrefix + dst
		}
		addEdge(src, dst, rel, weight)
	}
	for _, sd := range pendingSessDocs {
		if seenSessDocNode[sd.nodeID] {
			continue
		}
		seenSessDocNode[sd.nodeID] = true
		emitThaiProseRelations(sd.nodeID, sd.code, sd.title+"\n"+sd.body, sessPolicyByCode, addOwnerNode, addOwnerEdge)
	}

	// Stage 2C: OCR Manifests.
	liveOCRIDs := make(map[string]bool, len(ocrFiles))
	for _, op := range ocrFiles {
		if ctx.Err() != nil {
			return finishErr(ctx.Err())
		}
		run.ProcessedItems++
		base := filepath.Base(op.path)
		ocrID := "ocr:" + CleanName(base)

		total, trainCnt, testCnt := 0, 0, 0
		var sampleTexts []string
		provSet := make(map[string]struct{})
		hasUnverifiedProv := false
		meta, parseErr := s.streamListedJSONL(op, func(_ []byte, row map[string]any) bool {
			rowPaths, verified, excludedHit := ocrRowProvenance(row, excluded)
			if len(excluded) > 0 && (!verified || excludedHit) {
				return true
			}
			if !verified {
				hasUnverifiedProv = true
			}
			for _, candidate := range rowPaths {
				provSet[candidate] = struct{}{}
			}
			total++
			if row["split"] == "test" {
				testCnt++
			} else {
				trainCnt++
			}
			if len(sampleTexts) < 5 {
				if txt, ok := row["text"].(string); ok && strings.TrimSpace(txt) != "" && !holdsPatientData(txt) {
					sampleTexts = append(sampleTexts, Redact(strings.TrimSpace(txt)))
				}
			}
			return true
		})
		if errors.Is(parseErr, errStoreStorage) {
			return finishErr(parseErr)
		}
		if parseErr != nil || total == 0 {
			continue
		}

		ocrSHA := ocrNodeProvenanceTag(meta.sha256, excluded)
		prev, hasPrev := existing[ocrID]
		needsNeural := opts.Embedder != nil && !strings.HasPrefix(prev.embedMode, "neural:")
		if hasPrev && !prev.legacy && prev.mtime == meta.mtime && prev.size == meta.size && prev.sha256 == ocrSHA && !needsNeural {
			liveOCRIDs[ocrID] = true
			run.SkippedUnchanged++
			continue
		}

		provPaths := make([]string, 0, len(provSet)+1)
		for p := range provSet {
			provPaths = append(provPaths, p)
		}
		if hasUnverifiedProv {
			provPaths = append(provPaths, unverifiedProvenanceToken)
		}
		sort.Strings(provPaths)
		ocrPath := unverifiedProvenanceToken
		if len(provPaths) > 0 {
			ocrPath = strings.Join(provPaths, "\n")
		}
		summary := fmt.Sprintf("OCR dataset %s: %d pairs (train=%d, test=%d)", base, total, trainCnt, testCnt)
		addNode(GraphNode{
			ID:      ocrID,
			Kind:    "ocr",
			Label:   base,
			Path:    ocrPath,
			Source:  "ocr",
			Content: strings.Join(sampleTexts, "\n"),
			Summary: summary,
			MTime:   meta.mtime,
			Size:    meta.size,
			SHA256:  ocrSHA,
		})
		addNode(GraphNode{
			ID:      "community:ocr",
			Kind:    "community",
			Label:   "OCR Datasets",
			Path:    s.OCRDir(),
			Summary: "Indexed local receipt/document OCR training manifests",
		})
		addEdge(ocrID, "community:ocr", "BELONGS_TO", 1.0)
		liveOCRIDs[ocrID] = true
	}

	// Stage 2D: Upsert Folder & Community Hub nodes cleanly. Only a shared change rewrites a shared
	// hub: an owner session changes nothing a shared viewer reads.
	sharedDirty := false
	for _, n := range dirtyNodes {
		sharedDirty = sharedDirty || !ownerOnlyNode(n.ID, n.Kind)
	}
	for _, b := range bucketMap {
		commID := "community:" + shortSHA256(b.path)
		if b.files > 0 && b.structuredDocs == b.files {
			if _, ok := existing[b.id]; ok {
				extraObsoleteIDs = append(extraObsoleteIDs, b.id)
			}
			if _, ok := existing[commID]; ok {
				extraObsoleteIDs = append(extraObsoleteIDs, commID)
			}
			continue
		}
		if m, exists := existing[commID]; exists && !m.legacy && !b.dirty && !sharedDirty {
			continue
		}
		var topLangs []string
		for l, c := range b.langs {
			topLangs = append(topLangs, fmt.Sprintf("%s(%d)", l, c))
		}
		sort.Strings(topLangs)
		if len(topLangs) > 4 {
			topLangs = topLangs[:4]
		}
		summary := fmt.Sprintf("%s: %d files (%.1f MB), code=%d, datasets=%d, images=%d, pdfs=%d, audio=%d, weights=%d | langs: %s",
			b.name, b.files, float64(b.bytes)/(1024*1024), b.code, b.datasets, b.images, b.pdfs, b.audio, b.weights, strings.Join(topLangs, ", "))
		addNode(GraphNode{
			ID:      b.id,
			Kind:    "folder",
			Label:   b.name,
			Path:    b.path,
			Summary: summary,
			Content: summary,
		})
		addNode(GraphNode{
			ID:      commID,
			Kind:    "community",
			Label:   b.name,
			Path:    b.path,
			Summary: summary,
			Content: summary,
		})
		addEdge(b.id, commID, "BELONGS_TO", 1.0)
	}

	// Stage 3: Vector Index (batch neural embedding with per-batch exclusion gate & hash256 fallback).
	run.Stage = "vector_index"
	upsertPipelineRun(ctx, db, run, opts.OnProgress)

	usedEmbedMode := "hash256"
	if len(dirtyNodes) > 0 {
		const embBatch = 32
		for start := 0; start < len(dirtyNodes); start += embBatch {
			if ctx.Err() != nil {
				return finishErr(ctx.Err())
			}
			end := min(len(dirtyNodes), start+embBatch)
			batchExcl, exErr := s.readExclusions()
			if exErr != nil {
				return finishErr(exErr)
			}
			activeIdx := make([]int, 0, end-start)
			for i := start; i < end; i++ {
				if len(batchExcl) > 0 && s.nodeMatchesExclusion(dirtyNodes[i], batchExcl) {
					continue
				}
				activeIdx = append(activeIdx, i)
			}
			if len(activeIdx) == 0 {
				continue
			}

			embeddedBatch := false
			if opts.Embedder != nil {
				texts := make([]string, 0, len(activeIdx))
				for _, idx := range activeIdx {
					texts = append(texts, embedSnippet(dirtyNodes[idx]))
				}
				var vecs [][]float32
				var model string
				var ok bool
				// A refused batch keeps the hash vectors below; addNode already held back what it could see.
				_ = phiguard.Do(texts, func() error { vecs, model, ok = opts.Embedder(ctx, texts); return nil })
				if ok && len(vecs) == len(activeIdx) && model != "" {
					usedEmbedMode = "neural:" + model
					for j, idx := range activeIdx {
						dirtyNodes[idx].Vec = normalizeVec32(vecs[j])
						dirtyNodes[idx].EmbedMode = usedEmbedMode
					}
					embeddedBatch = true
				}
			}
			if !embeddedBatch {
				for _, idx := range activeIdx {
					dirtyNodes[idx].Vec = ComputeHashVector(dirtyNodes[idx].Label, dirtyNodes[idx].Summary+" "+dirtyNodes[idx].Content)
					dirtyNodes[idx].EmbedMode = "hash256"
				}
			}
		}
	}
	run.EmbedMode = usedEmbedMode
	obsoleteIDs := extraObsoleteIDs
	for id, meta := range existing {
		if includeOCR && meta.kind == "ocr" && !liveOCRIDs[id] {
			obsoleteIDs = append(obsoleteIDs, id)
		}
		if includeSessions {
			if meta.kind == "session" && !liveSessIDs[id] {
				obsoleteIDs = append(obsoleteIDs, id)
			} else if meta.kind == "chunk" && strings.HasPrefix(id, "chunk:session:") {
				if lastColon := strings.LastIndex(id, ":"); lastColon > len("chunk:") {
					parentID := id[len("chunk:"):lastColon]
					idxStr := id[lastColon+1:]
					if !liveSessIDs[parentID] {
						obsoleteIDs = append(obsoleteIDs, id)
					} else if newCnt, wasRebuilt := rebuiltSessionChunks[parentID]; wasRebuilt {
						if idx, convErr := strconv.Atoi(idxStr); convErr != nil || idx >= newCnt {
							obsoleteIDs = append(obsoleteIDs, id)
						}
					}
				}
			}
		}
	}
	sort.Strings(obsoleteIDs)
	dirtyEdges = slices.DeleteFunc(dirtyEdges, func(e GraphEdge) bool { return heldBack[e.SrcID] || heldBack[e.DstID] })
	nodesWritten, edgesWritten, ownerWritten, err := s.commitIndexedGraph(ctx, db, dirtyNodes, dirtyEdges, obsoleteIDs, opts.SummarizeFunc == nil || opts.SummarizeTopN <= 0)
	if err != nil {
		return finishErr(err)
	}
	// Rows this run did not rebuild keep their pre-split text out of shared search.
	if err := parkLegacyFTS(ctx, db); err != nil {
		return finishErr(err)
	}
	run.owner.Nodes = ownerWritten.Nodes
	run.owner.Edges += ownerWritten.Edges
	run.NodesWritten = nodesWritten
	run.VectorsIndexed = nodesWritten
	run.EdgesWritten += edgesWritten

	// Stage 4: Community k-NN SIMILAR_TO Linking.
	if opts.BuildSemanticLinks && ctx.Err() == nil {
		run.Stage = "community_link"
		upsertPipelineRun(ctx, db, run, opts.OnProgress)

		type knnItem struct {
			id        string
			embedMode string
			vec       []float32
		}
		// Owner-only nodes get their own LIMIT and pair only among themselves, so they never displace or link shared ones.
		var items []knnItem
		ownerKNN := make(map[string]bool)
		var qErr error
		for _, scope := range []string{"NOT " + ownerOnlyNodeSQL, ownerOnlyNodeSQL} {
			rows, err := phiguard.Query(ctx, db, `
				SELECT id, embed_mode, embedding FROM gv_nodes
				WHERE embedding IS NOT NULL AND kind IN ('community', 'project', 'session', 'ocr', 'dataset', 'file', 'task_memory')
				AND `+scope+` ORDER BY updated_at DESC LIMIT ?`, maxKNNTargets)
			if err != nil {
				qErr = err
				break
			}
			for rows.Next() {
				var id, embedMode string
				var blob []byte
				if rows.Scan(&id, &embedMode, &blob) == nil {
					if vec := decodeFloat32Vec(blob); len(vec) > 0 {
						items = append(items, knnItem{id: id, embedMode: embedMode, vec: vec})
						ownerKNN[id] = scope == ownerOnlyNodeSQL
					}
				}
			}
			_ = rows.Close()
		}
		if qErr == nil {

			if len(items) > 1 {
				var simEdges []GraphEdge
				for i := 0; i < len(items); i++ {
					type pair struct {
						dst   string
						score float64
					}
					var best []pair
					for j := 0; j < len(items); j++ {
						if i == j || ownerKNN[items[i].id] != ownerKNN[items[j].id] || items[i].embedMode != items[j].embedMode || len(items[i].vec) != len(items[j].vec) {
							continue
						}
						sim := dotProduct32(items[i].vec, items[j].vec)
						minSim := 0.38
						if strings.HasPrefix(items[i].embedMode, "neural:") {
							minSim = 0.78
						}
						if sim >= minSim {
							best = append(best, pair{dst: items[j].id, score: sim})
						}
					}
					sort.Slice(best, func(a, b int) bool { return best[a].score > best[b].score })
					for k := 0; k < min(3, len(best)); k++ {
						simEdges = append(simEdges, GraphEdge{
							SrcID:     items[i].id,
							DstID:     best[k].dst,
							Relation:  "SIMILAR_TO",
							Weight:    math.Round(best[k].score*1000) / 1000,
							UpdatedAt: nowStr,
						})
					}
				}
				unlock, lErr := s.lockStore()
				if lErr != nil {
					return finishErr(lErr)
				}
				_, _ = db.ExecContext(ctx, `DELETE FROM gv_edges WHERE relation = 'SIMILAR_TO'`)
				if len(simEdges) > 0 {
					curExcl, exErr := s.readExclusions()
					if exErr != nil {
						unlock()
						return finishErr(exErr)
					}
					var filteredSim []GraphEdge
					if len(curExcl) > 0 {
						closure, cErr := s.computeExcludedGraphNodes(ctx, db, curExcl)
						if cErr != nil {
							unlock()
							return finishErr(cErr)
						}
						for _, e := range simEdges {
							if closure.excludedNodes[e.SrcID] || closure.excludedNodes[e.DstID] {
								continue
							}
							if _, ok := closure.labelByID[e.SrcID]; !ok {
								continue
							}
							if _, ok := closure.labelByID[e.DstID]; !ok {
								continue
							}
							filteredSim = append(filteredSim, e)
						}
					} else {
						filteredSim = simEdges
					}
					err := flushEdgesBatch(ctx, db, filteredSim)
					unlock()
					if err != nil {
						return finishErr(err)
					}
					run.EdgesWritten += len(filteredSim)
					for _, e := range filteredSim {
						if ownerKNN[e.SrcID] {
							run.owner.Edges++
						}
					}
				} else {
					unlock()
				}
			}
		}
	}

	// Stage 5: Map-Reduce Summarize Top Communities via Local AI (optional).
	if opts.SummarizeFunc != nil && opts.SummarizeTopN > 0 && ctx.Err() == nil {
		run.Stage = "summarize"
		upsertPipelineRun(ctx, db, run, opts.OnProgress)

		maxSum := min(6, opts.SummarizeTopN)
		cRows, cErr := db.QueryContext(ctx, `
			SELECT id, label, path, summary FROM gv_nodes
			WHERE kind = 'community' AND summary NOT LIKE '[AI] %' AND NOT `+ownerOnlyNodeSQL+`
			ORDER BY updated_at DESC LIMIT ?`, maxSum)
		if cErr == nil {
			type commCand struct {
				id, label, path, summary string
			}
			var cands []commCand
			for cRows.Next() {
				var c commCand
				if cRows.Scan(&c.id, &c.label, &c.path, &c.summary) == nil {
					cands = append(cands, c)
				}
			}
			_ = cRows.Close()

			for _, c := range cands {
				if ctx.Err() != nil {
					break
				}
				preExcluded, exErr := s.readExclusions()
				if exErr != nil {
					return finishErr(exErr)
				}
				if len(preExcluded) > 0 {
					if isExcludedPath(c.path, preExcluded) ||
						textMentionsExcludedPath(c.label, preExcluded) ||
						textMentionsExcludedPath(c.summary, preExcluded) {
						continue
					}
					preClosure, cErr := s.computeExcludedGraphNodes(ctx, db, preExcluded)
					if cErr != nil {
						return finishErr(cErr)
					}
					if _, exists := preClosure.labelByID[c.id]; !exists || preClosure.excludedNodes[c.id] || preClosure.taintedCommunities[c.id] {
						continue
					}
				}
				if holdsPatientData(c.label + "\n" + c.summary) { // a hub an older build stored is sent only after the gate
					run.SkippedPatientData++
					continue
				}
				inputDigest := exclusionsDigest(preExcluded)
				pack, pErr := s.BuildContextPack(ViewAs(ctx, false), c.label, ContextPackOptions{BudgetTokens: 1200, MaxHops: 1}) // the summary is stored for every viewer
				if pErr != nil || pack.FormattedPrompt == "" {
					continue
				}
				if packHoldsPatientData(pack) { // evidence an older build stored is sent only after the gate
					run.SkippedPatientData++
					continue
				}
				midExcluded, mErr := s.readExclusions()
				if mErr != nil || exclusionsDigest(midExcluded) != inputDigest {
					continue
				}
				sysP := "Summarize this local workspace community in 3 concise bullet points covering purpose, key files/datasets, and reuse potential for local models."
				usrP := fmt.Sprintf("Community: %s\nCurrent stats: %s\n\n%s", c.label, c.summary, pack.FormattedPrompt)
				resp, sErr := phiguard.Call([]string{sysP, usrP}, func() (string, error) { return opts.SummarizeFunc(ctx, sysP, usrP) })
				if errors.Is(sErr, phiguard.ErrBlocked) {
					run.SkippedPatientData++
					continue
				}
				if sErr == nil && strings.TrimSpace(resp) != "" {
					postExcluded, postErr := s.readExclusions()
					if postErr != nil || exclusionsDigest(postExcluded) != inputDigest {
						continue
					}
					if len(postExcluded) > 0 && (isExcludedPath(c.path, postExcluded) ||
						textMentionsExcludedPath(c.label, postExcluded) ||
						textMentionsExcludedPath(c.summary, postExcluded)) {
						continue
					}
					if holdsPatientData(resp) {
						run.SkippedPatientData++
						continue
					}
					newSum := "[AI] " + Redact(strings.TrimSpace(resp))
					vec := ComputeHashVector(c.label, newSum)
					mode := "hash256"
					if opts.Embedder != nil {
						texts := []string{c.label + "\n" + newSum}
						var vecs [][]float32
						var mName string
						var ok bool
						_ = phiguard.Do(texts, func() error { vecs, mName, ok = opts.Embedder(ctx, texts); return nil })
						if ok && len(vecs) == 1 && mName != "" {
							vec = normalizeVec32(vecs[0])
							mode = "neural:" + mName
						}
					}
					if wrote, wErr := s.commitCommunitySummary(ctx, db, c.id, c.label, c.path, c.summary, newSum, inputDigest, mode, vec); wErr == nil && wrote {
						run.NodesWritten++
					}
				}
			}
		}
	}

	finalExcl, fErr := s.readExclusions()
	if fErr != nil {
		return finishErr(fErr)
	}
	if len(finalExcl) == 0 {
		upgradeLegacyThaiKnowledgeNodes(ctx, db)
	}
	run.Roots = filterAllowedPaths(run.Roots, finalExcl)
	run.Stage = "done"
	run.Status = "completed"
	run.DurationMS = time.Since(started).Milliseconds()
	run.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	upsertPipelineRun(ctx, db, run, opts.OnProgress)
	return run.forView(ctx), nil
}

func (s *Store) nodeMatchesExclusion(n GraphNode, excluded []string) bool {
	if len(excluded) == 0 {
		return false
	}
	return s.isPathOrImportExcluded(n.Kind, n.Path, n.SHA256, excluded) ||
		textMentionsExcludedPath(n.Label, excluded) ||
		textMentionsExcludedPath(n.Content, excluded) ||
		textMentionsExcludedPath(n.Summary, excluded)
}

// commitIndexedGraph filters and persists dirty nodes, FTS rows, edges, and obsolete deletions
// inside one single IMMEDIATE transaction coordinated across Store instances via lockStore.
func (s *Store) commitIndexedGraph(ctx context.Context, db *sql.DB, nodes []GraphNode, edges []GraphEdge, obsoleteIDs []string, keepAISummaries bool) (int, int, ownerCounts, error) {
	unlock, err := s.lockStore()
	if err != nil {
		return 0, 0, ownerCounts{}, err
	}
	defer unlock()

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, ownerCounts{}, fmt.Errorf("begin commitIndexedGraph tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	curExcl, err := s.readExclusions()
	if err != nil {
		return 0, 0, ownerCounts{}, fmt.Errorf("read exclusions before commit: %w", err)
	}
	var closure graphExclusionClosure
	if len(curExcl) > 0 {
		closure, err = s.computeExcludedGraphNodes(ctx, tx, curExcl)
		if err != nil {
			return 0, 0, ownerCounts{}, err
		}
	}

	allowedNodes := make([]GraphNode, 0, len(nodes))
	allowedNodeIDs := make(map[string]bool, len(nodes))
	droppedIDs := make(map[string]bool)
	for _, n := range nodes {
		if len(curExcl) > 0 && (s.nodeMatchesExclusion(n, curExcl) || closure.excludedNodes[n.ID]) {
			droppedIDs[n.ID] = true
			continue
		}
		allowedNodes = append(allowedNodes, n)
		allowedNodeIDs[n.ID] = true
	}
	if keepAISummaries {
		// A run without summarization never replaces a shared node's AI summary, whatever built the node.
		rows, err := tx.QueryContext(ctx, `SELECT id, summary FROM gv_nodes WHERE owner_legacy = 0 AND summary LIKE '[AI] %'`)
		if err != nil {
			return 0, 0, ownerCounts{}, err
		}
		kept := map[string]string{}
		for rows.Next() {
			var id, summary string
			if err := rows.Scan(&id, &summary); err != nil {
				_ = rows.Close()
				return 0, 0, ownerCounts{}, err
			}
			kept[id] = summary
		}
		if err := rows.Close(); err != nil {
			return 0, 0, ownerCounts{}, err
		}
		for i, n := range allowedNodes {
			if summary, ok := kept[n.ID]; ok {
				allowedNodes[i].Summary = summary
			}
		}
	}

	obsoleteSet := make(map[string]bool, len(obsoleteIDs))
	cleanObsoleteIDs := make([]string, 0, len(obsoleteIDs))
	for _, id := range obsoleteIDs {
		if !allowedNodeIDs[id] && !obsoleteSet[id] {
			obsoleteSet[id] = true
			cleanObsoleteIDs = append(cleanObsoleteIDs, id)
		}
	}

	allowedEdges := make([]GraphEdge, 0, len(edges))
	endpointAllowed := func(id string) bool {
		if droppedIDs[id] || obsoleteSet[id] {
			return false
		}
		if len(curExcl) == 0 {
			return true
		}
		if closure.excludedNodes[id] {
			return false
		}
		if allowedNodeIDs[id] {
			return true
		}
		_, existingLive := closure.labelByID[id]
		return existingLive
	}
	for _, e := range edges {
		if endpointAllowed(e.SrcID) && endpointAllowed(e.DstID) {
			allowedEdges = append(allowedEdges, e)
		}
	}

	if len(allowedNodes) == 0 && len(allowedEdges) == 0 && len(cleanObsoleteIDs) == 0 {
		return 0, 0, ownerCounts{}, nil
	}
	var owner ownerCounts
	ownerIDs := make(map[string]bool)
	for _, n := range allowedNodes {
		if ownerOnlyNode(n.ID, n.Kind) {
			ownerIDs[n.ID] = true
			owner.Nodes++
		}
	}
	for _, e := range allowedEdges {
		if ownerIDs[e.SrcID] || ownerIDs[e.DstID] {
			owner.Edges++
		}
	}

	for _, id := range cleanObsoleteIDs {
		if _, e := tx.ExecContext(ctx, `DELETE FROM gv_edges WHERE src_id = ? OR dst_id = ?`, id, id); e != nil {
			return 0, 0, ownerCounts{}, fmt.Errorf("delete obsolete graph edges for %s: %w", id, e)
		}
		if e := deleteFTS(ctx, tx, id); e != nil {
			return 0, 0, ownerCounts{}, fmt.Errorf("delete obsolete graph fts for %s: %w", id, e)
		}
		if _, e := tx.ExecContext(ctx, `DELETE FROM gv_nodes WHERE id = ?`, id); e != nil {
			return 0, 0, ownerCounts{}, fmt.Errorf("delete obsolete graph node %s: %w", id, e)
		}
	}

	if len(allowedNodes) > 0 {
		stmtNode, err := phiguard.Prepare(ctx, tx, `
			INSERT INTO gv_nodes(id, kind, label, path, source, content, summary, mtime, size, sha256, token_est, embed_mode, embedding, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				kind=excluded.kind, label=excluded.label, path=excluded.path, source=excluded.source,
				content=excluded.content, summary=excluded.summary, mtime=excluded.mtime, size=excluded.size,
				sha256=excluded.sha256, token_est=excluded.token_est, embed_mode=excluded.embed_mode,
				embedding=excluded.embedding, updated_at=excluded.updated_at, owner_legacy=0`)
		if err != nil {
			return 0, 0, ownerCounts{}, err
		}
		for _, n := range allowedNodes {
			blob := phiguard.Opaque(encodeFloat32Vec(n.Vec))
			if _, e := stmtNode.Exec(ctx, gateNodeID(n.ID), n.Kind, n.Label, n.Path, n.Source, n.Content, n.Summary, n.MTime, n.Size, phiguard.OpaqueText(n.SHA256), n.TokenEst, n.EmbedMode, blob, n.UpdatedAt); e != nil {
				_ = stmtNode.Close()
				return 0, 0, ownerCounts{}, e
			}
			if e := writeFTS(ctx, tx, n.ID, n.Kind, n.Label, n.Content, ftsSummaryText(n.Label, n.Content, n.Summary)); e != nil {
				_ = stmtNode.Close()
				return 0, 0, ownerCounts{}, e
			}
		}
		if err := stmtNode.Close(); err != nil {
			return 0, 0, ownerCounts{}, err
		}
	}

	if len(allowedEdges) > 0 {
		stmtEdge, err := phiguard.Prepare(ctx, tx, `
			INSERT INTO gv_edges(src_id, dst_id, relation, weight, updated_at)
			VALUES (?, ?, ?, ?, ?)
			ON CONFLICT(src_id, dst_id, relation) DO UPDATE SET
				weight=excluded.weight, updated_at=excluded.updated_at, owner_legacy=0`)
		if err != nil {
			return 0, 0, ownerCounts{}, err
		}
		for _, ed := range allowedEdges {
			if _, e := stmtEdge.Exec(ctx, gateNodeID(ed.SrcID), gateNodeID(ed.DstID), ed.Relation, ed.Weight, ed.UpdatedAt); e != nil {
				_ = stmtEdge.Close()
				return 0, 0, ownerCounts{}, e
			}
		}
		if err := stmtEdge.Close(); err != nil {
			return 0, 0, ownerCounts{}, err
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, 0, ownerCounts{}, err
	}
	return len(allowedNodes), len(allowedEdges), owner, nil
}

// commitCommunitySummary persists one Stage 5 AI community summary only if the active exclusion
// policy is still identical to inputDigest and the community row has not been pruned or re-summarized.
func (s *Store) commitCommunitySummary(ctx context.Context, db *sql.DB, id, label, path, baseSummary, newSum, inputDigest, mode string, vec []float32) (bool, error) {
	unlock, err := s.lockStore()
	if err != nil {
		return false, err
	}
	defer unlock()

	curExcluded, err := s.readExclusions()
	if err != nil || exclusionsDigest(curExcluded) != inputDigest {
		return false, nil
	}
	if len(curExcluded) > 0 && isExcludedPath(path, curExcluded) {
		return false, nil
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := phiguard.Exec(ctx, tx, `
		UPDATE gv_nodes
		SET content = ?, summary = ?, sha256 = ?, token_est = ?, embed_mode = ?, embedding = ?, updated_at = ?
		WHERE id = ? AND kind = 'community' AND summary NOT LIKE '[AI] %'`,
		baseSummary, newSum, phiguard.OpaqueText(inputDigest), int(estimateTokens(newSum)), mode, phiguard.Opaque(encodeFloat32Vec(vec)), time.Now().UTC().Format(time.RFC3339), gateNodeID(id),
	)
	if err != nil {
		return false, err
	}
	affected, err := res.RowsAffected()
	if err != nil || affected == 0 {
		return false, err
	}
	if err := writeFTS(ctx, tx, id, "community", label, baseSummary, ftsSummaryText(label, baseSummary, newSum)); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func buildFTSQuery(raw string) string {
	toks := tokenizeForGraph(raw)
	if len(toks) == 0 {
		return ""
	}
	if len(toks) > 12 {
		toks = toks[:12]
	}
	parts := make([]string, 0, len(toks))
	for _, t := range toks {
		quoted := `"` + strings.ReplaceAll(t, `"`, `""`) + `"`
		parts = append(parts, quoted)
	}
	return strings.Join(parts, " OR ")
}

func clipToTokens(text string, maxTokens int) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || maxTokens <= 0 {
		return ""
	}
	if int(estimateTokens(trimmed)) <= maxTokens {
		return trimmed
	}
	runes := []rune(trimmed)
	ratio := 4
	if thaiRunePattern.MatchString(trimmed) {
		ratio = 2
	}
	limit := min(len(runes), max(32, maxTokens*ratio))
	return strings.TrimSpace(string(runes[:limit])) + "..."
}

// BuildContextPack retrieves and packs relevant nodes and relationship triples strictly within
// opts.BudgetTokens using hybrid Vector Cosine + FTS5 BM25 + RRF + 2-hop Graph expansion.
func (s *Store) BuildContextPack(ctx context.Context, query string, opts ContextPackOptions) (ContextPack, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	db, err := s.openGraphDB()
	if err != nil {
		return ContextPack{}, err
	}
	excluded, exErr := s.readExclusions()
	if exErr != nil {
		return ContextPack{}, fmt.Errorf("read exclusions: %w", exErr)
	}

	budget := opts.BudgetTokens
	if budget <= 0 {
		budget = defaultContextBudget
	}
	if budget < 512 {
		budget = 512
	}
	if budget > 16384 {
		budget = 16384
	}
	maxHops := opts.MaxHops
	if maxHops < 0 {
		maxHops = 0
	}
	if opts.MaxHops == 0 && opts.SeedLimit == 0 {
		// Default to 2 hops when caller uses zero-value ContextPackOptions.
		maxHops = 2
	}
	if maxHops > 2 {
		maxHops = 2
	}
	seedLimit := opts.SeedLimit
	if seedLimit <= 0 {
		seedLimit = 12
	}
	if seedLimit > 32 {
		seedLimit = 32
	}

	pack := ContextPack{
		Query:        Redact(strings.TrimSpace(query)),
		BudgetTokens: budget,
		EmbedMode:    "hash256",
		Nodes:        []GraphRetrievedNode{},
		Edges:        []GraphEdgeView{},
	}

	kindFilter := make(map[string]bool)
	for _, k := range opts.IncludeKinds {
		if trimmed := strings.TrimSpace(k); trimmed != "" {
			kindFilter[trimmed] = true
		}
	}
	// A shared viewer loses owner-only nodes before search and traversal, so neither the node,
	// its links, nor a node reached only through it can reach the pack.
	shared := !OwnerView(ctx)
	hiddenIDs, err := ownerOnlyNodeIDs(ctx, db)
	if err != nil {
		return ContextPack{}, fmt.Errorf("read hidden graph nodes: %w", err)
	}

	type memNode struct {
		id      string
		kind    string
		label   string
		path    string
		source  string
		content string
		summary string
		mode    string
		score   float64
		hop     int
		matches map[string]bool
		held    bool
	}
	nodesByID := make(map[string]*memNode, 64)
	addMatch := func(id string, score float64, matchKind string, hop int) *memNode {
		n, ok := nodesByID[id]
		if !ok {
			n = &memNode{id: id, hop: hop, matches: make(map[string]bool)}
			nodesByID[id] = n
		}
		n.score += score
		if hop < n.hop {
			n.hop = hop
		}
		if matchKind != "" {
			n.matches[matchKind] = true
		}
		return n
	}

	hashQueryVec := ComputeHashVector("", pack.Query)
	var neuralQueryVec []float32
	// Query text is content: a query holding patient data is searched locally and never sent to the embedder.
	if opts.Embedder != nil && pack.Query != "" && !holdsPatientData(query) {
		texts := []string{pack.Query}
		var vecs [][]float32
		var mName string
		var ok bool
		// A refused query keeps the hash vector: it searches, it is never stored.
		_ = phiguard.Do(texts, func() error { vecs, mName, ok = opts.Embedder(ctx, texts); return nil })
		if ok && len(vecs) == 1 && mName != "" {
			neuralQueryVec = normalizeVec32(vecs[0])
			pack.EmbedMode = "neural:" + mName
		}
	}

	// Leg 1: Vector Cosine Scan.
	type vecCand struct {
		node GraphNode
		sim  float64
	}
	var vecCands []vecCand
	if rows, qErr := db.QueryContext(ctx, `SELECT id, kind, label, path, source, content, summary, embed_mode, embedding FROM gv_nodes WHERE embedding IS NOT NULL`); qErr == nil {
		for rows.Next() {
			var gn GraphNode
			var blob []byte
			if rows.Scan(&gn.ID, &gn.Kind, &gn.Label, &gn.Path, &gn.Source, &gn.Content, &gn.Summary, &gn.EmbedMode, &blob) != nil {
				continue
			}
			if (len(kindFilter) > 0 && !kindFilter[gn.Kind]) || hiddenIDs[gn.ID] || (shared && ownerOnlyNode(gn.ID, gn.Kind)) {
				continue
			}
			if len(excluded) > 0 && (isExcludedPath(gn.Path, excluded) ||
				textMentionsExcludedPath(gn.Label, excluded) ||
				textMentionsExcludedPath(gn.Content, excluded) ||
				textMentionsExcludedPath(gn.Summary, excluded)) {
				continue
			}
			vec := decodeFloat32Vec(blob)
			if len(vec) == 0 {
				continue
			}
			var sim float64
			if len(neuralQueryVec) > 0 && gn.EmbedMode == pack.EmbedMode && len(vec) == len(neuralQueryVec) {
				sim = dotProduct32(neuralQueryVec, vec)
			} else if (gn.EmbedMode == "" || gn.EmbedMode == "hash256") && len(vec) == len(hashQueryVec) {
				sim = dotProduct32(hashQueryVec, vec)
			}
			if sim > 0.05 {
				vecCands = append(vecCands, vecCand{node: gn, sim: sim})
			}
		}
		_ = rows.Close()
	}
	sort.Slice(vecCands, func(i, j int) bool { return vecCands[i].sim > vecCands[j].sim })
	if len(vecCands) > seedLimit*2 {
		vecCands = vecCands[:seedLimit*2]
	}
	pack.VectorHits = len(vecCands)
	for rank, c := range vecCands {
		rrf := (1.0 / float64(60+rank+1)) + c.sim*0.15
		mn := addMatch(c.node.ID, rrf, "vector", 0)
		mn.kind = c.node.Kind
		mn.label = c.node.Label
		mn.path = c.node.Path
		mn.source = c.node.Source
		mn.content = c.node.Content
		mn.summary = c.node.Summary
		mn.mode = c.node.EmbedMode
	}

	// Leg 2: FTS5 BM25 search.
	if ftsQ := buildFTSQuery(pack.Query); ftsQ != "" {
		// Owner-only text lives in gv_fts_owner, so a shared viewer's bm25 corpus statistics never count it.
		fq := `SELECT node_id, bm25(gv_fts) FROM gv_fts WHERE gv_fts MATCH ? AND node_id NOT IN (SELECT id FROM gv_nodes WHERE ` + ownerOnlyNodeSQL + `) ORDER BY bm25(gv_fts) LIMIT ?`
		fArgs := []any{ftsQ, seedLimit * 2}
		if !shared {
			// bm25 scores from two corpora do not compare, so the owner's two lists interleave by rank.
			fq = `SELECT node_id, s FROM (
				SELECT node_id, s, row_number() OVER (ORDER BY s) AS r FROM (SELECT node_id, bm25(gv_fts) AS s FROM gv_fts WHERE gv_fts MATCH ?)
				UNION ALL
				SELECT node_id, s, row_number() OVER (ORDER BY s) FROM (SELECT node_id, bm25(gv_fts_owner) AS s FROM gv_fts_owner WHERE gv_fts_owner MATCH ?)
			) ORDER BY r, s LIMIT ?`
			fArgs = []any{ftsQ, ftsQ, seedLimit * 2}
		}
		fRows, fErr := phiguard.Query(ctx, db, fq, fArgs...)
		if fErr == nil {
			rank := 0
			for fRows.Next() {
				var id string
				var bm float64
				if fRows.Scan(&id, &bm) != nil || hiddenIDs[id] {
					continue
				}
				rank++
				addMatch(id, (1.0/float64(60+rank))+0.05, "fts", 0)
			}
			_ = fRows.Close()
			pack.FTSHits = rank
		}
	}

	// Sort seeds for multi-hop graph expansion.
	var seeds []*memNode
	for _, n := range nodesByID {
		seeds = append(seeds, n)
	}
	sort.Slice(seeds, func(i, j int) bool { return seeds[i].score > seeds[j].score })
	if len(seeds) > 8 {
		seeds = seeds[:8]
	}

	// Leg 3: Multi-hop Graph Traversal (BFS up to maxHops).
	var collectedEdges []GraphEdge
	if maxHops > 0 && len(seeds) > 0 {
		frontier := make([]string, 0, len(seeds))
		for _, sd := range seeds {
			frontier = append(frontier, sd.id)
		}
		seenEdges := make(map[string]bool)
		for hop := 1; hop <= maxHops && len(frontier) > 0; hop++ {
			placeholders := strings.Repeat("?,", len(frontier))
			placeholders = placeholders[:len(placeholders)-1]
			args := append(gateNodeIDs(frontier), gateNodeIDs(frontier)...)
			edgeScope := "1"
			if shared {
				edgeScope = sharedEdgeSQL
			}
			q := fmt.Sprintf(`SELECT src_id, dst_id, relation, weight FROM gv_edges e WHERE (src_id IN (%s) OR dst_id IN (%s)) AND %s ORDER BY weight DESC LIMIT 96`, placeholders, placeholders, edgeScope)
			eRows, eErr := phiguard.Query(ctx, db, q, args...)
			if eErr != nil {
				break
			}
			nextFrontierMap := make(map[string]bool)
			decay := math.Pow(0.55, float64(hop))
			for eRows.Next() {
				var ed GraphEdge
				if eRows.Scan(&ed.SrcID, &ed.DstID, &ed.Relation, &ed.Weight) != nil || hiddenIDs[ed.SrcID] || hiddenIDs[ed.DstID] {
					continue
				}
				eKey := ed.SrcID + "|" + ed.Relation + "|" + ed.DstID
				if !seenEdges[eKey] {
					seenEdges[eKey] = true
					collectedEdges = append(collectedEdges, ed)
				}
				srcNode, hasSrc := nodesByID[ed.SrcID]
				dstNode, hasDst := nodesByID[ed.DstID]
				if hasSrc && !hasDst {
					addMatch(ed.DstID, srcNode.score*ed.Weight*decay, "graph", hop)
					pack.GraphExpanded++
					nextFrontierMap[ed.DstID] = true
				} else if hasDst && !hasSrc {
					addMatch(ed.SrcID, dstNode.score*ed.Weight*decay, "graph", hop)
					pack.GraphExpanded++
					nextFrontierMap[ed.SrcID] = true
				}
			}
			_ = eRows.Close()
			frontier = frontier[:0]
			for id := range nextFrontierMap {
				frontier = append(frontier, id)
				if len(frontier) >= 16 {
					break
				}
			}
		}
	}

	// Hydrate any nodes discovered only via FTS or Graph edges.
	var missingIDs []string
	for id, mn := range nodesByID {
		if mn.label == "" {
			missingIDs = append(missingIDs, id)
		}
	}
	if len(missingIDs) > 0 {
		const chunk = 200
		for start := 0; start < len(missingIDs); start += chunk {
			end := min(len(missingIDs), start+chunk)
			ph := strings.Repeat("?,", end-start)
			ph = ph[:len(ph)-1]
			args := gateNodeIDs(missingIDs[start:end])
			q := fmt.Sprintf(`SELECT id, kind, label, path, source, content, summary, embed_mode FROM gv_nodes WHERE id IN (%s)`, ph)
			hRows, hErr := phiguard.Query(ctx, db, q, args...)
			if hErr != nil {
				return ContextPack{}, fmt.Errorf("hydrate graph nodes: %w", hErr)
			}
			for hRows.Next() {
				var id, k, lbl, p, src, cnt, sum, em string
				if hRows.Scan(&id, &k, &lbl, &p, &src, &cnt, &sum, &em) == nil {
					if mn, ok := nodesByID[id]; ok {
						mn.kind, mn.label, mn.path, mn.source, mn.content, mn.summary, mn.mode = k, lbl, p, src, cnt, sum, em
					}
				}
			}
			hIterErr := hRows.Err()
			_ = hRows.Close()
			if hIterErr != nil {
				return ContextPack{}, fmt.Errorf("hydrate graph nodes: %w", hIterErr)
			}
		}
	}

	// Filter & rank final candidates, enforcing current exclusions, transitive provenance, and tainted community invalidation.
	var closure graphExclusionClosure
	if len(excluded) > 0 {
		var pErr error
		closure, pErr = s.computeExcludedGraphNodes(ctx, db, excluded)
		if pErr != nil {
			return ContextPack{}, pErr
		}
	}
	eligibleSet := make(map[string]bool, len(nodesByID))
	var ranked []*memNode
	for id, mn := range nodesByID {
		// Checked again here to catch an owner-only node written after hiddenIDs was read.
		if mn.label == "" || hiddenIDs[id] || (shared && ownerOnlyNode(id, mn.kind)) {
			delete(nodesByID, id)
			continue
		}
		if len(excluded) > 0 && (closure.excludedNodes[id] || closure.taintedCommunities[id]) {
			delete(nodesByID, id)
			continue
		}
		// Check reads the stored text before Redact: a masked ID no longer holds.
		mn.held = pathHoldsPatientData(mn.path) || slices.ContainsFunc([]string{mn.label, mn.summary, mn.content, mn.source}, holdsPatientData)
		// Older stores can contain text indexed before the current redaction rules.
		mn.label, mn.summary, mn.content = Redact(mn.label), Redact(mn.summary), Redact(mn.content)
		mn.path, mn.source = Redact(mn.path), Redact(mn.source)
		eligibleSet[id] = true
		if len(kindFilter) > 0 && !kindFilter[mn.kind] {
			continue
		}
		ranked = append(ranked, mn)
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].score != ranked[j].score {
			return ranked[i].score > ranked[j].score
		}
		if ranked[i].hop != ranked[j].hop {
			return ranked[i].hop < ranked[j].hop
		}
		return ranked[i].id < ranked[j].id
	})

	// Reserve up to 15% of budget for graph edges connecting selected nodes.
	maxEdgeBudget := max(48, budget*15/100)
	maxNodeBudget := budget - maxEdgeBudget
	perNodeCap := min(320, max(96, maxNodeBudget/3))

	usedTokens := 0
	selectedSet := make(map[string]bool)
	var promptNodes strings.Builder
	for i, mn := range ranked {
		body := mn.content
		if body == "" {
			body = mn.summary
		} else if mn.summary != "" && !strings.HasPrefix(body, mn.summary) && mn.kind != "chunk" {
			body = mn.summary + "\n" + body
		}
		clipped := clipToTokens(body, perNodeCap)
		if clipped == "" {
			clipped = mn.label
		}
		var mKinds []string
		for mk := range mn.matches {
			mKinds = append(mKinds, mk)
		}
		sort.Strings(mKinds)
		origin := mn.path
		if origin == "" {
			origin = mn.source
		}
		line := fmt.Sprintf("%d. [%s | hop=%d | %s] %s (%s): %s\n",
			len(pack.Nodes)+1, mn.kind, mn.hop, strings.Join(mKinds, "+"), mn.label, origin, clipped)
		tokCost := int(estimateTokens(line))
		if i > 0 && usedTokens+tokCost > maxNodeBudget {
			break
		}
		if i == 0 && tokCost > budget {
			// Single top hit clipped tightly so budget is strictly respected.
			clipped = clipToTokens(body, max(64, budget-40))
			line = fmt.Sprintf("1. [%s | hop=%d | %s] %s (%s): %s\n",
				mn.kind, mn.hop, strings.Join(mKinds, "+"), mn.label, origin, clipped)
			tokCost = min(budget, int(estimateTokens(line)))
		}
		usedTokens += tokCost
		promptNodes.WriteString(line)
		selectedSet[mn.id] = true
		pack.held = pack.held || mn.held
		pack.Nodes = append(pack.Nodes, GraphRetrievedNode{
			ID:         mn.id,
			Kind:       mn.kind,
			Label:      mn.label,
			Path:       mn.path,
			Source:     mn.source,
			Snippet:    clipped,
			Score:      math.Round(mn.score*1000) / 1000,
			MatchKinds: mKinds,
			Hop:        mn.hop,
			TokenEst:   tokCost,
		})
	}

	sort.SliceStable(collectedEdges, func(i, j int) bool {
		di, dj := isDomainRelation(collectedEdges[i].Relation), isDomainRelation(collectedEdges[j].Relation)
		if di != dj {
			return di
		}
		if collectedEdges[i].Weight != collectedEdges[j].Weight {
			return collectedEdges[i].Weight > collectedEdges[j].Weight
		}
		if collectedEdges[i].SrcID != collectedEdges[j].SrcID {
			return collectedEdges[i].SrcID < collectedEdges[j].SrcID
		}
		return collectedEdges[i].DstID < collectedEdges[j].DstID
	})

	var promptEdges strings.Builder
	edgeTokens := 0
	for _, ed := range collectedEdges {
		if !eligibleSet[ed.SrcID] || !eligibleSet[ed.DstID] {
			continue
		}
		if !selectedSet[ed.SrcID] && !selectedSet[ed.DstID] {
			continue
		}
		srcLbl := ed.SrcID
		if n, ok := nodesByID[ed.SrcID]; ok && n.label != "" {
			srcLbl = n.label
		}
		dstLbl := ed.DstID
		if n, ok := nodesByID[ed.DstID]; ok && n.label != "" {
			dstLbl = n.label
		}
		line := fmt.Sprintf("- (%s) --%s--> (%s)\n", srcLbl, ed.Relation, dstLbl)
		tokCost := int(estimateTokens(line))
		if edgeTokens+tokCost > maxEdgeBudget || usedTokens+edgeTokens+tokCost > budget {
			break
		}
		edgeTokens += tokCost
		promptEdges.WriteString(line)
		pack.held = pack.held || nodesByID[ed.SrcID].held || nodesByID[ed.DstID].held
		pack.Edges = append(pack.Edges, GraphEdgeView{
			SrcID:    ed.SrcID,
			SrcLabel: srcLbl,
			Relation: ed.Relation,
			DstID:    ed.DstID,
			DstLabel: dstLbl,
			Weight:   ed.Weight,
		})
	}
	usedTokens += edgeTokens
	pack.UsedTokens = min(budget, usedTokens)

	var out strings.Builder
	if promptEdges.Len() > 0 {
		out.WriteString("[Graph Relations]\n")
		out.WriteString(promptEdges.String())
	}
	if promptNodes.Len() > 0 {
		fmt.Fprintf(&out, "[Retrieved Evidence (%d/%d tokens)]\n", pack.UsedTokens, pack.BudgetTokens)
		out.WriteString(promptNodes.String())
	}
	pack.FormattedPrompt = strings.TrimSpace(out.String())
	return pack, nil
}

type sqlQueryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

type graphExclusionClosure struct {
	excludedNodes      map[string]bool
	taintedCommunities map[string]bool
	labelByID          map[string]string
}

func exclusionsDigest(excluded []string) string {
	if len(excluded) == 0 {
		return ""
	}
	norm := make([]string, 0, len(excluded))
	for _, ex := range excluded {
		if trimmed := strings.TrimSpace(ex); trimmed != "" {
			norm = append(norm, filepath.Clean(trimmed))
		}
	}
	if len(norm) == 0 {
		return ""
	}
	sort.Strings(norm)
	sum := sha256.Sum256([]byte(strings.Join(norm, "\n")))
	return hex.EncodeToString(sum[:])
}

func isJSONLInsideDir(filePath, dirPath string) bool {
	cleanFile := filepath.Clean(strings.TrimSpace(filePath))
	cleanDir := filepath.Clean(strings.TrimSpace(dirPath))
	if cleanFile == "" || cleanDir == "" || !strings.EqualFold(filepath.Ext(cleanFile), ".jsonl") {
		return false
	}
	prefixCheck := func(f, d string) bool {
		return f != d && strings.HasPrefix(f, d+string(filepath.Separator))
	}
	if prefixCheck(cleanFile, cleanDir) {
		return true
	}
	resolvedFile, errF := filepath.EvalSymlinks(cleanFile)
	resolvedDir, errD := filepath.EvalSymlinks(cleanDir)
	return errF == nil && errD == nil && prefixCheck(filepath.Clean(resolvedFile), filepath.Clean(resolvedDir))
}

const (
	unverifiedProvenanceToken = "<unverified-provenance>"
	ocrPathPrefix             = "ocr-path:"
	ocrSourceLabelPrefix      = "ocr-source:"
	ocrV3ProvenancePrefix     = "ocr-v3:"
	ocrProvenancePrefix       = "ocr-v4:"
)

func ocrNodeProvenanceTag(fileSHA string, excluded []string) string {
	pol := exclusionsDigest(excluded)
	if pol == "" {
		pol = "none"
	}
	return ocrProvenancePrefix + pol + ":" + fileSHA
}

func extractFileSHA256(nodeSHA string) string {
	if strings.HasPrefix(nodeSHA, "file-sha256:") {
		return nodeSHA
	}
	if strings.HasPrefix(nodeSHA, ocrProvenancePrefix) || strings.HasPrefix(nodeSHA, ocrV3ProvenancePrefix) {
		if idx := strings.Index(nodeSHA, ":file-sha256:"); idx >= 0 {
			return nodeSHA[idx+1:]
		}
	}
	return ""
}

// ocrRowProvenance returns cleaned provenance paths for an OCR JSONL row,
// whether both image and originating manifest/source paths are verified absolute paths,
// and whether any provenance field matches excluded.
func ocrRowProvenance(row map[string]any, excluded []string) (paths []string, verified bool, excludedHit bool) {
	img, _ := row["image"].(string)
	srcPath, _ := row["source_path"].(string)
	pathStr, _ := row["path"].(string)
	cwdStr, _ := row["cwd"].(string)
	srcLabel, _ := row["source"].(string)

	imgClean := strings.TrimSpace(img)
	srcPathClean := strings.TrimSpace(srcPath)
	pathClean := strings.TrimSpace(pathStr)
	cwdClean := strings.TrimSpace(cwdStr)
	srcLabelClean := strings.TrimSpace(srcLabel)

	multiline := strings.ContainsAny(imgClean, "\r\n") ||
		strings.ContainsAny(srcPathClean, "\r\n") ||
		strings.ContainsAny(pathClean, "\r\n") ||
		strings.ContainsAny(cwdClean, "\r\n") ||
		strings.ContainsAny(srcLabelClean, "\r\n")

	hasImage := !multiline && imgClean != "" && filepath.IsAbs(imgClean)
	hasOrigin := !multiline && ((srcPathClean != "" && filepath.IsAbs(srcPathClean)) ||
		(pathClean != "" && filepath.IsAbs(pathClean)) ||
		(cwdClean != "" && filepath.IsAbs(cwdClean)))
	verified = hasImage && hasOrigin

	for _, candidate := range []string{imgClean, srcPathClean, pathClean, cwdClean} {
		if candidate == "" || strings.ContainsAny(candidate, "\r\n") {
			continue
		}
		clean := filepath.Clean(candidate)
		if filepath.IsAbs(clean) {
			paths = append(paths, clean)
		} else {
			paths = append(paths, ocrPathPrefix+clean)
		}
		if len(excluded) > 0 && (isExcludedPath(clean, excluded) || isExcludedPath(filepath.Dir(clean), excluded)) {
			excludedHit = true
		}
	}
	if srcLabelClean != "" && !strings.ContainsAny(srcLabelClean, "\r\n") {
		cleanSrc := filepath.Clean(srcLabelClean)
		if filepath.IsAbs(cleanSrc) {
			paths = append(paths, cleanSrc)
			if len(excluded) > 0 && (isExcludedPath(cleanSrc, excluded) || isExcludedPath(filepath.Dir(cleanSrc), excluded)) {
				excludedHit = true
			}
		} else {
			paths = append(paths, ocrSourceLabelPrefix+cleanSrc)
			if len(excluded) > 0 && IsExcluded(cleanSrc, excluded) {
				excludedHit = true
			}
		}
	}
	return paths, verified, excludedHit
}

// isPathOrImportExcluded checks multi-line node provenance paths and revalidates cached
// session/OCR JSONL paths against the active exclusion policy and indexed content hash,
// failing closed if unverified, replaced, empty, malformed, or unreadable.
func (s *Store) isPathOrImportExcluded(nodeKind, nodePath, nodeSHA string, excluded []string) bool {
	if len(excluded) == 0 {
		return false
	}
	if nodeKind == "ocr" && (strings.TrimSpace(nodePath) == "" ||
		(!strings.HasPrefix(nodeSHA, ocrProvenancePrefix) && !strings.HasPrefix(nodeSHA, ocrV3ProvenancePrefix))) {
		return true
	}
	for _, rawPart := range strings.Split(nodePath, "\n") {
		part := strings.TrimSpace(rawPart)
		if part == "" {
			continue
		}
		if part == unverifiedProvenanceToken {
			return true
		}
		if nodeKind == "ocr" && strings.HasPrefix(nodeSHA, ocrProvenancePrefix) && strings.HasPrefix(part, ocrPathPrefix) {
			rawRel := strings.TrimPrefix(part, ocrPathPrefix)
			if isExcludedPath(rawRel, excluded) || isExcludedPath(filepath.Dir(rawRel), excluded) {
				return true
			}
			continue
		}
		if nodeKind == "ocr" && strings.HasPrefix(part, ocrSourceLabelPrefix) {
			relSrc := strings.TrimPrefix(part, ocrSourceLabelPrefix)
			if IsExcluded(relSrc, excluded) {
				return true
			}
			// Conservatively evaluate literal path semantics for legacy 90a70c00 (ocr-v3:) nodes.
			if strings.HasPrefix(nodeSHA, ocrV3ProvenancePrefix) &&
				(isExcludedPath(part, excluded) || isExcludedPath(filepath.Dir(part), excluded)) {
				return true
			}
			continue
		}
		if isExcludedPath(part, excluded) ||
			((filepath.IsAbs(part) || (nodeKind == "ocr" && strings.HasPrefix(nodeSHA, ocrV3ProvenancePrefix))) &&
				isExcludedPath(filepath.Dir(part), excluded)) {
			return true
		}
		if s != nil && isJSONLInsideDir(part, s.SessionsDir()) {
			if !strings.HasPrefix(nodeSHA, "file-sha256:") {
				return true
			}
			matched := false
			meta, rErr := streamStrictJSONL(part, func(_ []byte, row map[string]any) bool {
				if cwd, ok := row["cwd"].(string); ok && isExcludedPath(cwd, excluded) {
					matched = true
					return false
				}
				return true
			})
			if rErr != nil || matched || meta.sha256 != nodeSHA {
				return true
			}
		}
		if s != nil && isJSONLInsideDir(part, s.OCRDir()) {
			expectedFileSHA := extractFileSHA256(nodeSHA)
			if expectedFileSHA == "" {
				return true
			}
			matched := false
			meta, rErr := streamStrictJSONL(part, func(_ []byte, row map[string]any) bool {
				_, verified, excludedHit := ocrRowProvenance(row, excluded)
				if !verified || excludedHit {
					matched = true
					return false
				}
				return true
			})
			if rErr != nil || matched || meta.sha256 != expectedFileSHA {
				return true
			}
		}
	}
	return false
}

// computeExcludedGraphNodes calculates the transitive provenance closure of excluded nodes
// (ignoring unsupervised SIMILAR_TO hints) and identifies retained community hubs whose cached
// AI summaries may contain snippets from an excluded source or subfolder.
func (s *Store) computeExcludedGraphNodes(ctx context.Context, q sqlQueryer, excluded []string) (graphExclusionClosure, error) {
	closure := graphExclusionClosure{
		excludedNodes:      make(map[string]bool),
		taintedCommunities: make(map[string]bool),
		labelByID:          make(map[string]string),
	}
	curDigest := exclusionsDigest(excluded)
	if len(excluded) == 0 || curDigest == "" {
		return closure, nil
	}
	rows, err := q.QueryContext(ctx, `SELECT id, kind, path, label, content, summary, sha256 FROM gv_nodes`)
	if err != nil {
		return graphExclusionClosure{}, fmt.Errorf("provenance node lookup: %w", err)
	}
	kindByID := make(map[string]string)
	pathByID := make(map[string]string)
	summaryByID := make(map[string]string)
	shaByID := make(map[string]string)
	for rows.Next() {
		var id, kind, p, lbl, cnt, sum, sha string
		if sErr := rows.Scan(&id, &kind, &p, &lbl, &cnt, &sum, &sha); sErr != nil {
			_ = rows.Close()
			return graphExclusionClosure{}, fmt.Errorf("provenance node scan: %w", sErr)
		}
		kindByID[id] = kind
		pathByID[id] = p
		summaryByID[id] = sum
		shaByID[id] = sha
		closure.labelByID[id] = lbl
		if s.isPathOrImportExcluded(kind, p, sha, excluded) ||
			textMentionsExcludedPath(lbl, excluded) ||
			textMentionsExcludedPath(cnt, excluded) ||
			textMentionsExcludedPath(sum, excluded) {
			closure.excludedNodes[id] = true
		}
	}
	if rErr := rows.Err(); rErr != nil {
		_ = rows.Close()
		return graphExclusionClosure{}, fmt.Errorf("provenance node iteration: %w", rErr)
	}
	if cErr := rows.Close(); cErr != nil {
		return graphExclusionClosure{}, fmt.Errorf("provenance node close: %w", cErr)
	}

	// Any exclusion policy change invalidates previously generated [AI] community summaries
	// because Stage 5 can pull text from sibling roots by label without explicit provenance edges.
	for id, kind := range kindByID {
		if kind != "community" || closure.excludedNodes[id] || !strings.HasPrefix(summaryByID[id], "[AI] ") {
			continue
		}
		if shaByID[id] != curDigest {
			closure.taintedCommunities[id] = true
		}
	}

	// Always validate edge provenance table even if excludedNodes is empty so broken schemas fail closed.
	eRows, err := q.QueryContext(ctx, `SELECT src_id, dst_id, relation FROM gv_edges`)
	if err != nil {
		return graphExclusionClosure{}, fmt.Errorf("provenance edge lookup: %w", err)
	}
	type edgePair struct {
		src string
		dst string
		rel string
	}
	var edges []edgePair
	for eRows.Next() {
		var e edgePair
		if sErr := eRows.Scan(&e.src, &e.dst, &e.rel); sErr != nil {
			_ = eRows.Close()
			return graphExclusionClosure{}, fmt.Errorf("provenance edge scan: %w", sErr)
		}
		edges = append(edges, e)
	}
	if rErr := eRows.Err(); rErr != nil {
		_ = eRows.Close()
		return graphExclusionClosure{}, fmt.Errorf("provenance edge iteration: %w", rErr)
	}
	if cErr := eRows.Close(); cErr != nil {
		return graphExclusionClosure{}, fmt.Errorf("provenance edge close: %w", cErr)
	}

	isDependentKind := func(k string) bool {
		return k == "task_memory" || k == "task" || k == "chunk"
	}
	isTaskMemoryOrTask := func(k string) bool {
		return k == "task_memory" || k == "task"
	}
	for changed := true; changed; {
		changed = false
		for _, e := range edges {
			if strings.EqualFold(e.rel, "SIMILAR_TO") {
				continue
			}
			// From excluded nodes: taint dependent task/task_memory/chunk AND retained [AI] communities.
			for _, pair := range [2][2]string{{e.src, e.dst}, {e.dst, e.src}} {
				from, to := pair[0], pair[1]
				if closure.excludedNodes[from] && !closure.excludedNodes[to] {
					if isDependentKind(kindByID[to]) {
						closure.excludedNodes[to] = true
						changed = true
					} else if kindByID[to] == "community" && strings.HasPrefix(summaryByID[to], "[AI] ") && !closure.taintedCommunities[to] {
						closure.taintedCommunities[to] = true
						changed = true
					}
				}
				if closure.taintedCommunities[from] && !closure.excludedNodes[to] && isTaskMemoryOrTask(kindByID[to]) {
					closure.excludedNodes[to] = true
					changed = true
				}
			}
		}
	}
	return closure, nil
}

// missingGraphPaths lists file and folder nodes under a scanned root that are no longer on disk.
func missingGraphPaths(ctx context.Context, q sqlQueryer, roots []string) ([]string, error) {
	if len(roots) == 0 {
		return nil, nil
	}
	rows, err := q.QueryContext(ctx, `SELECT path FROM gv_nodes WHERE kind IN ('file', 'folder')`)
	if err != nil {
		return nil, fmt.Errorf("missing path lookup: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var gone []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, fmt.Errorf("missing path scan: %w", err)
		}
		for _, r := range roots {
			if strings.HasPrefix(p, r+string(filepath.Separator)) {
				if _, sErr := os.Lstat(p); os.IsNotExist(sErr) {
					gone = append(gone, p)
				}
				break
			}
		}
	}
	return gone, rows.Err()
}

// pruneExcludedGraphNodes deletes excluded nodes + dependent provenance closures and invalidates
// tainted community AI summaries atomically inside one transaction, acquiring the store lock.
func (s *Store) pruneExcludedGraphNodes(excluded []string) error {
	unlock, err := s.lockStore()
	if err != nil {
		return err
	}
	defer unlock()
	return s.pruneExcludedGraphNodesLocked(excluded)
}

func (s *Store) pruneExcludedGraphNodesLocked(excluded []string) error {
	if s == nil || len(excluded) == 0 {
		return nil
	}
	if _, err := os.Stat(s.GraphDBFile()); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("stat graph db: %w", err)
	}
	db, err := s.openGraphDB()
	if err != nil {
		return fmt.Errorf("open graph db: %w", err)
	}
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin prune tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	ctx := context.Background()
	closure, err := s.computeExcludedGraphNodes(ctx, tx, excluded)
	if err != nil {
		return err
	}
	if len(closure.excludedNodes) == 0 && len(closure.taintedCommunities) == 0 {
		return nil
	}

	dropIDs := make([]string, 0, len(closure.excludedNodes))
	for id := range closure.excludedNodes {
		dropIDs = append(dropIDs, id)
	}
	sort.Strings(dropIDs)
	for _, id := range dropIDs {
		if _, err := tx.ExecContext(ctx, `DELETE FROM gv_edges WHERE src_id = ? OR dst_id = ?`, id, id); err != nil {
			return fmt.Errorf("delete graph edges for %s: %w", id, err)
		}
		if err := deleteFTS(ctx, tx, id); err != nil {
			return fmt.Errorf("delete graph fts for %s: %w", id, err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM gv_nodes WHERE id = ?`, id); err != nil {
			return fmt.Errorf("delete graph node %s: %w", id, err)
		}
	}

	taintedIDs := make([]string, 0, len(closure.taintedCommunities))
	for id := range closure.taintedCommunities {
		taintedIDs = append(taintedIDs, id)
	}
	sort.Strings(taintedIDs)
	now := time.Now().UTC().Format(time.RFC3339)
	for _, id := range taintedIDs {
		if err := resetCommunitySummaryTx(ctx, tx, id, closure.labelByID[id], now); err != nil {
			return err
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit prune tx: %w", err)
	}
	return nil
}

// resetCommunitySummaryTx replaces a community's summary with its plain hub label, so no [AI]
// summary keeps quoting nodes that were removed.
func resetCommunitySummaryTx(ctx context.Context, tx *sql.Tx, id, label, now string) error {
	safeLabel := strings.TrimSpace(label)
	if safeLabel == "" {
		safeLabel = id
	}
	safeSummary := safeLabel + " (community hub)"
	vecBytes := phiguard.Opaque(encodeFloat32Vec(ComputeHashVector(safeLabel, safeSummary)))
	tokEst := int(estimateTokens(safeSummary))
	if _, err := phiguard.Exec(ctx, tx, `
		UPDATE gv_nodes
		SET summary = ?, content = ?, sha256 = '', embed_mode = 'hash256', embedding = ?, token_est = ?, updated_at = ?
		WHERE id = ?`,
		safeSummary, safeSummary, vecBytes, tokEst, now, gateNodeID(id),
	); err != nil {
		return fmt.Errorf("invalidate community summary %s: %w", id, err)
	}
	if err := writeFTS(ctx, tx, id, "community", safeLabel, safeSummary, safeSummary); err != nil {
		return fmt.Errorf("reinsert community fts %s: %w", id, err)
	}
	return nil
}

// UpsertMemoryNode writes a checkpoint/task memory node and edges directly into the Graph-Vector index.
func (s *Store) UpsertMemoryNode(ctx context.Context, id, label, content, summary string, linkedNodeIDs []string, embedder EmbedderFunc) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("memory node id required")
	}
	db, err := s.openGraphDB()
	if err != nil {
		return err
	}
	if err := phiguard.Check(phiguard.Field{Name: "label", Text: label}, phiguard.Field{Name: "content", Text: content}, phiguard.Field{Name: "summary", Text: summary}); err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	label = Redact(label)
	cleanContent := Redact(strings.TrimSpace(content))
	cleanSummary := Redact(strings.TrimSpace(summary))

	vec := ComputeHashVector(label, cleanSummary+" "+cleanContent)
	mode := "hash256"
	if embedder != nil {
		texts := []string{label + "\n" + cleanSummary + "\n" + clipToTokens(cleanContent, 300)}
		var vecs [][]float32
		var mName string
		var ok bool
		// The node stores what it embeds, so a refused embed text refuses the node.
		if err := phiguard.Do(texts, func() error { vecs, mName, ok = embedder(ctx, texts); return nil }); err != nil {
			return err
		}
		if ok && len(vecs) == 1 && mName != "" {
			vec = normalizeVec32(vecs[0])
			mode = "neural:" + mName
		}
	}

	node := GraphNode{
		ID:        id,
		Kind:      "task_memory",
		Label:     label,
		Source:    "long_term_task",
		Content:   cleanContent,
		Summary:   cleanSummary,
		MTime:     time.Now().Unix(),
		Size:      int64(len(cleanContent)),
		TokenEst:  int(estimateTokens(label + " " + cleanSummary + " " + cleanContent)),
		EmbedMode: mode,
		Vec:       vec,
		UpdatedAt: now,
	}
	if err := flushNodesBatch(ctx, db, []GraphNode{node}); err != nil {
		return err
	}
	var edges []GraphEdge
	for idx, target := range linkedNodeIDs {
		target = strings.TrimSpace(target)
		if target == "" || target == id {
			continue
		}
		rel := "REFERENCES"
		weight := 0.8
		if idx == 0 && strings.HasPrefix(target, "task:") {
			rel = "CHECKPOINT_OF"
			weight = 1.0
		}
		edges = append(edges, GraphEdge{
			SrcID:     id,
			DstID:     target,
			Relation:  rel,
			Weight:    weight,
			UpdatedAt: now,
		})
	}
	return flushEdgesBatch(ctx, db, edges)
}

func filterAllowedPaths(paths, excluded []string) []string {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			continue
		}
		if len(excluded) > 0 && isExcludedPath(trimmed, excluded) {
			continue
		}
		out = append(out, trimmed)
	}
	return out
}

// ListPipelineRuns returns the most recent Graph-Vector pipeline execution records.
func (s *Store) ListPipelineRuns(ctx context.Context, limit int) ([]PipelineRun, error) {
	db, err := s.openGraphDB()
	if err != nil {
		return nil, err
	}
	excluded, exErr := s.readExclusions()
	if exErr != nil {
		return nil, fmt.Errorf("read exclusions: %w", exErr)
	}
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	rows, err := db.QueryContext(ctx, `
		SELECT id, status, stage, roots_json, total_items, processed_items,
		       skipped_unchanged, nodes_written, edges_written, vectors_indexed,
		       embed_mode, duration_ms, error, started_at, updated_at, finished_at,
		       skipped_patient_data, owner_counts_json
		FROM gv_pipeline_runs ORDER BY started_at DESC, rowid DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	runs := make([]PipelineRun, 0, limit)
	for rows.Next() {
		var r PipelineRun
		var rootsRaw, ownerRaw string
		if err := rows.Scan(
			&r.ID, &r.Status, &r.Stage, &rootsRaw, &r.TotalItems, &r.ProcessedItems,
			&r.SkippedUnchanged, &r.NodesWritten, &r.EdgesWritten, &r.VectorsIndexed,
			&r.EmbedMode, &r.DurationMS, &r.Error, &r.StartedAt, &r.UpdatedAt, &r.FinishedAt,
			&r.SkippedPatientData, &ownerRaw,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(rootsRaw), &r.Roots)
		r.Roots = slices.DeleteFunc(filterAllowedPaths(r.Roots, excluded), pathHoldsPatientData) // rows stored before r7
		r.readOwnerCounts(ownerRaw)
		runs = append(runs, r.forView(ctx))
	}
	return runs, rows.Err()
}

// GraphStats returns node/edge/vector inventory, top communities, and last run telemetry.
func (s *Store) GraphStats(ctx context.Context) (GraphStats, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	db, err := s.openGraphDB()
	if err != nil {
		return GraphStats{}, err
	}
	excluded, exErr := s.readExclusions()
	if exErr != nil {
		return GraphStats{}, fmt.Errorf("read exclusions: %w", exErr)
	}
	var closure graphExclusionClosure
	if len(excluded) > 0 {
		closure, err = s.computeExcludedGraphNodes(ctx, db, excluded)
		if err != nil {
			return GraphStats{}, err
		}
	}
	dbFile := s.GraphDBFile()
	stats := GraphStats{
		DBPath:         filepath.Base(dbFile), // the server's own directory is not the caller's data, and its digits read as an ID (D3i)
		NodesByKind:    make(map[string]int),
		TopCommunities: []CommunityHub{},
		EmbedMode:      "hash256",
	}
	// The file size grows with the owner's sessions, so only the owner sees it.
	if info, sErr := os.Stat(dbFile); sErr == nil && OwnerView(ctx) {
		stats.DBBytes = info.Size()
	}

	// A shared viewer's counts leave out owner-only nodes and every link touching one.
	nodeScope, edgeScope, srcScope := "1", "1", "1"
	if !OwnerView(ctx) {
		nodeScope = "NOT " + ownerOnlyNodeSQL
		srcScope = "e.owner_legacy = 0 AND NOT EXISTS (SELECT 1 FROM gv_nodes WHERE id = e.src_id AND " + ownerOnlyNodeSQL + ")"
		edgeScope = sharedEdgeSQL
	}
	if rows, qErr := phiguard.Query(ctx, db, `SELECT kind, COUNT(*) FROM gv_nodes WHERE `+nodeScope+` GROUP BY kind`); qErr == nil {
		for rows.Next() {
			var k string
			var cnt int
			if rows.Scan(&k, &cnt) == nil {
				stats.NodesByKind[k] = cnt
				stats.TotalNodes += cnt
			}
		}
		_ = rows.Close()
	}
	_ = phiguard.QueryRow(ctx, db, `SELECT COUNT(*) FROM gv_edges e WHERE `+edgeScope).Scan(&stats.TotalEdges)
	_ = phiguard.QueryRow(ctx, db, `SELECT COUNT(*) FROM gv_nodes WHERE embedding IS NOT NULL AND `+nodeScope).Scan(&stats.VectorsIndexed)
	_ = phiguard.QueryRow(ctx, db, `SELECT embed_mode FROM gv_nodes WHERE embed_mode != '' AND `+nodeScope+` GROUP BY embed_mode ORDER BY COUNT(*) DESC LIMIT 1`).Scan(&stats.EmbedMode)

	if runs, rErr := s.ListPipelineRuns(ctx, 1); rErr == nil && len(runs) > 0 {
		last := runs[0]
		stats.LastRun = &last
	}

	cRows, cErr := phiguard.Query(ctx, db, `
		SELECT n.id, n.label, n.path, n.summary,
		       (SELECT COUNT(*) FROM gv_edges e WHERE e.dst_id = n.id AND `+srcScope+`) AS degree
		FROM gv_nodes n
		WHERE n.kind IN ('community', 'project') AND `+nodeScope+`
		ORDER BY degree DESC, n.updated_at DESC
		LIMIT 50`)
	if cErr != nil {
		return GraphStats{}, fmt.Errorf("query top communities: %w", cErr)
	}
	defer cRows.Close()
	for cRows.Next() {
		var c CommunityHub
		if sErr := cRows.Scan(&c.ID, &c.Label, &c.Path, &c.Summary, &c.NodeCount); sErr != nil {
			return GraphStats{}, fmt.Errorf("scan top community: %w", sErr)
		}
		if len(excluded) > 0 {
			if closure.excludedNodes[c.ID] {
				continue
			}
			if closure.taintedCommunities[c.ID] {
				safeLabel := strings.TrimSpace(c.Label)
				if safeLabel == "" {
					safeLabel = c.ID
				}
				c.Summary = safeLabel + " (community hub)"
			}
		}
		stats.TopCommunities = append(stats.TopCommunities, c)
		if len(stats.TopCommunities) >= 10 {
			break
		}
	}
	if err := cRows.Err(); err != nil {
		return GraphStats{}, fmt.Errorf("iterate top communities: %w", err)
	}
	return stats, nil
}

// packHoldsPatientData screens every retrieved node and edge, name by name, before the pack is sent to a model.
func packHoldsPatientData(p ContextPack) bool {
	if p.held {
		return true
	}
	for _, n := range p.Nodes {
		if pathHoldsPatientData(n.Path) || slices.ContainsFunc([]string{n.Label, n.Source, n.Snippet}, holdsPatientData) {
			return true
		}
	}
	return slices.ContainsFunc(p.Edges, func(e GraphEdgeView) bool {
		return holdsPatientData(e.SrcLabel + "\n" + e.Relation + "\n" + e.DstLabel)
	})
}

// holdsPatientData reports whether text carries a patient identifier phiguard.Check refuses.
func holdsPatientData(text string) bool {
	return phiguard.Check(phiguard.Field{Name: "text", Text: text}) != nil
}

// pathHoldsPatientData screens a path one folder per line, so digits in two folders never join
// into one national ID ("1341766125/005" in a temp folder did) while "HN 651187" in one still counts.
func pathHoldsPatientData(path string) bool {
	p := filepath.ToSlash(path)
	// Then exactly as written (D3g): "An/651187" and "1/1017/00230/70/8" read as identifiers only whole.
	return holdsPatientData(strings.ReplaceAll(p, "/", "\n")) || holdsPatientData(p)
}

// writeScreened is the last check before a Data Factory file is written (D3g): the gate reads the exact
// name below dir and the exact bytes, after CleanName, encoding and every other transform. The earlier
// checks stay; this one decides.
func writeScreened(dir, rel string, data []byte) error {
	if pathHoldsPatientData(rel) || holdsPatientData(string(data)) {
		return errHeldPatientData
	}
	return phiguard.WriteFile(dir, rel, data, 0o600)
}

// ownerOnlyNodeIDs returns the IDs of every owner-only node when ctx is a shared viewer; nil for the owner.
func ownerOnlyNodeIDs(ctx context.Context, db *sql.DB) (map[string]bool, error) {
	if OwnerView(ctx) {
		return nil, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT id FROM gv_nodes WHERE `+ownerOnlyNodeSQL)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make(map[string]bool)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids[id] = true
	}
	return ids, rows.Err()
}

// migrateSharedRoleMeta derives shared role metadata from configured values for roles a shared build never wrote, in
// one transaction so a concurrent open cannot wipe a shared build made after the version is set.
func migrateSharedRoleMeta(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var version int
	if err := tx.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	where := `WHERE shared_updated_at = ''` // roles added since, by a write that set no shared metadata
	if version < 1 {
		where = ""
	}
	if _, err := phiguard.Exec(context.Background(), tx, `UPDATE gv_bot_roles SET
		shared_base_model = CASE WHEN status IN ('ready','baseline') AND active_model = '' AND last_finetuned_at = ''
			THEN base_model ELSE '' END,
		shared_status = CASE WHEN status IN ('ready','baseline') THEN status ELSE 'ready' END,
		shared_last_finetuned_at = '',
		shared_updated_at = ? `+where, time.Now().UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	if version < 1 {
		if _, err := tx.Exec(`PRAGMA user_version = 1`); err != nil {
			return err
		}
	}
	return tx.Commit()
}
