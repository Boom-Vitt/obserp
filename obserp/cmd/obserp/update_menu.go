//go:build desktop

package main

import (
	"errors"
	"fmt"

	"github.com/Boom-Vitt/obserp/internal/update"
	"github.com/wailsapp/wails/v2/pkg/menu"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

func addUpdateMenu(m *menu.Menu, app *App) {
	m.AddSubmenu("Help").AddText("Check for Updates…", nil, func(*menu.CallbackData) {
		go app.checkForUpdates()
	})
}

func (a *App) checkForUpdates() {
	ctx := a.ctx
	if ctx == nil {
		return
	}
	notice := func(message string) {
		_, _ = runtime.MessageDialog(ctx, runtime.MessageDialogOptions{
			Type: runtime.InfoDialog, Title: "Obserp Update", Message: message, Buttons: []string{"OK"},
		})
	}
	if a.helper == nil {
		notice("The desktop update helper is unavailable.")
		return
	}
	// The splash can run an explicit offline database migration. Let it finish
	// before offering an update that would shut its process down.
	if !a.upgrading.TryLock() {
		notice("An update or database upgrade is already in progress.")
		return
	}
	release, err := a.helper.CheckMacUpdate(ctx, func(release update.Release) bool {
		const cancel, install = "Cancel", "Install and Restart"
		answer, err := runtime.MessageDialog(ctx, runtime.MessageDialogOptions{
			Type: runtime.QuestionDialog, Title: "Update Obserp",
			Message: fmt.Sprintf("Install Obserp %s? Save your work first. Obserp will download the update, then quit and reopen.", release.Version),
			Buttons: []string{cancel, install}, DefaultButton: cancel, CancelButton: cancel,
		})
		return err == nil && answer == install
	})
	if release.State != "restarting" {
		a.upgrading.Unlock()
	}
	switch {
	case errors.Is(err, update.ErrBusy):
		notice("An update check or installation is already in progress.")
	case err != nil:
		notice("Obserp could not install the update. " + err.Error())
	case release.State == "current":
		notice("Obserp " + update.AppVersion + " is up to date.")
	case release.Message != "":
		notice(release.Message)
	}
}
