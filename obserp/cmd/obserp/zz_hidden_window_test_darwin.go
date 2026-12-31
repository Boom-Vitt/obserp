//go:build desktop && darwin && obserp_test_hidden

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework AppKit -framework CoreGraphics -framework Foundation -framework WebKit
int obserpInstallHiddenTestWindow(void);
*/
import "C"

import "os"

func init() {
	if os.Getenv("OBSERP_TEST_HIDDEN") == "1" {
		C.obserpInstallHiddenTestWindow()
	}
}
