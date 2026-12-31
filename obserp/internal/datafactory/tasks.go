package datafactory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// TaskStepInput defines one user-provided or planner-generated step for a long-term task.
type TaskStepInput struct {
	Title string `json:"title"`
	Query string `json:"query"`
}

// TaskStep represents one checkpointed execution unit inside a LongTermTask.
type TaskStep struct {
	ID                string   `json:"id"`
	TaskID            string   `json:"task_id"`
	StepIndex         int      `json:"step_index"`
	Title             string   `json:"title"`
	Query             string   `json:"query"`
	Status            string   `json:"status"` // "pending" | "running" | "done" | "failed"
	ContextTokensUsed int      `json:"context_tokens_used"`
	RetrievedNodes    []string `json:"retrieved_nodes"`
	Output            string   `json:"output"`
	Error             string   `json:"error,omitempty"`
	StartedAt         string   `json:"started_at,omitempty"`
	FinishedAt        string   `json:"finished_at,omitempty"`
}

// LongTermTask represents a resumable, short-context-safe multi-step workflow task.
type LongTermTask struct {
	ID                  string     `json:"id"`
	Title               string     `json:"title"`
	Goal                string     `json:"goal"`
	Status              string     `json:"status"` // "pending" | "running" | "paused" | "completed" | "failed"
	Model               string     `json:"model,omitempty"`
	Locale              string     `json:"locale"`
	ContextBudgetTokens int        `json:"context_budget_tokens"`
	CurrentStep         int        `json:"current_step"`
	TotalSteps          int        `json:"total_steps"`
	WorkingMemory       string     `json:"working_memory,omitempty"`
	FinalOutput         string     `json:"final_output,omitempty"`
	Error               string     `json:"error,omitempty"`
	CreatedAt           string     `json:"created_at"`
	UpdatedAt           string     `json:"updated_at"`
	Steps               []TaskStep `json:"steps"`
}

// CreateTaskInput configures creation of a new LongTermTask.
type CreateTaskInput struct {
	Title               string          `json:"title"`
	Goal                string          `json:"goal"`
	Steps               []TaskStepInput `json:"steps"`
	Model               string          `json:"model"`
	Locale              string          `json:"locale"`
	ContextBudgetTokens int             `json:"context_budget_tokens"`
}

// TaskLLMFunc executes one bounded Local AI turn using an explicit context window budget.
type TaskLLMFunc func(ctx context.Context, systemPrompt, userPrompt string, numCtx, maxTokens int) (string, error)

func clampTaskBudget(budget int) int {
	if budget <= 0 {
		return defaultContextBudget
	}
	if budget < 1024 {
		return 1024
	}
	if budget > 16384 {
		return 16384
	}
	return budget
}

func compactWorkingMemory(prev, stepTitle, stepOutput string) string {
	excerpt := strings.Join(strings.Fields(strings.TrimSpace(stepOutput)), " ")
	runes := []rune(excerpt)
	if len(runes) > 260 {
		excerpt = string(runes[:260]) + "..."
	}
	entry := fmt.Sprintf("- [%s] %s", stepTitle, excerpt)
	combined := strings.TrimSpace(prev)
	if combined == "" {
		combined = entry
	} else {
		combined = combined + "\n" + entry
	}
	allRunes := []rune(combined)
	if len(allRunes) <= 1600 {
		return combined
	}
	// Keep the latest entries fitting within 1600 runes.
	lines := strings.Split(combined, "\n")
	for len(lines) > 1 && len([]rune(strings.Join(lines, "\n"))) > 1520 {
		lines = lines[1:]
	}
	kept := strings.Join(lines, "\n")
	if len([]rune(kept)) > 1600 {
		keptRunes := []rune(kept)
		kept = string(keptRunes[len(keptRunes)-1550:])
	}
	return "[Earlier findings distilled into graph checkpoints]\n" + kept
}

func defaultTaskPlanSteps(goal string) []TaskStepInput {
	g := strings.Join(strings.Fields(strings.TrimSpace(goal)), " ")
	if len([]rune(g)) > 120 {
		g = string([]rune(g)[:120])
	}
	return []TaskStepInput{
		{Title: "Discover Core Workspace Modules & Files", Query: g + " core code architecture modules files"},
		{Title: "Audit Past Agent Sessions & Cost Patterns", Query: g + " agent sessions prompts claude codex gemini"},
		{Title: "Analyze Datasets, OCR & Fine-Tune Assets", Query: g + " dataset csv jsonl ocr fine-tune model"},
		{Title: "Evaluate Bottlenecks, Risks & Savings", Query: g + " cost optimization bottlenecks latency security"},
		{Title: "Synthesize Prioritized Execution Plan", Query: g + " actionable roadmap local ai profit savings"},
	}
}

func parsePlannerStepsJSON(raw, goal string) []TaskStepInput {
	trimmed := strings.TrimSpace(raw)
	start := strings.IndexByte(trimmed, '[')
	end := strings.LastIndexByte(trimmed, ']')
	if start >= 0 && end > start {
		var parsed []TaskStepInput
		if json.Unmarshal([]byte(trimmed[start:end+1]), &parsed) == nil {
			clean := make([]TaskStepInput, 0, min(6, len(parsed)))
			for _, st := range parsed {
				t := strings.TrimSpace(st.Title)
				q := strings.TrimSpace(st.Query)
				if t == "" {
					continue
				}
				if q == "" {
					q = t + " " + goal
				}
				clean = append(clean, TaskStepInput{Title: t, Query: q})
				if len(clean) >= 6 {
					break
				}
			}
			if len(clean) >= 2 {
				return clean
			}
		}
	}
	return defaultTaskPlanSteps(goal)
}

func deterministicStepDigest(step TaskStep, pack ContextPack) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "### %s\n", step.Title)
	fmt.Fprintf(&sb, "- Context retrieved: %d nodes (%d/%d tokens, mode=%s, graph_expanded=%d)\n",
		len(pack.Nodes), pack.UsedTokens, pack.BudgetTokens, pack.EmbedMode, pack.GraphExpanded)
	for i, n := range pack.Nodes {
		if i >= 5 {
			break
		}
		snip := strings.Join(strings.Fields(n.Snippet), " ")
		if len([]rune(snip)) > 180 {
			snip = string([]rune(snip)[:180]) + "..."
		}
		fmt.Fprintf(&sb, "- **%s** (`%s`, hop=%d): %s\n", n.Label, n.Kind, n.Hop, snip)
	}
	if len(pack.Edges) > 0 {
		fmt.Fprintf(&sb, "- Key graph link: `%s` --%s--> `%s`\n", pack.Edges[0].SrcLabel, pack.Edges[0].Relation, pack.Edges[0].DstLabel)
	}
	return strings.TrimSpace(sb.String())
}

// CreateLongTermTask decomposes a goal into checkpointed steps (via Local AI planner or deterministic fallback)
// and persists the task + root graph node.
func (s *Store) CreateLongTermTask(ctx context.Context, in CreateTaskInput, llmFn TaskLLMFunc, embedder EmbedderFunc) (LongTermTask, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	goal := Redact(strings.TrimSpace(in.Goal))
	if goal == "" {
		return LongTermTask{}, errors.New("task goal is required")
	}
	title := Redact(strings.TrimSpace(in.Title))
	if title == "" {
		r := []rune(strings.Join(strings.Fields(goal), " "))
		if len(r) > 72 {
			title = string(r[:72]) + "..."
		} else {
			title = string(r)
		}
	}
	locale := "en"
	if strings.EqualFold(strings.TrimSpace(in.Locale), "th") {
		locale = "th"
	}
	budget := clampTaskBudget(in.ContextBudgetTokens)

	stepsIn := make([]TaskStepInput, 0, len(in.Steps))
	for _, st := range in.Steps {
		stTitle := strings.TrimSpace(st.Title)
		if stTitle == "" {
			continue
		}
		stQuery := strings.TrimSpace(st.Query)
		if stQuery == "" {
			stQuery = stTitle + " " + goal
		}
		stepsIn = append(stepsIn, TaskStepInput{Title: stTitle, Query: stQuery})
	}

	if len(stepsIn) == 0 {
		if llmFn != nil {
			pack, _ := s.BuildContextPack(ctx, goal, ContextPackOptions{BudgetTokens: 800, MaxHops: 2, Embedder: embedder})
			sysP := "Decompose the user goal into 3 to 5 sequential investigation steps suited for a short-context local LLM. Return ONLY a JSON array of objects with fields \"title\" and \"query\"."
			usrP := fmt.Sprintf("Goal: %s\n\nWorkspace Context:\n%s", goal, pack.FormattedPrompt)
			if raw, pErr := phiguard.Call([]string{sysP, usrP}, func() (string, error) {
				return llmFn(ctx, sysP, usrP, max(2048, budget+512), 550)
			}); pErr == nil && strings.TrimSpace(raw) != "" {
				stepsIn = parsePlannerStepsJSON(raw, goal)
			}
		}
		if len(stepsIn) == 0 {
			stepsIn = defaultTaskPlanSteps(goal)
		}
	}

	db, err := s.openGraphDB()
	if err != nil {
		return LongTermTask{}, err
	}

	now := time.Now().UTC().Format(time.RFC3339)
	taskID := newUniqueID("task")
	steps := make([]TaskStep, 0, len(stepsIn))
	for i, st := range stepsIn {
		steps = append(steps, TaskStep{
			ID:             fmt.Sprintf("%s-step-%d", taskID, i+1),
			TaskID:         taskID,
			StepIndex:      i,
			Title:          Redact(st.Title),
			Query:          Redact(st.Query),
			Status:         "pending",
			RetrievedNodes: []string{},
		})
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return LongTermTask{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := phiguard.Exec(ctx, tx, `
		INSERT INTO gv_tasks(
			id, title, goal, status, model, locale, context_budget_tokens,
			current_step, total_steps, working_memory, final_output, error, created_at, updated_at
		) VALUES (?, ?, ?, 'pending', ?, ?, ?, 0, ?, '', '', '', ?, ?)`,
		taskID, title, goal, strings.TrimSpace(in.Model), locale, budget, len(steps), now, now,
	); err != nil {
		return LongTermTask{}, err
	}
	for _, st := range steps {
		if _, err := phiguard.Exec(ctx, tx, `
			INSERT INTO gv_task_steps(
				id, task_id, step_index, title, query, status, context_tokens_used, retrieved_nodes_json, output, error, started_at, finished_at
			) VALUES (?, ?, ?, ?, ?, 'pending', 0, '[]', '', '', '', '')`,
			st.ID, taskID, st.StepIndex, st.Title, st.Query,
		); err != nil {
			return LongTermTask{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return LongTermTask{}, err
	}

	vec := ComputeHashVector(title, goal)
	_ = flushNodesBatch(ctx, db, []GraphNode{{
		ID:        "task:" + taskID,
		Kind:      "task",
		Label:     title,
		Source:    "long_term_task",
		Content:   goal,
		Summary:   fmt.Sprintf("Long-term task (%d steps, budget=%d tokens)", len(steps), budget),
		MTime:     time.Now().Unix(),
		Size:      int64(len(goal)),
		TokenEst:  int(estimateTokens(title + " " + goal)),
		EmbedMode: "hash256",
		Vec:       vec,
		UpdatedAt: now,
	}})

	task, _, err := s.getLongTermTask(ctx, taskID)
	return task, err
}

func loadTaskSteps(ctx context.Context, db *sql.DB, taskID string) ([]TaskStep, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT id, task_id, step_index, title, query, status, context_tokens_used, retrieved_nodes_json, output, error, started_at, finished_at
		FROM gv_task_steps WHERE task_id = ? ORDER BY step_index ASC`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	steps := []TaskStep{}
	for rows.Next() {
		var st TaskStep
		var nodesJSON string
		if err := rows.Scan(
			&st.ID, &st.TaskID, &st.StepIndex, &st.Title, &st.Query, &st.Status,
			&st.ContextTokensUsed, &nodesJSON, &st.Output, &st.Error, &st.StartedAt, &st.FinishedAt,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(nodesJSON), &st.RetrievedNodes)
		if st.RetrievedNodes == nil {
			st.RetrievedNodes = []string{}
		}
		steps = append(steps, st)
	}
	return steps, rows.Err()
}

// ListLongTermTasks lists recent checkpointed long-term tasks and their steps.
func (s *Store) ListLongTermTasks(ctx context.Context, limit int) ([]LongTermTask, error) {
	if !OwnerView(ctx) {
		return []LongTermTask{}, nil
	}
	return s.listLongTermTasks(ctx, limit)
}

func (s *Store) listLongTermTasks(ctx context.Context, limit int) ([]LongTermTask, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	db, err := s.openGraphDB()
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	rows, err := db.QueryContext(ctx, `
		SELECT id, title, goal, status, model, locale, context_budget_tokens,
		       current_step, total_steps, working_memory, final_output, error, created_at, updated_at
		FROM gv_tasks ORDER BY updated_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	var tasks []LongTermTask
	for rows.Next() {
		var tk LongTermTask
		if err := rows.Scan(
			&tk.ID, &tk.Title, &tk.Goal, &tk.Status, &tk.Model, &tk.Locale,
			&tk.ContextBudgetTokens, &tk.CurrentStep, &tk.TotalSteps, &tk.WorkingMemory,
			&tk.FinalOutput, &tk.Error, &tk.CreatedAt, &tk.UpdatedAt,
		); err != nil {
			_ = rows.Close()
			return nil, err
		}
		tasks = append(tasks, tk)
	}
	_ = rows.Close()
	for i := range tasks {
		steps, sErr := loadTaskSteps(ctx, db, tasks[i].ID)
		if sErr == nil {
			tasks[i].Steps = steps
		} else {
			tasks[i].Steps = []TaskStep{}
		}
	}
	if tasks == nil {
		tasks = []LongTermTask{}
	}
	return tasks, nil
}

// GetLongTermTask loads a single task with all checkpointed steps.
func (s *Store) GetLongTermTask(ctx context.Context, id string) (LongTermTask, bool, error) {
	if !OwnerView(ctx) {
		return LongTermTask{}, false, nil
	}
	return s.getLongTermTask(ctx, id)
}

func (s *Store) getLongTermTask(ctx context.Context, id string) (LongTermTask, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	db, err := s.openGraphDB()
	if err != nil {
		return LongTermTask{}, false, err
	}
	var tk LongTermTask
	err = db.QueryRowContext(ctx, `
		SELECT id, title, goal, status, model, locale, context_budget_tokens,
		       current_step, total_steps, working_memory, final_output, error, created_at, updated_at
		FROM gv_tasks WHERE id = ?`, strings.TrimSpace(id)).Scan(
		&tk.ID, &tk.Title, &tk.Goal, &tk.Status, &tk.Model, &tk.Locale,
		&tk.ContextBudgetTokens, &tk.CurrentStep, &tk.TotalSteps, &tk.WorkingMemory,
		&tk.FinalOutput, &tk.Error, &tk.CreatedAt, &tk.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return LongTermTask{}, false, nil
	}
	if err != nil {
		return LongTermTask{}, false, err
	}
	steps, sErr := loadTaskSteps(ctx, db, tk.ID)
	if sErr != nil {
		return LongTermTask{}, false, sErr
	}
	tk.Steps = steps
	return tk, true, nil
}

// DeleteLongTermTask removes a task, its step rows, and its checkpoint graph nodes.
func (s *Store) DeleteLongTermTask(ctx context.Context, id string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return errors.New("task id required")
	}
	db, err := s.openGraphDB()
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	taskNodeID := "task:" + cleanID
	memPrefix := "task_memory:" + cleanID + ":%"
	_, _ = tx.ExecContext(ctx, `DELETE FROM gv_edges WHERE src_id = ? OR dst_id = ? OR src_id LIKE ? OR dst_id LIKE ?`, taskNodeID, taskNodeID, memPrefix, memPrefix)
	_, _ = tx.ExecContext(ctx, `DELETE FROM gv_fts WHERE node_id = ? OR node_id LIKE ?`, taskNodeID, memPrefix)
	_, _ = tx.ExecContext(ctx, `DELETE FROM gv_fts_owner WHERE node_id = ? OR node_id LIKE ?`, taskNodeID, memPrefix)
	_, _ = tx.ExecContext(ctx, `DELETE FROM gv_nodes WHERE id = ? OR id LIKE ?`, taskNodeID, memPrefix)
	_, _ = tx.ExecContext(ctx, `DELETE FROM gv_task_steps WHERE task_id = ?`, cleanID)
	_, _ = tx.ExecContext(ctx, `DELETE FROM gv_tasks WHERE id = ?`, cleanID)
	return tx.Commit()
}

// PauseLongTermTask marks an active task paused while keeping all completed steps intact.
func (s *Store) PauseLongTermTask(ctx context.Context, id string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	db, err := s.openGraphDB()
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := phiguard.Exec(ctx, db, `UPDATE gv_tasks SET status='paused', updated_at=? WHERE id=? AND status IN ('running', 'pending')`, now, id); err != nil {
		return err
	}
	_, err = phiguard.Exec(ctx, db, `UPDATE gv_task_steps SET status='pending' WHERE task_id=? AND status='running'`, id)
	return err
}

// RunLongTermTask executes or resumes a checkpointed task step-by-step, packing Graph-Vector context
// strictly within ContextBudgetTokens and checkpointing each finding back into graph_vector.db.
func (s *Store) RunLongTermTask(ctx context.Context, id string, llmFn TaskLLMFunc, embedder EmbedderFunc) (LongTermTask, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	db, err := s.openGraphDB()
	if err != nil {
		return LongTermTask{}, err
	}
	task, found, err := s.getLongTermTask(ctx, id)
	if err != nil {
		return LongTermTask{}, err
	}
	if !found {
		return LongTermTask{}, fmt.Errorf("task %q not found", id)
	}

	budget := clampTaskBudget(task.ContextBudgetTokens)
	reserve := min(950, max(320, budget*35/100))
	packBudget := max(512, budget-reserve)

	langRule := "Respond concisely in English using Markdown bullets."
	if strings.EqualFold(task.Locale, "th") {
		langRule = "Respond concisely in natural Thai using Markdown bullets (keep technical symbols in English)."
	}

	// failTask stores why the run stopped. A refusal is stored without its rule name: "(hospital_number)"
	// beside the timestamp reads as an HN label and number, and the update would be refused in turn.
	failTask := func(stepID string, cause error) (LongTermTask, error) {
		msg := cause.Error()
		if errors.Is(cause, phiguard.ErrBlocked) || phiguard.ScreenRow(msg) != nil {
			msg = phiguard.ErrBlocked.Error()
		}
		if stepID != "" {
			_, _ = phiguard.Exec(context.Background(), db, `UPDATE gv_task_steps SET status='failed', error=? WHERE id=?`, msg, stepID)
		}
		_, _ = phiguard.Exec(context.Background(), db, `UPDATE gv_tasks SET status='failed', error=?, updated_at=? WHERE id=?`, msg, time.Now().UTC().Format(time.RFC3339), task.ID)
		cur, _, _ := s.getLongTermTask(context.Background(), task.ID)
		return cur, cause
	}

	pauseCleanly := func(cause error) (LongTermTask, error) {
		_ = s.PauseLongTermTask(context.Background(), task.ID)
		cur, _, _ := s.getLongTermTask(context.Background(), task.ID)
		return cur, cause
	}

	workingMemory := task.WorkingMemory
	for _, st := range task.Steps {
		if st.Status == "done" {
			continue
		}
		if ctx.Err() != nil {
			return pauseCleanly(ctx.Err())
		}

		now := time.Now().UTC().Format(time.RFC3339)
		_, _ = phiguard.Exec(ctx, db, `UPDATE gv_tasks SET status='running', current_step=?, error='', updated_at=? WHERE id=?`, st.StepIndex+1, now, task.ID)
		_, _ = phiguard.Exec(ctx, db, `UPDATE gv_task_steps SET status='running', error='', started_at=? WHERE id=?`, now, st.ID)

		query := strings.TrimSpace(st.Query + " " + task.Goal)
		pack, pErr := s.BuildContextPack(ctx, query, ContextPackOptions{
			BudgetTokens: packBudget,
			MaxHops:      2,
			SeedLimit:    12,
			Embedder:     embedder,
		})
		if pErr != nil {
			if ctx.Err() != nil {
				return pauseCleanly(ctx.Err())
			}
			return failTask(st.ID, pErr)
		}

		nodeIDs := make([]string, 0, len(pack.Nodes))
		for _, n := range pack.Nodes {
			nodeIDs = append(nodeIDs, n.ID)
		}

		var stepOut string
		if llmFn != nil {
			sysP := "You are an accurate short-context engineering & financial analyst executing one checkpoint step of a longer task. Ground EVERY statement in the provided Graph-Vector Evidence and Rolling Working Memory. " + langRule
			usrP := fmt.Sprintf("Overall Goal: %s\nCurrent Step (%d/%d): %s\n\n[Rolling Working Memory]\n%s\n\n[Graph-Vector Evidence (%d/%d tokens)]\n%s",
				task.Goal, st.StepIndex+1, len(task.Steps), st.Title, workingMemory, pack.UsedTokens, pack.BudgetTokens, pack.FormattedPrompt)
			out, lErr := phiguard.Call([]string{sysP, usrP}, func() (string, error) {
				return llmFn(ctx, sysP, usrP, max(2048, budget+1024), 700)
			})
			if lErr != nil {
				if ctx.Err() != nil || errors.Is(lErr, context.Canceled) || errors.Is(lErr, context.DeadlineExceeded) {
					return pauseCleanly(lErr)
				}
				return failTask(st.ID, lErr)
			}
			stepOut = strings.TrimSpace(out)
		} else {
			stepOut = deterministicStepDigest(st, pack)
		}

		if ctx.Err() != nil {
			return pauseCleanly(ctx.Err())
		}

		stepOut = Redact(stepOut)
		doneAt := time.Now().UTC().Format(time.RFC3339)
		nodesRaw, _ := json.Marshal(nodeIDs)
		var nodesArg any = string(nodesRaw)
		if phiguard.ScreenRow(gateNodeIDs(nodeIDs)...) == nil {
			nodesArg = phiguard.OpaqueText(nodesRaw) // each ID was screened alone; a digest ID is server-made
		}
		if _, err := phiguard.Exec(ctx, db, `
			UPDATE gv_task_steps
			SET status='done', context_tokens_used=?, retrieved_nodes_json=?, output=?, error='', finished_at=?
			WHERE id=?`,
			pack.UsedTokens, nodesArg, stepOut, doneAt, st.ID,
		); err != nil {
			return failTask(st.ID, err)
		}

		workingMemory = compactWorkingMemory(workingMemory, st.Title, stepOut)
		if _, err := phiguard.Exec(ctx, db, `UPDATE gv_tasks SET working_memory=?, updated_at=? WHERE id=?`, workingMemory, doneAt, task.ID); err != nil {
			return failTask(st.ID, err)
		}

		linked := append([]string{"task:" + task.ID}, nodeIDs[:min(5, len(nodeIDs))]...)
		memID := fmt.Sprintf("task_memory:%s:step%d", task.ID, st.StepIndex+1)
		_ = s.UpsertMemoryNode(ctx, memID, fmt.Sprintf("%s — %s", task.Title, st.Title), stepOut, workingMemory, linked, embedder)
	}

	// Reload completed steps for final reduce synthesis.
	refreshed, _, err := s.getLongTermTask(ctx, task.ID)
	if err != nil {
		return LongTermTask{}, err
	}
	if ctx.Err() != nil {
		return pauseCleanly(ctx.Err())
	}

	var reduceInput strings.Builder
	fmt.Fprintf(&reduceInput, "Goal: %s\n\nRolling Working Memory:\n%s\n\nStep Checkpoints:\n", refreshed.Goal, refreshed.WorkingMemory)
	for _, st := range refreshed.Steps {
		excerpt := clipToTokens(st.Output, max(90, budget/max(2, len(refreshed.Steps)+1)))
		fmt.Fprintf(&reduceInput, "- Step %d (%s): %s\n", st.StepIndex+1, st.Title, excerpt)
	}

	finalOut := ""
	if llmFn != nil {
		sysP := "Synthesize the final actionable executive report for this completed long-term task using ONLY the verified step findings below. " + langRule
		out, rErr := phiguard.Call([]string{sysP, reduceInput.String()}, func() (string, error) {
			return llmFn(ctx, sysP, reduceInput.String(), max(2048, budget+1024), 1000)
		})
		if rErr != nil {
			if ctx.Err() != nil || errors.Is(rErr, context.Canceled) || errors.Is(rErr, context.DeadlineExceeded) {
				return pauseCleanly(rErr)
			}
			// Fallback to deterministic synthesis if only the reduce step fails cleanly.
			finalOut = "## Final Summary\n\n" + refreshed.WorkingMemory
		} else {
			finalOut = strings.TrimSpace(out)
		}
	} else {
		var fb strings.Builder
		fmt.Fprintf(&fb, "## %s\n\n%s\n", refreshed.Title, refreshed.WorkingMemory)
		finalOut = strings.TrimSpace(fb.String())
	}

	finalOut = Redact(finalOut)
	doneAt := time.Now().UTC().Format(time.RFC3339)
	if _, err := phiguard.Exec(ctx, db, `
		UPDATE gv_tasks
		SET status='completed', current_step=?, final_output=?, error='', updated_at=?
		WHERE id=?`,
		len(refreshed.Steps), finalOut, doneAt, task.ID,
	); err != nil {
		return failTask("", err)
	}
	_ = s.UpsertMemoryNode(ctx, fmt.Sprintf("task_memory:%s:final", task.ID), refreshed.Title+" (Final)", finalOut, refreshed.WorkingMemory, []string{"task:" + task.ID}, embedder)

	finalTask, _, err := s.getLongTermTask(ctx, task.ID)
	return finalTask, err
}
