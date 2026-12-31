//go:build mobileembed && android

package main

/*
#include <jni.h>
#include <stdlib.h>

static const char* obserp_jstring_utf(JNIEnv* env, jstring s) {
    if (s == NULL) return NULL;
    return (*env)->GetStringUTFChars(env, s, NULL);
}

static void obserp_release_utf(JNIEnv* env, jstring s, const char* utf) {
    if (s != NULL && utf != NULL) {
        (*env)->ReleaseStringUTFChars(env, s, utf);
    }
}

static jstring obserp_new_jstring(JNIEnv* env, const char* utf) {
    if (utf == NULL) utf = "";
    return (*env)->NewStringUTF(env, utf);
}
*/
import "C"

import (
	"os"
	"unsafe"

	"github.com/Boom-Vitt/obserp/internal/update"
)

// syncAndroidEnv mirrors C process env vars set via Os.setenv into Go's os.Getenv table
// because Go's android c-shared runtime snapshots environ before Activity code runs.
func syncAndroidEnv(keys ...string) {
	for _, key := range keys {
		cKey := C.CString(key)
		if cVal := C.getenv(cKey); cVal != nil {
			_ = os.Setenv(key, C.GoString(cVal))
		}
		C.free(unsafe.Pointer(cKey))
	}
}

//export Java_org_boombignose_bbnmobile_ObserpBridge_nativeStart
func Java_org_boombignose_bbnmobile_ObserpBridge_nativeStart(env *C.JNIEnv, clazz C.jclass, jDataDir C.jstring) C.jstring {
	syncAndroidEnv("OBSERP_MOBILE_LOCAL_ONLY", "OBSERP_MOBILE_SEED_FIXTURE", "OBSERP_MOBILE_FIXTURE_PASSWORD", "OBSERP_TAILSCALE_SERVER_ORIGIN", "OBSERP_MOBILE_LOOPBACK_PORT")
	cDir := C.obserp_jstring_utf(env, jDataDir)
	dir := ""
	if cDir != nil {
		dir = C.GoString(cDir)
		C.obserp_release_utf(env, jDataDir, cDir)
	}
	entryURL, err := startOrResumeMobile(dir)
	out := entryURL
	if err != nil {
		out = "ERR:" + err.Error()
	}
	cOut := C.CString(out)
	defer C.free(unsafe.Pointer(cOut))
	return C.obserp_new_jstring(env, cOut)
}

//export Java_org_boombignose_bbnmobile_ObserpBridge_nativeBaseURL
func Java_org_boombignose_bbnmobile_ObserpBridge_nativeBaseURL(env *C.JNIEnv, clazz C.jclass) C.jstring {
	cOut := C.CString(currentMobileBaseURL())
	defer C.free(unsafe.Pointer(cOut))
	return C.obserp_new_jstring(env, cOut)
}

//export Java_org_boombignose_bbnmobile_ObserpBridge_nativeServerOrigin
func Java_org_boombignose_bbnmobile_ObserpBridge_nativeServerOrigin(env *C.JNIEnv, clazz C.jclass) C.jstring {
	cOut := C.CString(currentMobileServerOrigin())
	defer C.free(unsafe.Pointer(cOut))
	return C.obserp_new_jstring(env, cOut)
}

//export Java_org_boombignose_bbnmobile_ObserpBridge_nativeVersion
func Java_org_boombignose_bbnmobile_ObserpBridge_nativeVersion(env *C.JNIEnv, clazz C.jclass) C.jstring {
	cOut := C.CString(update.AppVersion)
	defer C.free(unsafe.Pointer(cOut))
	return C.obserp_new_jstring(env, cOut)
}

//export Java_org_boombignose_bbnmobile_ObserpBridge_nativeStop
func Java_org_boombignose_bbnmobile_ObserpBridge_nativeStop(env *C.JNIEnv, clazz C.jclass) {
	stopMobile()
}
