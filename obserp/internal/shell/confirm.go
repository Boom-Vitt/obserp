package shell

import (
	"errors"
	"sync"
)

// HostAction enumerates splash-only privileged host operations exposed through Wails.
type HostAction string

const (
	ActionUpgradeDatabase HostAction = "upgrade_database"
)

var (
	// ErrHostActionLocked refuses privileged splash actions once the webview has entered the ERP origin.
	ErrHostActionLocked = errors.New("shell: host action locked after entering ERP")
	// ErrConfirmationUnavailable fails closed when native OS confirmation dialogs cannot be presented.
	ErrConfirmationUnavailable = errors.New("shell: native operator confirmation unavailable")
	// ErrActionCancelled reports that the operator declined or dismissed the native confirmation dialog.
	ErrActionCancelled = errors.New("shell: action cancelled by operator")
	// ErrUnknownHostAction rejects unallowlisted host actions.
	ErrUnknownHostAction = errors.New("shell: unknown host action")
)

// ConfirmRequest describes a native OS modal dialog prompt shown before running a privileged host action.
type ConfirmRequest struct {
	Title         string
	Message       string
	ConfirmButton string
	CancelButton  string
}

// Prompter presents a native OS confirmation dialog and returns the selected button label.
type Prompter func(ConfirmRequest) (string, error)

// ConfirmPrompt builds the operator confirmation prompt for action.
func ConfirmPrompt(action HostAction) (ConfirmRequest, error) {
	switch action {
	case ActionUpgradeDatabase:
		return ConfirmRequest{
			Title:         "Confirm Database Upgrade",
			Message:       "Back up your local obserp data directory, apply offline database hardening, and restart local services?",
			ConfirmButton: "Upgrade Database",
			CancelButton:  "Cancel",
		}, nil
	default:
		return ConfirmRequest{}, ErrUnknownHostAction
	}
}

// HostGate permanently locks splash-only host actions once the webview navigates into the ERP
// and requires explicit native OS confirmation for every privileged host action.
type HostGate struct {
	mu         sync.Mutex
	enteredERP bool
}

// MarkEnteredERP permanently locks privileged splash host actions after ERP navigation starts.
func (g *HostGate) MarkEnteredERP() {
	g.mu.Lock()
	g.enteredERP = true
	g.mu.Unlock()
}

// EnteredERP reports whether splash-only host actions have been permanently locked.
func (g *HostGate) EnteredERP() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.enteredERP
}

// Authorize enforces the splash-only lock and native OS confirmation dialog (failing closed).
func (g *HostGate) Authorize(action HostAction, prompt Prompter) error {
	req, err := ConfirmPrompt(action)
	if err != nil {
		return err
	}
	if g.EnteredERP() {
		return ErrHostActionLocked
	}
	if prompt == nil {
		return ErrConfirmationUnavailable
	}
	chosen, err := prompt(req)
	if err != nil || chosen != req.ConfirmButton {
		return ErrActionCancelled
	}
	// Re-check in case navigation into the ERP completed while the modal was open.
	if g.EnteredERP() {
		return ErrHostActionLocked
	}
	return nil
}
