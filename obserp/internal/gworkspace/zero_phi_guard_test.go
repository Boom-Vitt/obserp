package gworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// testID is a synthetic Thai national ID with a valid Mod-11 check digit.
const testID = "1101700230708"

func TestGWorkspaceGuardRefusalNeverEchoesContent(t *testing.T) {
	err := (&Guard{}).Check(context.Background(), Outbound{Channel: "drive", Fields: []phiguard.Field{{Name: "body", Text: "ID " + testID}}})
	var blocked *BlockedError
	if !errors.Is(err, ErrPHIBlocked) || !errors.As(err, &blocked) {
		t.Fatalf("Check error = %v, want *BlockedError", err)
	}
	raw, _ := json.Marshal(blocked.Findings)
	if strings.Contains(err.Error(), testID) || strings.Contains(string(raw), testID) {
		t.Fatal("blocked error leaked the matched identifier")
	}
}

func TestGWorkspaceGuardAuditsBlockedAttemptsConcurrently(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit", "events.jsonl")
	log, err := OpenAuditLog(path)
	if err != nil {
		t.Fatal(err)
	}
	guard := &Guard{Audit: log}
	id := testID

	const n = 40
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			text := "Approve PO-2026-000123"
			if i%2 == 0 {
				text = "HN-1234567 เลขบัตร " + id
			}
			err := guard.Check(context.Background(), Outbound{
				Channel: "smtp_relay", OrgID: "org-1", ActorID: "user-1", Fields: []phiguard.Field{{Name: "body", Text: text}},
			})
			if (i%2 == 0) != errors.Is(err, ErrPHIBlocked) {
				t.Errorf("message %d: err = %v", i, err)
			}
		}(i)
	}
	wg.Wait()

	if guard.Blocked() != n/2 {
		t.Fatalf("Blocked() = %d, want %d", guard.Blocked(), n/2)
	}
	if got, err := VerifyAuditLog(path); err != nil || got != n/2 {
		t.Fatalf("VerifyAuditLog = (%d, %v), want (%d, nil)", got, err, n/2)
	}
	ev := log.Recent()[0]
	if ev.Source != "guardrail" || ev.Event != "dlp_blocked" || ev.Outcome != "denied" || ev.ActorID != "user-1" ||
		ev.Meta["channel"] != "smtp_relay" || ev.Meta["rules"] != "hospital_number,thai_national_id" {
		t.Fatalf("unexpected audit event: %+v", ev)
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), id) || strings.Contains(string(raw), "1234567") {
		t.Fatal("audit log stored payload content")
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("audit log mode = %v, want 0600", info.Mode().Perm())
	}
}

func TestGWorkspaceAuditLogDetectsTampering(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	log, err := OpenAuditLog(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range []string{"one", "two", "three"} {
		if err := log.RecordSecurityEvent(context.Background(), AuditEvent{Source: "auth", Event: event, Outcome: "success"}); err != nil {
			t.Fatal(err)
		}
	}
	// Reopening continues the same chain.
	reopened, err := OpenAuditLog(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := reopened.RecordSecurityEvent(context.Background(), AuditEvent{Source: "auth", Event: "four", Outcome: "success"}); err != nil {
		t.Fatal(err)
	}
	if n, err := VerifyAuditLog(path); err != nil || n != 4 {
		t.Fatalf("VerifyAuditLog = (%d, %v), want (4, nil)", n, err)
	}

	// The chain cannot see its own tail being cut off; only a Head recorded
	// elsewhere can. This is why the status endpoint publishes it.
	entries, head := reopened.Head()
	if entries != 4 || len(head) != 64 {
		t.Fatalf("Head = (%d, %q), want 4 entries and a SHA-256", entries, head)
	}
	raw, _ := os.ReadFile(path)
	lines := strings.SplitAfter(string(raw), "\n")
	if err := os.WriteFile(path, []byte(lines[0]+lines[1]), 0o600); err != nil {
		t.Fatal(err)
	}
	cut, err := OpenAuditLog(path)
	if err != nil {
		t.Fatal(err)
	}
	if n, h := cut.Head(); n == entries || h == head {
		t.Fatalf("Head after truncation = (%d, %q): identical to the recorded head", n, h)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	for name, tampered := range map[string]string{
		"edited entry":  strings.Replace(string(raw), `"event":"two"`, `"event":"2wo"`, 1),
		"removed entry": lines[0] + strings.Join(lines[2:], ""),
	} {
		if tampered == string(raw) {
			t.Fatalf("%s: fixture was not modified", name)
		}
		if err := os.WriteFile(path, []byte(tampered), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := VerifyAuditLog(path); !errors.Is(err, ErrAuditChainBroken) {
			t.Fatalf("%s: VerifyAuditLog error = %v, want chain broken", name, err)
		}
		if _, err := OpenAuditLog(path); !errors.Is(err, ErrAuditChainBroken) {
			t.Fatalf("%s: OpenAuditLog extended a broken chain: %v", name, err)
		}
	}
}

func TestGWorkspaceBuildSafeApprovalEmail(t *testing.T) {
	subject, body, err := BuildSafeApprovalEmail("PO-2026-000123", "https://erp.hospital.example/approvals/PO-2026-000123")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(subject, "PO-2026-000123") || !strings.Contains(body, "https://erp.hospital.example/approvals/PO-2026-000123") {
		t.Fatalf("deep link missing: %q / %q", subject, body)
	}
	if findings := phiguard.Scan(phiguard.Field{Name: "subject", Text: subject}, phiguard.Field{Name: "body", Text: body}); len(findings) != 0 {
		t.Fatalf("safe email tripped the guard: %+v", findings)
	}

	for name, args := range map[string][2]string{
		"free text reference": {"Somchai Jaidee invoice", "https://erp.hospital.example/a"},
		"hospital number":     {"HN-1234567", "https://erp.hospital.example/a"},
		"plain http":          {"PO-2026-000123", "http://erp.hospital.example/a"},
		"embedded credential": {"PO-2026-000123", "https://user:pw@erp.hospital.example/a"},
		"PHI in the link":     {"PO-2026-000123", "https://erp.hospital.example/a?hn=HN-1234567"},
		"HN as a query value": {"PO-2026-000123", "https://erp.hospital.example/patients?hn=6501234"},
		"Thai text in a path": {"PO-2026-000123", "https://erp.hospital.example/ผู้ป่วย/นายสมชาย/ผลตรวจ"},
	} {
		if _, _, err := BuildSafeApprovalEmail(args[0], args[1]); err == nil {
			t.Errorf("%s: BuildSafeApprovalEmail accepted %v", name, args)
		}
	}
}
