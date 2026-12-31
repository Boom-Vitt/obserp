package bundle

import (
	"errors"
	"os"
	"path/filepath"
)

// BackupStagingDir protects plaintext staging with the native owner's permissions, including a Windows DACL.
func BackupStagingDir() (string, error) {
	dir, err := os.MkdirTemp("", "obserp-backup-")
	if err != nil {
		return "", errors.New("could not create private backup staging")
	}
	if err = hardenCreated(dir); err == nil {
		err = privateDirectory(dir)
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", errors.New("could not protect private backup staging")
	}
	return dir, nil
}

// BackupPasswordFile returns a private libpq credential file scoped to exactly
// this native host/port/database/user. No URL/argument contains the password.
// Explicit generic loopback backups remain usable when no native credentials
// exist; that path cannot authenticate to a secured native database.
func BackupPasswordFile(data string) (string, error) {
	if _, err := os.Lstat(passwordPath(data)); os.IsNotExist(err) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	if _, err := configuredPort("OBSERP_PG_PORT", defaultPGPort); err != nil {
		return "", err
	}
	credentials, err := loadDBCredentials(data, false)
	if err != nil {
		return "", err
	}
	body := []byte("127.0.0.1:" + pgPort() + ":boombignose:boombignose:" + credentials.admin + "\n")
	if err := writeDataFile(secretsDir(data), "backup.pgpass", body); err != nil {
		return "", err
	}
	return filepath.Join(secretsDir(data), "backup.pgpass"), nil
}

// PrepareUpdateDirectory protects executable staging with the same owner-only
// permissions as backup staging, including a private DACL on Windows.
func PrepareUpdateDirectory(dir string) error {
	if !filepath.IsAbs(dir) {
		return errors.New("update staging directory must be absolute")
	}
	return privateDirectory(dir)
}
