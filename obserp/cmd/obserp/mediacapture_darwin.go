//go:build desktop && darwin

package main

/*
#cgo LDFLAGS: -framework AppKit -framework Foundation -framework WebKit
#include <stdlib.h>
int obserpInstallMediaCaptureGrant(void);
int obserpInstallOAuthPopup(void);
int obserpInstallReconnect(void);
void obserpSetReconnectTarget(const char *rawURL);
*/
import "C"

import (
	"fmt"
	"os"
	"unsafe"
)

func setReconnectTarget(raw string) {
	cstr := C.CString(raw)
	C.obserpSetReconnectTarget(cstr)
	C.free(unsafe.Pointer(cstr))
}

// Runs before wails.Run creates the webview, which reads its delegate's
// methods once when the delegate is set. See mediacapture_darwin.m.
func init() {
	if C.obserpInstallMediaCaptureGrant() == 0 {
		fmt.Fprintln(os.Stderr, "obserp: media-capture grant not installed; the webview asks for the microphone itself")
	}
	if C.obserpInstallOAuthPopup() == 0 {
		fmt.Fprintln(os.Stderr, "obserp: oauth popup handler not installed")
	}
	if C.obserpInstallReconnect() == 0 {
		fmt.Fprintln(os.Stderr, "obserp: reconnect handler not installed")
	}
}
