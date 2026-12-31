package bundle

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The app verifies Auth's HS256 access tokens itself (lib/auth/hs256.ts) with the secret Auth and PostgREST share.
// That secret reaches the bundled server, and only it, as the server-only SUPABASE_JWT_SECRET.

// fakeSecret is a synthetic secret in the shape the bundle generates (32 random bytes as hex), made fresh for each
// test so that no secret-shaped literal is stored in git.
func fakeSecret(t *testing.T) string {
	t.Helper()
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(buf)
}

func envValue(env []string, name string) (string, bool) {
	for _, item := range env {
		if value, ok := strings.CutPrefix(item, name+"="); ok {
			return value, true
		}
	}
	return "", false
}

func TestSigningSecretReachesTheAppEnvironmentFromTheInstallsOwnFile(t *testing.T) {
	t.Setenv("OBSERP_API_PORT", "")
	t.Setenv("OBSERP_PUBLIC_ORIGIN", "")
	dir := t.TempDir()
	keys, err := ensureLocalKeys(dir)
	if err != nil {
		t.Fatal(err)
	}
	// A value inherited from the launcher's shell must never stand in for the install's own secret.
	inherited := fakeSecret(t)
	parent := []string{"PATH=/usr/bin", "SUPABASE_JWT_SECRET=" + inherited}
	layout := writeBundle(t, t.TempDir(), false)
	cmd, err := ERPCommand(layout, "http://127.0.0.1:3100", withLocalKeys(parent, dir))
	if err != nil {
		t.Fatal(err)
	}
	got, ok := envValue(cmd.Env, "SUPABASE_JWT_SECRET")
	if !ok || got != keys.secret {
		t.Fatalf("the app environment has no SUPABASE_JWT_SECRET from jwt.secret: present=%v", ok)
	}
	if strings.Contains(strings.Join(cmd.Env, "\n"), inherited) {
		t.Fatal("an inherited signing secret reached the app")
	}
	// It appears once, under a server-only name: never in a NEXT_PUBLIC_ variable, which Next inlines into browser code.
	count := 0
	for _, item := range cmd.Env {
		if strings.Contains(item, keys.secret) {
			count++
			if !strings.HasPrefix(item, "SUPABASE_JWT_SECRET=") || strings.HasPrefix(item, "NEXT_PUBLIC_") {
				t.Fatalf("signing secret under an unexpected name: %s", strings.SplitN(item, "=", 2)[0])
			}
		}
	}
	if count != 1 {
		t.Fatalf("signing secret appears in %d environment entries, want 1", count)
	}
}

func TestSigningSecretIsLeftOutWhenTheFileIsMissingOrNotPrivate(t *testing.T) {
	t.Setenv("OBSERP_API_PORT", "")
	parent := []string{"SUPABASE_JWT_SECRET=" + fakeSecret(t)}
	// No keys at all: the inherited value is still dropped.
	if _, ok := envValue(withLocalKeys(parent, t.TempDir()), "SUPABASE_JWT_SECRET"); ok {
		t.Fatal("an inherited signing secret survived a data directory without keys")
	}
	dir := t.TempDir()
	if _, err := ensureLocalKeys(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "jwt.secret")); err != nil {
		t.Fatal(err)
	}
	if _, ok := envValue(withLocalKeys(parent, dir), "SUPABASE_JWT_SECRET"); ok {
		t.Fatal("the app got a signing secret without a jwt.secret file")
	}
	// The other local keys still arrive, so only the local verification is off.
	if _, ok := envValue(withLocalKeys(parent, dir), "SUPABASE_SERVICE_ROLE_KEY"); !ok {
		t.Fatal("the service key went missing with the signing secret")
	}
	if runtime.GOOS == "windows" {
		return // A DACL, not the POSIX mode, decides there.
	}
	if err := os.WriteFile(filepath.Join(dir, "jwt.secret"), []byte(fakeSecret(t)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := envValue(withLocalKeys(parent, dir), "SUPABASE_JWT_SECRET"); ok {
		t.Fatal("a world-readable jwt.secret reached the app")
	}
}

func TestChildEnvDropsASigningSecretOfAnotherShapeWithoutEchoingIt(t *testing.T) {
	secret := fakeSecret(t)
	env, err := ChildEnv([]string{"SUPABASE_JWT_SECRET=" + secret}, "3100")
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := envValue(env, "SUPABASE_JWT_SECRET"); !ok || got != secret {
		t.Fatal("a well-formed signing secret did not pass ChildEnv")
	}
	for name, value := range map[string]string{
		"short":     "too-short",
		"space":     secret[:20] + " " + secret[20:],
		"newline":   secret + "\nINJECTED=1",
		"tab":       secret + "\t",
		"non-ascii": secret[:60] + "é",
		"oversized": strings.Repeat("a", 513),
		"empty":     "",
	} {
		env, err := ChildEnv([]string{"SUPABASE_JWT_SECRET=" + value}, "3100")
		if err != nil {
			t.Fatalf("%s: a bad signing secret must be dropped, not fail the start: %v", name, err)
		}
		if _, ok := envValue(env, "SUPABASE_JWT_SECRET"); ok {
			t.Fatalf("%s: signing secret of the wrong shape was forwarded", name)
		}
		if strings.Contains(strings.Join(env, "\n"), "INJECTED") {
			t.Fatalf("%s: a newline in the secret injected another variable", name)
		}
	}
}

func TestChildEnvNeverInventsAPublicNameForTheSigningSecret(t *testing.T) {
	secret := fakeSecret(t)
	env, err := ChildEnv([]string{"NEXT_PUBLIC_SUPABASE_JWT_SECRET=" + secret, "SUPABASE_JWT_SECRET=" + secret}, "3100")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := envValue(env, "NEXT_PUBLIC_SUPABASE_JWT_SECRET"); ok {
		t.Fatal("a NEXT_PUBLIC_ signing secret was forwarded")
	}
}

func TestSigningSecretNeverReachesTheAuthOrPostgRESTProcessesUnderThisName(t *testing.T) {
	secret := fakeSecret(t)
	t.Setenv("SUPABASE_JWT_SECRET", secret)
	if _, ok := envValue(copiedProcessEnv(), "SUPABASE_JWT_SECRET"); ok {
		t.Fatal("copiedProcessEnv forwards SUPABASE_JWT_SECRET")
	}
	auth := strings.Join(authProcessEnv("/private/migrations", secret), "\n")
	if strings.Contains(auth, "SUPABASE_JWT_SECRET") {
		t.Fatal("the Auth server was given the app's variable")
	}
	if !strings.Contains(auth, "GOTRUE_JWT_SECRET="+secret) || !strings.Contains(strings.Join(postgrestProcessEnv(secret), "\n"), "PGRST_JWT_SECRET="+secret) {
		t.Fatal("Auth and PostgREST lost the shared secret")
	}
}

func TestServiceLogRedactsTheAppsSigningSecretAndTheSharedOnes(t *testing.T) {
	app, gotrue, pgrst := fakeSecret(t), fakeSecret(t), fakeSecret(t)
	var out strings.Builder
	w := redactedServiceLog(&out, []string{"SUPABASE_JWT_SECRET=" + app, "GOTRUE_JWT_SECRET=" + gotrue, "PGRST_JWT_SECRET=" + pgrst})
	// A line split across writes is still redacted.
	for _, chunk := range []string{"app saw " + app[:12], app[12:] + " and " + gotrue + " ", "and " + pgrst + "\n"} {
		if _, err := w.Write([]byte(chunk)); err != nil {
			t.Fatal(err)
		}
	}
	got := out.String()
	for _, secret := range []string{app, gotrue, pgrst} {
		if strings.Contains(got, secret) {
			t.Fatalf("a secret reached the log: %q", got)
		}
	}
	if strings.Count(got, "[redacted]") != 3 {
		t.Fatalf("log = %q", got)
	}
}
