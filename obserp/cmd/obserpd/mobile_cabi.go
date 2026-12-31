//go:build mobileembed

package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"os"
	"sync"
	"unsafe"

	"github.com/Boom-Vitt/obserp/internal/update"
)

var (
	mobileMu   sync.Mutex
	mobileInst *MobileInstance
)

func startOrResumeMobile(dataDir string) (string, error) {
	mobileMu.Lock()
	defer mobileMu.Unlock()
	if mobileInst != nil {
		return mobileInst.EntryURL(), nil
	}
	inst, err := StartMobileInstanceWithConfig(dataDir, MobileConfig{
		PreferredLoopbackPort: resolveMobileLoopbackPort(os.Getenv("OBSERP_MOBILE_LOOPBACK_PORT")),
	})
	if err != nil {
		return "", err
	}
	mobileInst = inst
	return inst.EntryURL(), nil
}

func currentMobileBaseURL() string {
	mobileMu.Lock()
	defer mobileMu.Unlock()
	if mobileInst == nil {
		return ""
	}
	return mobileInst.BaseURL()
}

// currentMobileServerOrigin is the org server this phone is linked to; the Android shell lets its
// WebView reach that host and loopback, and sends everything else to a dead proxy.
func currentMobileServerOrigin() string {
	mobileMu.Lock()
	defer mobileMu.Unlock()
	if mobileInst == nil {
		return ""
	}
	return mobileInst.getServerOrigin()
}

func stopMobile() {
	mobileMu.Lock()
	inst := mobileInst
	mobileInst = nil
	mobileMu.Unlock()
	if inst != nil {
		_ = inst.Stop()
	}
}

//export ObserpMobileStart
func ObserpMobileStart(cDataDir *C.char) *C.char {
	dir := ""
	if cDataDir != nil {
		dir = C.GoString(cDataDir)
	}
	entryURL, err := startOrResumeMobile(dir)
	if err != nil {
		return C.CString("ERR:" + err.Error())
	}
	return C.CString(entryURL)
}

//export ObserpMobileBaseURL
func ObserpMobileBaseURL() *C.char {
	return C.CString(currentMobileBaseURL())
}

//export ObserpMobileLoopbackLeaf
func ObserpMobileLoopbackLeaf() *C.char {
	mobileMu.Lock()
	defer mobileMu.Unlock()
	if mobileInst == nil {
		return C.CString("")
	}
	return C.CString(mobileInst.loopbackLeaf)
}

//export ObserpMobileVersion
func ObserpMobileVersion() *C.char {
	return C.CString(update.AppVersion)
}

//export ObserpMobileStop
func ObserpMobileStop() {
	stopMobile()
}

//export ObserpMobileFreeString
func ObserpMobileFreeString(ptr *C.char) {
	if ptr != nil {
		C.free(unsafe.Pointer(ptr))
	}
}
