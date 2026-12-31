package bundle

import (
	"os"
	"testing"
)

func TestBackupStagingDirectoryIsPrivate(t *testing.T) {
	dir, err := BackupStagingDir()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || !currentOwner(dir, info) || !privateMode(info) {
		t.Fatal("backup staging does not enforce the native owner's private permissions")
	}
}
