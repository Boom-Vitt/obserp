package datafactory

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLongTermTaskCheckpointPauseResumeAndMemoryRecall(t *testing.T) {
	tmp := safeTempDir(t)
	store := NewStore(filepath.Join(tmp, "df"))
	defer func() { _ = store.Close() }()

	home := filepath.Join(tmp, "home")
	proj := filepath.Join(home, "obserp-core")
	_ = os.MkdirAll(proj, 0o755)
	_ = os.WriteFile(filepath.Join(proj, "ledger_pipeline.go"), []byte(`package finance
// LedgerInvoicePipeline processes satang VAT postings and cost optimizations.
func LedgerInvoicePipeline() string { return "satang-ok" }
`), 0o600)
	_ = os.WriteFile(filepath.Join(proj, "README.md"), []byte("# obserp-core\nLocal Graph-Vector workflow notes and invoice cost reduction plan.\n"), 0o600)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := store.BindWorkspace(ctx, "31daf87d-324c-4947-ae92-a315bff6e9cc"); err != nil {
		t.Fatalf("BindWorkspace: %v", err)
	}
	if _, err := store.ConfirmWorkspaceRoots(ctx, []string{proj}); err != nil {
		t.Fatalf("ConfirmWorkspaceRoots: %v", err)
	}
	if _, err := store.RunWorkflowPipeline(ctx, PipelineOptions{
		Roots:              []string{proj},
		IncludeDisk:        true,
		IncludeSessions:    false,
		IncludeOCR:         false,
		BuildSemanticLinks: true,
	}); err != nil {
		t.Fatalf("RunWorkflowPipeline: %v", err)
	}

	task, err := store.CreateLongTermTask(ctx, CreateTaskInput{
		Title:               "Audit obserp Ledger Cost & Architecture",
		Goal:                "Review LedgerInvoicePipeline and propose local model cost reduction steps",
		ContextBudgetTokens: 1280,
		Steps: []TaskStepInput{
			{Title: "Step A: Inspect LedgerInvoicePipeline", Query: "LedgerInvoicePipeline satang VAT"},
			{Title: "Step B: Review README Goals", Query: "invoice cost reduction README"},
			{Title: "Step C: Final Cost Recommendations", Query: "cost optimization local model"},
		},
	}, nil, nil)
	if err != nil {
		t.Fatalf("CreateLongTermTask: %v", err)
	}
	if len(task.Steps) != 3 || task.Status != "pending" {
		t.Fatalf("unexpected created task: %+v", task)
	}

	// Run #1: complete Step 1 cleanly, then cancel context inside Step 2 -> pauses cleanly preserving Step 1!
	runCtx, cancelRun := context.WithCancel(ctx)
	var firstPassCalls []string
	pausedTask, runErr := store.RunLongTermTask(runCtx, task.ID, func(_ context.Context, _ string, userPrompt string, numCtx, _ int) (string, error) {
		firstPassCalls = append(firstPassCalls, userPrompt)
		if numCtx < 2048 {
			t.Fatalf("unexpected numCtx %d", numCtx)
		}
		if len(firstPassCalls) == 1 {
			return "Step A finding: LedgerInvoicePipeline handles satang VAT safely.", nil
		}
		cancelRun()
		return "", context.Canceled
	}, nil)
	if runErr == nil {
		t.Fatalf("expected cancellation error on paused run")
	}
	if pausedTask.Status != "paused" || pausedTask.Steps[0].Status != "done" || pausedTask.Steps[1].Status != "pending" {
		t.Fatalf("expected step 0 done and step 1 pending after pause, got status=%s steps=%+v", pausedTask.Status, pausedTask.Steps)
	}
	if !strings.Contains(pausedTask.WorkingMemory, "Step A finding") {
		t.Fatalf("working memory not updated after step 1: %q", pausedTask.WorkingMemory)
	}

	// Verify Step 1 checkpoint memory node already exists in gv_nodes.
	db, err := store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	var memCount int
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_nodes WHERE id = ?`, "task_memory:"+task.ID+":step1").Scan(&memCount)
	if memCount != 1 {
		t.Fatalf("expected task_memory step1 node in gv_nodes, got %d", memCount)
	}

	// Run #2: Resume with fresh context; Step A MUST NOT be re-executed!
	var resumedTitles []string
	completedTask, err := store.RunLongTermTask(ctx, task.ID, func(_ context.Context, sysPrompt, userPrompt string, _ int, _ int) (string, error) {
		if strings.Contains(userPrompt, "Current Step (1/3): Step A") {
			t.Fatalf("resumed run re-executed already-done step A!")
		}
		if strings.Contains(sysPrompt, "Synthesize the final actionable executive report") {
			resumedTitles = append(resumedTitles, "FINAL_REDUCE")
			return "## Executive Roadmap\n- Keep satang VAT in LedgerInvoicePipeline\n- Offload docs locally", nil
		}
		resumedTitles = append(resumedTitles, userPrompt)
		return "Finding: documented README cost goals and verified Graph-Vector context.", nil
	}, nil)
	if err != nil {
		t.Fatalf("Resume RunLongTermTask: %v", err)
	}
	if completedTask.Status != "completed" || completedTask.FinalOutput == "" {
		t.Fatalf("expected completed task with final_output, got %+v", completedTask)
	}
	if !slices.Contains(resumedTitles, "FINAL_REDUCE") || len(resumedTitles) != 3 {
		t.Fatalf("expected 2 remaining steps + FINAL_REDUCE on resume, got %d calls: %v", len(resumedTitles), resumedTitles)
	}
	for _, st := range completedTask.Steps {
		if st.Status != "done" || st.ContextTokensUsed > completedTask.ContextBudgetTokens {
			t.Fatalf("step %d violated status or token budget: %+v", st.StepIndex, st)
		}
	}

	// Subsequent Graph-Vector lookup should recall persisted task_memory nodes!
	pack, err := store.BuildContextPack(ctx, "Executive Roadmap LedgerInvoicePipeline", ContextPackOptions{
		BudgetTokens: 800,
		MaxHops:      2,
	})
	if err != nil {
		t.Fatalf("BuildContextPack after task: %v", err)
	}
	foundTaskMem := false
	for _, n := range pack.Nodes {
		if n.Kind == "task_memory" {
			foundTaskMem = true
			break
		}
	}
	if !foundTaskMem {
		t.Fatalf("expected task_memory node recalled in Graph-Vector ContextPack, got %+v", pack.Nodes)
	}

	// Delete cleans up task, steps, and task_memory nodes.
	if err := store.DeleteLongTermTask(ctx, task.ID); err != nil {
		t.Fatalf("DeleteLongTermTask: %v", err)
	}
	_, stillExists, err := store.GetLongTermTask(ctx, task.ID)
	if err != nil || stillExists {
		t.Fatalf("expected deleted task gone, exists=%v err=%v", stillExists, err)
	}
}
