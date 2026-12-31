package gworkspace

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// ErrPHIBlocked is returned (wrapped in *BlockedError) when an outbound
// payload trips the Zero-PHI guard. Google Workspace data regions are US/EU
// only, so patient data must never reach Gmail, the SMTP relay or Drive.
var ErrPHIBlocked = errors.New("gworkspace: outbound payload blocked by Zero-PHI guard")

// BlockedError lists the findings that blocked a payload.
type BlockedError struct{ Findings []phiguard.Finding }

func (e *BlockedError) Error() string {
	return fmt.Sprintf("%v (%s)", ErrPHIBlocked, strings.Join(phiguard.RuleNames(e.Findings), ","))
}

func (e *BlockedError) Unwrap() error { return ErrPHIBlocked }

// Outbound is a payload about to leave for Google Workspace.
type Outbound struct {
	Channel string // "smtp_relay", "gmail", "drive" or "dlp_check"
	OrgID   string
	ActorID string
	Fields  []phiguard.Field
}

// Guard blocks outbound payloads that the patient-data gate (phiguard) flags,
// and audits each blocked attempt.
type Guard struct {
	Audit AuditSink        // optional
	Now   func() time.Time // optional

	blocked atomic.Int64
}

// Blocked returns how many payloads this guard has refused.
func (g *Guard) Blocked() int64 { return g.blocked.Load() }

// Check returns nil when out may leave, or a *BlockedError. The audit entry
// holds the channel and rule names only.
func (g *Guard) Check(ctx context.Context, out Outbound) error {
	findings := phiguard.Scan(out.Fields...)
	if len(findings) == 0 {
		return nil
	}
	g.blocked.Add(1)
	blocked := &BlockedError{Findings: findings}
	if g.Audit == nil {
		return blocked
	}
	now := time.Now
	if g.Now != nil {
		now = g.Now
	}
	if err := g.Audit.RecordSecurityEvent(ctx, AuditEvent{
		At:      now(),
		OrgID:   out.OrgID,
		Source:  "guardrail",
		Event:   "dlp_blocked",
		Outcome: "denied",
		ActorID: out.ActorID,
		Meta:    map[string]string{"channel": out.Channel, "rules": strings.Join(phiguard.RuleNames(findings), ",")},
	}); err != nil {
		return errors.Join(blocked, err)
	}
	return blocked
}

var reDocRef = regexp.MustCompile(`^[A-Z]{2,5}-[A-Z0-9][A-Z0-9/\-]{0,31}$`)

// BuildSafeApprovalEmail returns an opaque approval notification: a document
// reference and an HTTPS deep link back into the ERP, with no names, amounts
// or clinical text. The recipient signs in to see the document.
func BuildSafeApprovalEmail(docRef, actionURL string) (subject, body string, err error) {
	if !reDocRef.MatchString(docRef) {
		return "", "", errors.New("gworkspace: document reference must look like PO-2026-000123")
	}
	u, err := url.Parse(actionURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return "", "", errors.New("gworkspace: action link must be an https URL without credentials")
	}
	subject = "[obserp] รออนุมัติ / Approval required: " + docRef
	body = "มีเอกสารรออนุมัติในระบบ obserp ERP\n" +
		"A document is waiting for your approval in obserp ERP.\n\n" +
		"เลขที่อ้างอิง / Reference: " + docRef + "\n" +
		"เปิดเอกสาร / Open: " + u.String() + "\n\n" +
		"อีเมลนี้ไม่มีรายละเอียดของเอกสาร กรุณาเข้าสู่ระบบเพื่อดูข้อมูล\n" +
		"This message carries no document details. Sign in to view them.\n"
	if findings := phiguard.Scan(phiguard.Field{Name: "subject", Text: subject}, phiguard.Field{Name: "body", Text: body}); len(findings) > 0 {
		return "", "", &BlockedError{Findings: findings}
	}
	return subject, body, nil
}
