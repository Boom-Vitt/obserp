//go:build linux && !android && (amd64 || arm64)

package etax

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha512"
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Exercise the real loader and LP64 calling convention without a vendor
// library, hardware, login or signing key in the C module.
func TestPKCS11Module(t *testing.T) {
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("no C compiler for the synthetic module")
	}
	path := filepath.Join(t.TempDir(), "fixture.so")
	mode := "-shared"
	if runtime.GOOS == "darwin" {
		mode = "-dynamiclib"
	}
	cmd := exec.Command(cc, mode, "-fPIC", "-x", "c", "-", "-o", path)
	cmd.Stdin = strings.NewReader(p11ModuleFixture)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	id := []byte{9}
	for _, cfg := range []struct {
		path, serial string
		key          []byte
	}{
		{path + "\x00ignored", "test", id},
		{path, "", id},
		{path, "test", nil},
		{path + ".missing", "test", id},
	} {
		if token, err := OpenPKCS11(cfg.path, cfg.serial, cfg.key, &key.PublicKey); token != nil || !errors.Is(err, ErrTokenUnavailable) {
			t.Fatal("invalid module or key selection accepted")
		}
	}
	token, err := OpenPKCS11(path, "test", id, &key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	defer token.Close()
	id[0] = 0
	if other, err := OpenPKCS11(path, "test", []byte{9}, &key.PublicKey); other != nil || !errors.Is(err, ErrTokenUnavailable) {
		t.Fatal("second client acquired the module")
	}
	digest := sha512.Sum512([]byte("synthetic"))
	if sig, err := token.SignSHA512(digest[:]); sig != nil || !errors.Is(err, ErrSignUncertain) {
		t.Fatalf("expected simulated removal during C_Sign: %v", err)
	}
	if err := token.Close(); err != nil {
		t.Fatal(err)
	}
}

const p11ModuleFixture = `
#include <string.h>
typedef unsigned long U;
typedef unsigned char B;
typedef struct {U kind; B *p; U n;} Attr;
static int ready, opened, searching, reads, signed_once;
static U init(void *p) { if (ready || p) return 0x191; ready=1; return 0; }
static U finish(void *p) { return p || !ready || opened || searching || signed_once!=1; }
static U slots(B present, U *ids, U *n) {
	if (!ready || !present || !n) return 1;
	if (ids) {if (*n != 1) return 1; *ids=17;}
	*n=1; return 0;
}
static U slot(U id, void *buf) {
	struct Info {B description[64], maker[32]; U flags; B versions[4];} *info=buf;
	memset(info,0,sizeof *info); info->flags=5; return id!=17;
}
static U token(U id, void *buf) {
	struct Info {B label[32], maker[32], model[16], serial[16]; U flags, counts[10]; B versions[4],time[16];} *info=buf;
	memset(info,0,sizeof *info); memcpy(info->serial,"test            ",16); info->flags=4; return id!=17;
}
static U start(U slot,U flags,void *app,void *cb,U *session) {
	if (slot!=17 || flags!=4 || app || cb || opened) return 1;
	*session=42; opened=1; return 0;
}
static U stop(U session) {opened=0;return session!=42;}
static U state(U session,U *s) {s[0]=17; s[1]=1; s[2]=4; s[3]=0;return session!=42;}
static U begin(U session, Attr *attrs,U n) {
	if (session!=42 || !opened) return 1;
	for (U i=0;i<n;i++) {
		if (attrs[i].kind==0x102 && attrs[i].n==1 && *attrs[i].p==9) {
			searching=1;return 0;
		}
	}
	return 1;
}
static U find(U session,U *obj,U max,U *count) {
	if (session!=42 || !searching || max!=1) return 1;
	*obj=99; *count=(reads++==0); return 0;
}
static U end(U session) {searching=0;return session!=42;}
static U prepare(U session,Attr *mech,U obj) {
	return session!=42 || obj!=99 || mech->kind!=1 || mech->p || mech->n;
}
static U sign_data(U session,B *data,U n,B *out,U *size) {
	if (session!=42 || n!=83 || data[0]!=0x30 || data[18]!=64 || !out || *size!=256) return 0x101;
	signed_once++;return 0x32;
}
static struct Functions {
	B version[2];
	void *initialize,*finalize,*info,*list,*slotlist,*slotinfo,*tokeninfo;
	void *mechanisms[2],*token_admin[3],*open,*close,*closeall,*session;
	void *opstate[2],*login,*logout,*objects[6],*findinit,*find,*findfinal;
	void *encrypt[4],*decrypt[4],*digest[5],*signinit,*sign;
} module={
	.version={2,40},.initialize=init,.finalize=finish,.slotlist=slots,.slotinfo=slot,.tokeninfo=token,
	.open=start,.close=stop,.session=state,.findinit=begin,.find=find,.findfinal=end,.signinit=prepare,.sign=sign_data
};
U C_GetFunctionList(struct Functions **out) {*out=&module;return 0;}
`
