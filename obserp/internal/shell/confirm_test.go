package shell

import (
	"errors"
	"testing"
)

func TestHostGateConfirmAndLock(t *testing.T) {
	var gate HostGate

	// Fail closed with nil prompter.
	if err := gate.Authorize(ActionUpgradeDatabase, nil); !errors.Is(err, ErrConfirmationUnavailable) {
		t.Fatalf("nil prompter returned %v, want ErrConfirmationUnavailable", err)
	}

	// Cancel or empty button refuses execution.
	for _, choice := range []string{"Cancel", "", "Close"} {
		err := gate.Authorize(ActionUpgradeDatabase, func(req ConfirmRequest) (string, error) {
			if req.CancelButton != "Cancel" || req.ConfirmButton != "Upgrade Database" {
				t.Fatalf("unexpected dialog buttons: %+v", req)
			}
			return choice, nil
		})
		if !errors.Is(err, ErrActionCancelled) {
			t.Fatalf("choice %q returned %v, want ErrActionCancelled", choice, err)
		}
	}

	// Prompter error fails closed.
	if err := gate.Authorize(ActionUpgradeDatabase, func(ConfirmRequest) (string, error) {
		return "Upgrade Database", errors.New("dialog dismissed")
	}); !errors.Is(err, ErrActionCancelled) {
		t.Fatal("expected cancellation on dialog error")
	}

	// Explicit confirmation succeeds while still on splash.
	if err := gate.Authorize(ActionUpgradeDatabase, func(req ConfirmRequest) (string, error) {
		return req.ConfirmButton, nil
	}); err != nil {
		t.Fatalf("expected authorized action, got %v", err)
	}

	// Unknown action fails closed.
	if err := gate.Authorize(HostAction("exec_shell"), func(ConfirmRequest) (string, error) {
		return "Run", nil
	}); !errors.Is(err, ErrUnknownHostAction) {
		t.Fatalf("expected ErrUnknownHostAction, got %v", err)
	}

	// Entering ERP permanently locks all privileged splash actions even if prompter would confirm.
	gate.MarkEnteredERP()
	if !gate.EnteredERP() {
		t.Fatal("expected EnteredERP to stay true")
	}
	called := false
	err := gate.Authorize(ActionUpgradeDatabase, func(req ConfirmRequest) (string, error) {
		called = true
		return req.ConfirmButton, nil
	})
	if !errors.Is(err, ErrHostActionLocked) || called {
		t.Fatalf("upgrade after MarkEnteredERP returned %v (called=%v)", err, called)
	}
}
