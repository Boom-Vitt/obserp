package bundle

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsUninstallLeavesTheDataDirectory(t *testing.T) {
	script := windowsInstallerScript(t)
	section := nsisSection(t, script, "Uninstall")
	for _, line := range strings.Split(section, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "Delete ") && !strings.HasPrefix(trimmed, "RMDir ") {
			continue
		}
		if !strings.Contains(trimmed, "$INSTDIR") && !strings.Contains(trimmed, "$SMPROGRAMS") {
			t.Fatalf("uninstall path is outside the install directory: %s", trimmed)
		}
	}
	for _, forbidden := range []string{"OBSERP_DATA", ".local", "USERPROFILE", "postmaster.pid", "PG_VERSION", "server.log"} {
		if strings.Contains(section, forbidden) {
			t.Fatalf("uninstall section mentions %s", forbidden)
		}
	}
	for _, required := range []string{
		`Delete "$INSTDIR\obserp.exe"`,
		`RMDir /r "$INSTDIR\bundle"`,
		`RMDir "$INSTDIR"`,
	} {
		if !strings.Contains(section, required) {
			t.Fatalf("uninstall section missing %s", required)
		}
	}
	for _, line := range strings.Split(section, "\n") {
		if strings.TrimSpace(line) == `RMDir /r "$INSTDIR"` {
			t.Fatal("uninstall must not recursively delete the install directory")
		}
	}
}

func TestWindowsRenameInstallPreservesTheExistingProfile(t *testing.T) {
	script := windowsInstallerScript(t)
	if !strings.Contains(script, `InstallDir "$LOCALAPPDATA\BoomBigNose"`) {
		t.Fatal("rename must keep the existing default application directory")
	}
	section := nsisSection(t, script, "obserp")
	allowed := map[string]bool{
		`Delete "$INSTDIR\BoomBigNose.exe"`:    true,
		`Delete "$SMPROGRAMS\BoomBigNose.lnk"`: true,
		`Delete "$SMPROGRAMS\oserp.lnk"`:       true,
	}
	for _, line := range legacyRuntimeRemovals {
		allowed[line] = true
	}
	for _, line := range strings.Split(section, "\n") {
		line = strings.TrimSpace(line)
		if (strings.HasPrefix(line, "Delete ") || strings.HasPrefix(line, "RMDir ")) && !allowed[line] {
			t.Fatalf("rename installer removes more than the old application and shortcuts: %s", line)
		}
	}
	if !strings.Contains(section, `File /oname=obserp.exe "obserp.exe"`) {
		t.Fatal("rename installer must install the new desktop executable")
	}
}

// legacyRuntimeRemovals clear the pre-slim runtime on an in-place upgrade so
// Discover does not keep seeing node.exe + erp\server.js beside obserpd.
var legacyRuntimeRemovals = []string{
	`Delete "$INSTDIR\bundle\node.exe"`,
	`RMDir /r "$INSTDIR\bundle\erp"`,
	`RMDir /r "$INSTDIR\bundle\auth"`,
	`RMDir /r "$INSTDIR\bundle\postgrest"`,
}

func TestWindowsUpgradeRemovesTheLegacyRuntimeBeforeCopyingTheSlimBundle(t *testing.T) {
	section := nsisSection(t, windowsInstallerScript(t), "obserp")
	copyAt := strings.Index(section, `File /r "bundle\*.*"`)
	if copyAt < 0 {
		t.Fatal("installer does not copy the bundle")
	}
	for _, line := range legacyRuntimeRemovals {
		at := strings.Index(section, line)
		if at < 0 || at > copyAt {
			t.Fatalf("installer must run %s before copying the slim bundle", line)
		}
	}
}

func windowsInstallerScript(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		candidate := filepath.Join(dir, "packaging", "windows", "obserp.nsi")
		body, err := os.ReadFile(candidate)
		if err == nil {
			return string(body)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("obserp.nsi not found")
		}
		dir = parent
	}
}

func nsisSection(t *testing.T, script, name string) string {
	t.Helper()
	marker := `Section "` + name + `"`
	start := strings.Index(script, marker)
	if start < 0 {
		t.Fatalf("missing section %s", name)
	}
	rest := script[start:]
	end := strings.Index(rest, "SectionEnd")
	if end < 0 {
		t.Fatalf("section %s has no SectionEnd", name)
	}
	return rest[:end]
}
