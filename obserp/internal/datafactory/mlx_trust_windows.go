//go:build windows

package datafactory

import "os"

func isOwnedByRootOrCurrentUser(os.FileInfo) bool {
	return false
}

// fileOwnerUID has no uid to report on Windows.
func fileOwnerUID(os.FileInfo) (int, bool) {
	return 0, false
}
