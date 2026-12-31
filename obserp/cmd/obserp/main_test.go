//go:build desktop && darwin

package main

import (
	"reflect"
	"strings"
	"testing"

	"github.com/wailsapp/wails/v2/pkg/menu"
	"github.com/wailsapp/wails/v2/pkg/menu/keys"
)

func TestMacWindowMenuKeepsEditingAndFullscreenShortcut(t *testing.T) {
	m := appMenu(&App{})
	if len(m.Items) != 4 || m.Items[0].Role != menu.AppMenuRole || m.Items[1].Role != menu.EditMenuRole {
		t.Fatal("native App and Edit menus must remain available beside View")
	}
	view := m.Items[2]
	if view.Label != "View" || view.SubMenu == nil || len(view.SubMenu.Items) != 2 || view.SubMenu.Items[0].Label != "Reload" {
		t.Fatal("View must contain Reload and the native fullscreen toggle")
	}
	toggle := view.SubMenu.Items[1]
	want := keys.Combo("f", keys.CmdOrCtrlKey, keys.ControlKey)
	if toggle.Label != "Toggle Full Screen" || !reflect.DeepEqual(toggle.Accelerator, want) || toggle.Click == nil || toggle.Disabled {
		t.Fatal("fullscreen must have an enabled Ctrl+Cmd+F action")
	}
	toggle.Click(nil)
	help := m.Items[3]
	if help.Label != "Help" || help.SubMenu == nil || len(help.SubMenu.Items) != 1 {
		t.Fatal("missing native Help menu")
	}
	check := help.SubMenu.Items[0]
	if check.Label != "Check for Updates…" || check.Click == nil || check.Disabled {
		t.Fatal("missing native update action")
	}
}

func TestSplashHasNoModelActionsOrDefaultNavigation(t *testing.T) {
	body, err := assets.ReadFile("frontend/dist/index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, old := range []string{"pull-model", "PullLocalModel", "qwen", "โมเดล", "localhost:3100", "location.replace("} {
		if strings.Contains(string(body), old) {
			t.Errorf("splash still contains %q", old)
		}
	}
	app := new(App)
	if app.ERPReady() || app.ERPTarget() != "" {
		t.Fatal("navigation possible before startup")
	}
	app.OpenERP()
	if app.gate.EnteredERP() {
		t.Fatal("entered before startup")
	}
}
