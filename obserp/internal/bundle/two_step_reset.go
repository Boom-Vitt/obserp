package bundle

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// ResetTwoStep is recovery by the operating-system owner, never an HTTP operation.
func ResetTwoStep(ctx context.Context, data, userID string) error {
	return resetTwoStep(ctx, data, userID, queryPostgres)
}

func resetTwoStep(ctx context.Context, data, userID string, query sqlQuery) error {
	userID = strings.ToLower(userID)
	if !operatorUUID.MatchString(userID) {
		return errors.New("reset-two-step requires a user UUID")
	}
	if !safeDataDir(data) {
		return errors.New("reset-two-step requires an owned local data directory")
	}
	if _, err := os.Stat(filepath.Join(data, "PG_VERSION")); err != nil {
		return errors.New("reset-two-step requires an existing PostgreSQL cluster")
	}
	if err := privateDirectory(data); err != nil {
		return err
	}
	if !ourCluster(data, pgPort()) {
		return errors.New("reset-two-step requires the owned PostgreSQL service to be running")
	}
	if !isSecureCluster(data) {
		return errors.New("reset-two-step requires a secured owned cluster")
	}
	credentials, err := loadDBCredentials(data, false)
	if err != nil {
		return errors.New("reset-two-step requires private cluster ownership credentials")
	}
	rememberCredentials(pgAddr(), credentials)
	rows, err := query(ctx, pgAddr(), "boombignose", "postgres", "show data_directory")
	if err != nil || len(rows) != 1 || len(rows[0]) != 1 || filepath.Clean(rows[0][0]) != filepath.Clean(data) {
		return errors.New("reset-two-step refused: authenticated cluster ownership could not be established")
	}
	// The private database command audits and revokes in one transaction.
	_, err = query(ctx, pgAddr(), "boombignose", "boombignose", "select private.reset_account_two_step('"+userID+"'::uuid)")
	if err != nil {
		return errors.New("two-step reset could not be confirmed; check the account before retrying")
	}
	return nil
}
