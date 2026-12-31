package datafactory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// The owner's own AI work (chat sessions and their transcripts, agents, long-term tasks, task
// memory, agent usage and reports built from them) is owner-only on every read path. This file is
// the single rule: store reads ask ownerView(ctx), graph reads ask ownerOnlyNode. Callers that act
// for a signed-in user mark the context with ViewAs; an unmarked context is the machine owner's own
// local use (CLI, MCP over stdio, the store's internal jobs). The daemon marks every request shared
// before it knows the actor, so a handler that forgets to mark fails closed.

// ErrOwnerOnly is returned when a shared (non-owner) viewer asks for owner-only data.
var ErrOwnerOnly = errors.New("owner_only")

type viewerKey struct{}

// ViewAs marks ctx with who is reading: the owner (true) or a shared viewer such as a bound admin.
func ViewAs(ctx context.Context, owner bool) context.Context {
	return context.WithValue(ctx, viewerKey{}, owner)
}

// OwnerView reports whether ctx reads as the owner. Unmarked contexts are the local owner.
func OwnerView(ctx context.Context) bool {
	if ctx == nil { // the callers' old fallback was context.Background(), the local owner
		return true
	}
	owner, marked := ctx.Value(viewerKey{}).(bool)
	return !marked || owner
}

// RequireOwnerView returns ErrOwnerOnly for a shared viewer.
func RequireOwnerView(ctx context.Context) error {
	if OwnerView(ctx) {
		return nil
	}
	return ErrOwnerOnly
}

var ownerOnlyKinds = map[string]bool{"session": true, "agent": true, "task": true, "task_memory": true}

// sessionChunkPrefix marks chunk nodes that hold session transcript text (kind "chunk").
const sessionChunkPrefix = "chunk:session:"

// ownerNodePrefix marks any other node derived from the owner's sessions (projects, policies they cite).
const ownerNodePrefix = "owner:"

// ownerOnlyNode reports whether a graph node belongs to the owner's own AI work.
func ownerOnlyNode(id, kind string) bool {
	return ownerOnlyKinds[kind] || strings.HasPrefix(id, sessionChunkPrefix) || strings.HasPrefix(id, ownerNodePrefix)
}

// ownerOnlyNodeSQL selects the same nodes as ownerOnlyNode, for gv_nodes rows, plus rows written before
// the owner-only split (owner_legacy) that no pipeline run has rewritten yet.
const ownerOnlyNodeSQL = `(kind IN ('session','agent','task','task_memory') OR substr(id, 1, 14) = 'chunk:session:' OR substr(id, 1, 6) = 'owner:' OR owner_legacy = 1)`

// sharedEdgeSQL holds for a gv_edges row aliased e when it is not a pre-split legacy edge and neither
// end is an owner-only node.
const sharedEdgeSQL = "e.owner_legacy = 0 AND NOT EXISTS (SELECT 1 FROM gv_nodes WHERE id IN (e.src_id, e.dst_id) AND " + ownerOnlyNodeSQL + ")"

// ownerCounts is the part of a pipeline run's counters that came from the owner's sessions.
type ownerCounts struct {
	Total     int `json:"total"`
	Processed int `json:"processed"`
	Unchanged int `json:"unchanged"`
	Patient   int `json:"patient"`
	Nodes     int `json:"nodes"` // also the owner's share of vectors_indexed
	Edges     int `json:"edges"`
	// HeldOwnerNodes marks a run from r7 on, whose Patient counts held owner-only nodes too.
	HeldOwnerNodes bool `json:"held_owner_nodes,omitempty"`
}

// forView returns the run as ctx may see it: shared viewers get the counters without the owner's share.
func (r PipelineRun) forView(ctx context.Context) PipelineRun {
	r.Error = publicMessage(r.Error) // events, returns and listed rows, stored before r8 too
	if OwnerView(ctx) {
		return r
	}
	o := r.owner
	r.TotalItems -= o.Total
	r.ProcessedItems -= o.Processed
	r.SkippedUnchanged -= o.Unchanged
	r.SkippedPatientData -= o.Patient
	r.NodesWritten -= o.Nodes
	r.VectorsIndexed -= o.Nodes
	r.EdgesWritten -= o.Edges
	r.owner = ownerCounts{}
	return r
}

// readOwnerCounts decodes gv_pipeline_runs.owner_counts_json. A run recorded before the split (”)
// cannot tell its shares apart, so all of its counters count as the owner's.
func (r *PipelineRun) readOwnerCounts(raw string) {
	if raw == "" {
		r.owner = ownerCounts{r.TotalItems, r.ProcessedItems, r.SkippedUnchanged, r.SkippedPatientData, r.NodesWritten, r.EdgesWritten, true}
		return
	}
	_ = json.Unmarshal([]byte(raw), &r.owner)
	if !r.owner.HeldOwnerNodes { // an older run counted held owner-only nodes in the admin share: all held items are the owner's
		r.owner.Patient = r.SkippedPatientData
	}
}

// markLegacyGraph runs once, when the owner_legacy columns are added: rows written before the owner-only
// split cannot be proven non-owner, so they read as owner-only until a pipeline run rewrites them.
// Nothing is deleted and no row count changes.
func markLegacyGraph(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`ALTER TABLE gv_nodes ADD COLUMN owner_legacy INTEGER NOT NULL DEFAULT 0`); err != nil {
		if strings.Contains(err.Error(), "duplicate column") {
			return nil
		}
		return err
	}
	for _, q := range []string{
		`ALTER TABLE gv_edges ADD COLUMN owner_legacy INTEGER NOT NULL DEFAULT 0`,
		`UPDATE gv_nodes SET owner_legacy = 1`,
		`UPDATE gv_edges SET owner_legacy = 1`,
	} {
		if _, err := phiguard.Exec(context.Background(), tx, q); err != nil {
			return fmt.Errorf("mark pre-split graph rows owner-only: %w", err)
		}
	}
	return tx.Commit()
}

// parkLegacyFTS moves the search rows of nodes still marked legacy into gv_fts_owner, so shared bm25
// statistics stop counting them. It runs after each pipeline commit; a rewrite clears the mark.
func parkLegacyFTS(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	const legacy = `node_id IN (SELECT id FROM gv_nodes WHERE owner_legacy = 1)`
	if _, err := tx.ExecContext(ctx, `INSERT INTO gv_fts_owner(node_id, label, content, summary) SELECT node_id, label, content, summary FROM gv_fts WHERE `+legacy); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM gv_fts WHERE `+legacy); err != nil {
		return err
	}
	return tx.Commit()
}

// writeFTS replaces a node's search row. Owner-only and still-legacy nodes go to gv_fts_owner, so the
// bm25 corpus statistics a shared viewer's search uses never count them.
func writeFTS(ctx context.Context, tx *sql.Tx, id, kind, label, content, summary string) error {
	if err := deleteFTS(ctx, tx, id); err != nil {
		return err
	}
	var legacy int
	if err := tx.QueryRowContext(ctx, `SELECT owner_legacy FROM gv_nodes WHERE id = ?`, id).Scan(&legacy); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	table := "gv_fts"
	if legacy == 1 || ownerOnlyNode(id, kind) {
		table = "gv_fts_owner"
	}
	_, err := phiguard.Exec(ctx, tx, `INSERT INTO `+table+`(node_id, label, content, summary) VALUES (?, ?, ?, ?)`, gateNodeID(id), label, content, summary)
	return err
}

// deleteFTS removes a node's search row from whichever table holds it.
func deleteFTS(ctx context.Context, tx *sql.Tx, id string) error {
	for _, table := range []string{"gv_fts", "gv_fts_owner"} {
		if _, err := phiguard.Exec(ctx, tx, `DELETE FROM `+table+` WHERE node_id = ?`, gateNodeID(id)); err != nil {
			return err
		}
	}
	return nil
}

// ForView hides the counts a sweep drew from the owner's transcripts: a shared viewer gets the action, not its totals.
func (r CollectResult) ForView(ctx context.Context) CollectResult {
	if OwnerView(ctx) {
		return r
	}
	return CollectResult{Sources: []CollectSourceStats{}, Export: r.Export.ForView(ctx)} // ReReadAll says whether the owner has stored sessions
}

// ForView keeps only what the upload itself shows; merged and exported counts depend on the owner's stored sessions.
func (r ImportResult) ForView(ctx context.Context) ImportResult {
	if OwnerView(ctx) {
		return r
	}
	return ImportResult{TotalConversations: r.TotalConversations, SkippedPatientData: r.SkippedPatientData, Export: r.Export.ForView(ctx)}
}

// ForView hides the export totals, which count the owner's transcripts.
func (r ExportResult) ForView(ctx context.Context) ExportResult {
	if OwnerView(ctx) {
		return r
	}
	return ExportResult{TrainFile: r.TrainFile, TrainBriefsFile: r.TrainBriefsFile}
}
