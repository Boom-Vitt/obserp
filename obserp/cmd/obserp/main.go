//go:build desktop

// Command obserp is the obserp window. It refuses cloud
// credentials, then opens a Wails webview and navigates that window to the
// local ERP (native obserpd kernel or bundled server). It does not proxy the page
// and it does not call a cloud model.
package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	_ "github.com/Boom-Vitt/obserp/internal/envcompat"
	"os"
	"os/signal"
	goruntime "runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/launch"
	"github.com/Boom-Vitt/obserp/internal/networkcollector"
	"github.com/Boom-Vitt/obserp/internal/policy"
	"github.com/Boom-Vitt/obserp/internal/shell"
	"github.com/Boom-Vitt/obserp/internal/update"
	"github.com/Boom-Vitt/obserp/nav"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/menu"
	"github.com/wailsapp/wails/v2/pkg/menu/keys"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

//go:embed all:frontend/dist
var assets embed.FS

// appIcon is the obserp app icon, rendered by packaging/brand/render.py.
// Windows uses rsrc_windows_amd64.syso, built from packaging/windows/icon.ico. macOS uses packaging/macos/icon.icns
// inside the app bundle. This PNG is the Linux window icon.
//
//go:embed icon.png
var appIcon []byte

func main() {
	bundle.ApplyHostInferencePolicy()
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "obserp: %s\n", err.Error())
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) == 2 && os.Args[1] == "--model-hardware" {
		return bundle.WriteHardwareReport(context.Background(), os.Stdout)
	}
	// Explicit opt-in headless mode uses the same native collector as the harness.
	// It never launches the webview, local services, or an automatic collector.
	if len(os.Args) > 1 && os.Args[1] == "--network-collector" {
		return networkcollector.Execute(context.Background(), os.Args[2:], os.Stdout)
	}
	primary, err := claimGUIInstance()
	if err != nil || !primary {
		return err
	}
	if err := bundle.LoadRuntimeConfig(); err != nil {
		return err
	}
	if err := policy.CheckEnv(os.Getenv); err != nil {
		return err
	}
	app := &App{}
	if dir, err := update.Dir(); err == nil {
		if helper, err := update.Start(dir); err == nil {
			app.helper = helper
			_ = os.Setenv("OBSERP_UPDATE_URL", helper.BaseURL)
			_ = os.Setenv("OBSERP_UPDATE_TOKEN", helper.Token)
		} else {
			fmt.Fprintf(os.Stderr, "obserp: update helper did not start\n")
		}
	}
	// The window loads the local obserpd kernel server (or bundled Next server). Finance,
	// bank lines, cash at close, the month-end checklist, statements, and the accountant
	// pack are routes on that server (shell.FinanceScreens). The brochure in site/ is not
	// this window's target.
	var firstLoad sync.Once
	return wails.Run(&options.App{
		Title:            "obserp",
		Width:            1280,
		Height:           800,
		MinWidth:         720,
		MinHeight:        520,
		BackgroundColour: options.NewRGB(0xF4, 0xEF, 0xE4),
		// Closing the window hides the app, so the page stays signed in and reminders still reach
		// the owner as native notifications. Quit (Cmd-Q or the menu) still runs OnShutdown.
		HideWindowOnClose: true,
		// macOS routes Cmd+V/C/X/A/Z to the webview only through an Edit menu.
		// Without it, login fields refuse paste and editing shortcuts.
		Menu: appMenu(app),
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		Bind: []interface{}{
			app,
		},
		OnStartup: app.startup,
		// Once: the ERP page also fires DOM ready and must not be re-navigated.
		// If this path is lost, the splash polls ERPReady and calls OpenERP.
		OnDomReady: func(ctx context.Context) {
			firstLoad.Do(func() {
				installNotifications()
				go func() {
					wait, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
					defer cancel()
					target, err := startLocal(wait)
					if err != nil {
						fmt.Fprintf(os.Stderr, "obserp: %s\n", err.Error())
						if failure, scriptErr := nav.BootFailure(err.Error()); scriptErr == nil {
							runtime.WindowExecJS(ctx, failure)
						}
						return
					}
					app.target.Store(target)
					app.OpenERP()
				}()
			})
		},
		OnShutdown: func(context.Context) {
			bundle.StopRunning()
		},
		// Wails leaves the native zoom button disabled when Mac is nil.
		Mac: &mac.Options{DisableZoom: false},
		Linux: &linux.Options{
			Icon:             appIcon,
			ProgramName:      "obserp",
			WebviewGpuPolicy: linux.WebviewGpuPolicyNever,
		},
	})
}

// App exposes only allowlisted splash/navigation methods to the local webview.
// Privileged host actions permanently lock once the ERP loads and require native OS confirmation.
type App struct {
	upgrading sync.Mutex
	gate      shell.HostGate
	helper    *update.Helper
	ctx       context.Context
	target    atomic.Value // browser origin, published only after startup succeeds
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	// Route a terminal interrupt or service stop through the same owned-stack
	// cleanup as Cmd-Q. External model servers and other profiles are never registered.
	interrupted, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	go func() {
		defer stop()
		<-interrupted.Done()
		if ctx.Err() == nil {
			runtime.Quit(ctx)
		}
	}()
	if a.helper == nil {
		return
	}
	a.helper.SetQuit(func() { runtime.Quit(ctx) })
	a.helper.SetWindow(update.Window{
		OpenAuth: func(challenge, state string) error {
			if !a.ERPReady() {
				return errors.New("ERP ยังไม่พร้อม")
			}
			cfg, err := bundle.ValidateConfig(a.ERPTarget())
			if err != nil {
				return err
			}
			url, err := update.AuthURL(cfg.AppOrigin(), challenge, state)
			if err != nil {
				return err
			}
			runtime.BrowserOpenURL(ctx, url)
			return nil
		},
		IsFullscreen: func() bool { return runtime.WindowIsFullscreen(ctx) },
		SetFullscreen: func(on bool) {
			if on {
				runtime.WindowFullscreen(ctx)
			} else {
				runtime.WindowUnfullscreen(ctx)
			}
		},
	})
}

// ERPReady reflects completed startup, never the presence of an unowned listener.
func (a *App) ERPReady() bool { return a.ERPTarget() != "" }

func (a *App) ERPTarget() string {
	target, _ := a.target.Load().(string)
	return target
}

func (a *App) OpenERP() {
	target := a.ERPTarget()
	if a.ctx == nil || target == "" {
		return
	}
	if script, err := nav.Script(target); err == nil {
		setReconnectTarget(target)
		a.gate.MarkEnteredERP()
		runtime.WindowExecJS(a.ctx, script)
	}
}

func (a *App) confirmHostAction(action shell.HostAction) error {
	return a.gate.Authorize(action, func(req shell.ConfirmRequest) (string, error) {
		if a.ctx == nil {
			return "", shell.ErrConfirmationUnavailable
		}
		return runtime.MessageDialog(a.ctx, runtime.MessageDialogOptions{
			Type:          runtime.QuestionDialog,
			Title:         req.Title,
			Message:       req.Message,
			Buttons:       []string{req.CancelButton, req.ConfirmButton},
			DefaultButton: req.CancelButton,
			CancelButton:  req.CancelButton,
		})
	})
}

// UpgradeDatabase is the splash button for a database made by an older release. It takes a verified copy of the
// stopped data directory, runs the same offline secure-db migration as the CLI, then starts the ERP. Nothing runs
// at startup; the owner clicks it and confirms via native OS dialog. It returns the backup folder.
func (a *App) UpgradeDatabase() (string, error) {
	if err := a.confirmHostAction(shell.ActionUpgradeDatabase); err != nil {
		return "", err
	}
	if !a.upgrading.TryLock() {
		return "", errors.New("the upgrade is already running")
	}
	defer a.upgrading.Unlock()
	if err := policy.CheckEnv(os.Getenv); err != nil {
		return "", err
	}
	root := os.Getenv("OBSERP_BUNDLE")
	if root == "" {
		if exe, err := os.Executable(); err == nil {
			root = bundle.DefaultRoot(exe)
		}
	}
	if !bundle.Valid(root) {
		return "", errors.New("this build has no bundled runtime to upgrade with")
	}
	layout, err := bundle.Discover(root)
	if err != nil {
		return "", err
	}
	data, err := bundle.DataDir()
	if err != nil {
		return "", err
	}
	backup := ""
	if bundle.NeedsUpgrade(data) {
		if backup, err = bundle.BackupBeforeUpgrade(data, time.Now()); err != nil {
			return "", err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if err := bundle.SecureDatabase(ctx, layout, data); err != nil {
			return backup, fmt.Errorf("%w (a full copy of your data was saved first at %s)", err, backup)
		}
	}
	wait, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	target, err := startLocal(wait)
	if err != nil {
		return backup, err
	}
	a.target.Store(target)
	a.OpenERP()
	return backup, nil
}

func startLocal(ctx context.Context) (string, error) {
	root := os.Getenv("OBSERP_BUNDLE")
	if root == "" {
		if exe, err := os.Executable(); err == nil {
			root = bundle.DefaultRoot(exe)
		}
	}
	if bundle.Valid(root) || os.Getenv("OBSERP_BUNDLE") != "" {
		layout, err := bundle.Discover(root)
		if err != nil {
			return "", err
		}
		data, err := bundle.DataDir()
		if err != nil {
			return "", err
		}
		if os.Getenv("OBSERP_ERP_URL") != "" {
			target, err := bundle.PreferredERPOrigin(data)
			if err != nil {
				return "", err
			}
			if bundle.OwnsERPListener(ctx, data, target) {
				if ok, err := launch.Ready(ctx, target); err == nil && ok {
					return target, nil
				}
			}
		}
		return bundle.StartInstalled(ctx, layout, data)
	}
	target, err := shell.ERPURL(os.Getenv("OBSERP_ERP_URL"))
	if err != nil {
		return "", err
	}
	err = launch.Ensure(ctx, target)
	return target, err
}

// appMenu gives the window the standard App and Edit menus so text inputs
// (email, password) receive keyboard editing on macOS, plus View > Reload
// (Cmd+R), which reloads only the current page, not the bundled services.
func appMenu(app *App) *menu.Menu {
	m := menu.NewMenu()
	m.Append(menu.AppMenu())
	m.Append(menu.EditMenu())
	view := m.AddSubmenu("View")
	view.AddText("Reload", keys.CmdOrCtrl("r"), func(*menu.CallbackData) {
		if app.ctx != nil {
			runtime.WindowExecJS(app.ctx, "location.reload()")
		}
	})
	if goruntime.GOOS == "darwin" {
		addUpdateMenu(m, app)
		view.AddText("Toggle Full Screen", keys.Combo("f", keys.CmdOrCtrlKey, keys.ControlKey), func(*menu.CallbackData) {
			ctx := app.ctx
			if ctx == nil {
				return
			}
			if runtime.WindowIsFullscreen(ctx) {
				runtime.WindowUnfullscreen(ctx)
			} else {
				runtime.WindowFullscreen(ctx)
			}
		})
	}
	return m
}
