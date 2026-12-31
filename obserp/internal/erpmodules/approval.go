package erpmodules

import (
	"bytes"
	"encoding/json"
	"time"
)

var (
	ErrApprovalPayload = refusal(ErrInvalid, "invalid_approval_payload", "the proposal needs the fields of the selected ERP action")
	ErrApprovalDecided = refusal(ErrConflict, "approval_already_decided", "the proposal has already been decided")
)

// ApprovalDecision is the checker's decision and the exact request it authorizes.
// It is replayed with the ERP book so a retry cannot apply the action twice.
type ApprovalDecision struct {
	ID      string          `json:"id"`
	Action  string          `json:"action"`
	Approve bool            `json:"approve"`
	Checker string          `json:"checker"`
	Note    string          `json:"note,omitempty"`
	Payload json.RawMessage `json:"payload"`
}

type ApprovalResult struct {
	ID            string
	Approved      bool
	Checker       string
	Note          string
	DecidedAt     time.Time
	RecordRef     string
	LedgerMutated bool
}

func decodeApprovalPayload(raw json.RawMessage, dst any) error {
	if len(raw) == 0 || raw[0] != '{' {
		return ErrApprovalPayload
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return ErrApprovalPayload
	}
	return nil
}

func (b *Book) approvalResult(req ApprovalDecision) (ApprovalResult, bool, error) {
	b.approvalMu.Lock()
	defer b.approvalMu.Unlock()
	return b.priorApproval(req)
}

func (b *Book) ApprovalOutcome(id string) (ApprovalResult, bool) {
	b.approvalMu.Lock()
	defer b.approvalMu.Unlock()
	result, exists := b.approvals[id]
	return result, exists
}

func (b *Book) priorApproval(req ApprovalDecision) (ApprovalResult, bool, error) {
	result, exists := b.approvals[req.ID]
	if exists && result.Approved != req.Approve {
		return ApprovalResult{}, true, ErrApprovalDecided
	}
	return result, exists, nil
}

func (b *Book) DecideApproval(req ApprovalDecision, now time.Time) (ApprovalResult, error) {
	b.approvalMu.Lock()
	defer b.approvalMu.Unlock()
	if previous, exists, err := b.priorApproval(req); exists {
		return previous, err
	}
	if err := room(len(b.approvals)); err != nil {
		return ApprovalResult{}, err
	}
	result := ApprovalResult{ID: req.ID, Approved: req.Approve, Checker: req.Checker, Note: req.Note, DecidedAt: now.UTC()}
	if req.Approve {
		var err error
		result.RecordRef, err = b.executeApproval(req, now)
		if err != nil {
			return ApprovalResult{}, err
		}
		result.LedgerMutated = req.Action == "draft_journal_entry"
	}
	b.approvals[req.ID] = result
	return result, nil
}

func (b *Book) executeApproval(req ApprovalDecision, now time.Time) (string, error) {
	switch req.Action {
	case "draft_journal_entry":
		var draft struct {
			Date   string        `json:"date"`
			Period string        `json:"period"`
			Memo   string        `json:"memo"`
			Lines  []JournalLine `json:"lines"`
		}
		if err := decodeApprovalPayload(req.Payload, &draft); err != nil {
			return "", err
		}
		if draft.Date == "" && draft.Period != "" && draft.Period == BusinessDate(now)[:7] {
			draft.Date = BusinessDate(now)
		}
		if draft.Period != "" && (len(draft.Date) < 7 || draft.Date[:7] != draft.Period) {
			return "", ErrApprovalPayload
		}
		entry, err := b.PostJournal(JournalRequest{Date: draft.Date, Memo: draft.Memo, Lines: draft.Lines}, now)
		return entry.ID, err
	case "create_cmms_work_order":
		var order WorkOrderRequest
		if err := decodeApprovalPayload(req.Payload, &order); err != nil {
			return "", err
		}
		record, err := b.CreateWorkOrder(order, now)
		return record.No, err
	case "create_helpdesk_ticket":
		var ticket TicketRequest
		if err := decodeApprovalPayload(req.Payload, &ticket); err != nil {
			return "", err
		}
		record, err := b.CreateTicket(ticket, now)
		return record.No, err
	case "flag_lot_recall":
		var recall struct {
			LotNo string `json:"lot_no"`
		}
		if err := decodeApprovalPayload(req.Payload, &recall); err != nil {
			return "", err
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		index := b.sc.lotIndex(recall.LotNo)
		if index < 0 {
			return "", ErrUnknownLot
		}
		b.sc.lots[index].Recalled = true
		return recall.LotNo, nil
	default:
		return "", ErrApprovalPayload
	}
}
