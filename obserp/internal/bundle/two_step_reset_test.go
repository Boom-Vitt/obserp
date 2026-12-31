package bundle

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const recoveryUser = "00000000-0000-4000-8000-000000000356"

func recoveryCluster(t *testing.T) string {
	t.Helper()
	data := filepath.Join(t.TempDir(), "pg")
	if err := os.Mkdir(data, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := hardenCreated(data); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "PG_VERSION"), []byte("16\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadDBCredentials(data, true); err != nil {
		t.Fatal(err)
	}
	if err := markSecureCluster(data); err != nil {
		t.Fatal(err)
	}
	ownCluster(t, data)
	return data
}

func TestResetTwoStepAuditsAndRevokesInOneLocalStatement(t *testing.T) {
	data := recoveryCluster(t)
	var writes []string
	err := resetTwoStep(context.Background(), data, recoveryUser, func(_ context.Context, addr, user, database, sql string) ([][]string, error) {
		if addr != pgAddr() || !strings.HasPrefix(addr, "127.0.0.1:") || user != "boombignose" {
			t.Fatal("reset escaped the owned loopback administrator connection")
		}
		if sql == "show data_directory" && database == "postgres" {
			return [][]string{{data}}, nil
		}
		if database != "boombignose" {
			t.Fatal("unexpected reset database")
		}
		writes = append(writes, sql)
		return nil, nil
	})
	if err != nil || len(writes) != 1 {
		t.Fatalf("reset failed or split its transaction: %v (%d writes)", err, len(writes))
	}
	if writes[0] != "select private.reset_account_two_step('"+recoveryUser+"'::uuid)" {
		t.Fatal("reset must use the private atomic database command")
	}
}

func TestResetTwoStepRefusesUnprovenClusterOwnership(t *testing.T) {
	for _, failure := range []string{"wrong-directory", "database-failure", "missing-credential", "unsecured", "stale-cluster"} {
		t.Run(failure, func(t *testing.T) {
			data := recoveryCluster(t)
			switch failure {
			case "missing-credential":
				if err := os.Remove(passwordPath(data)); err != nil {
					t.Fatal(err)
				}
			case "unsecured":
				if err := os.Remove(secureClusterMarker(data)); err != nil {
					t.Fatal(err)
				}
			case "stale-cluster":
				if err := os.Remove(filepath.Join(data, "postmaster.pid")); err != nil {
					t.Fatal(err)
				}
			}
			err := resetTwoStep(context.Background(), data, recoveryUser, func(_ context.Context, _, _, _, sql string) ([][]string, error) {
				if sql != "show data_directory" {
					t.Fatal("unproven cluster was modified")
				}
				if failure == "database-failure" {
					return nil, errors.New("private diagnostic must not escape")
				}
				return [][]string{{filepath.Join(data, "other")}}, nil
			})
			if err == nil || strings.Contains(err.Error(), "private diagnostic") {
				t.Fatalf("ownership refusal missing or exposed diagnostics: %v", err)
			}
		})
	}
}

func TestResetTwoStepReportsAtomicFailureWithoutDiagnostics(t *testing.T) {
	data := recoveryCluster(t)
	err := resetTwoStep(context.Background(), data, recoveryUser, func(_ context.Context, _, _, _, sql string) ([][]string, error) {
		if sql == "show data_directory" {
			return [][]string{{data}}, nil
		}
		return nil, errors.New("private audit failure")
	})
	if err == nil || err.Error() != "two-step reset could not be confirmed; check the account before retrying" {
		t.Fatalf("unexpected reset failure: %v", err)
	}
}

func TestResetTwoStepRejectsUntrustedInputsBeforeConnection(t *testing.T) {
	for _, user := range []string{"", "not-a-user", recoveryUser + "'; select 1; --"} {
		if err := ResetTwoStep(context.Background(), t.TempDir(), user); err == nil {
			t.Fatal("invalid account identifier accepted")
		}
	}
	data := filepath.Join(t.TempDir(), "missing")
	err := resetTwoStep(context.Background(), data, recoveryUser, func(context.Context, string, string, string, string) ([][]string, error) {
		t.Fatal("missing cluster triggered a connection")
		return nil, nil
	})
	if err == nil {
		t.Fatal("missing cluster accepted")
	}
	if _, err := os.Stat(data); !os.IsNotExist(err) {
		t.Fatal("recovery initialized a new data directory")
	}
}
