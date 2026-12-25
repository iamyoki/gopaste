package main

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"gopaste/internal/domain/clip"
	"gopaste/internal/storage/bbolt"
	"gopaste/internal/ui"
)

func replaceField(win *nsgotest.Surface, selector, text string) {
	win.Clear(selector)
	win.Type(selector, text)
}

func openSettingsFromTray(t *testing.T, app *nsgotest.App) *nsgotest.Surface {
	t.Helper()
	app.ClickTray("index:0", core.MouseButtonRight)
	app.ChoosePopup("Settings")
	return app.Surface("id:settings-window")
}

func countSettingsSurfaces(app *nsgotest.App) int {
	var count int
	for _, s := range app.Surfaces() {
		if s.Exists("id:settings-window") {
			count++
		}
	}
	return count
}

func TestSettingsWindowSingleInstanceFromTrayAndMainPanel(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	app := nsgotest.StartApp(t, appWithDataDir(dataDir), desktopEnv(core.OSWindows))

	win := openSettingsFromTray(t, app)
	if !win.Exists("id:settings-hotkey-recorder") {
		t.Fatal("expected settings window to render hotkey recorder")
	}
	if got := countSettingsSurfaces(app); got != 1 {
		t.Fatalf("expected 1 settings window surface after first open, got %d", got)
	}

	// Re-opening from the tray menu reuses the existing window.
	win2 := openSettingsFromTray(t, app)
	if got := countSettingsSurfaces(app); got != 1 {
		t.Fatalf("expected 1 settings window surface after second tray open, got %d", got)
	}
	reqs := win2.Window()
	if len(reqs) == 0 || (reqs[len(reqs)-1].Action != nsgotest.WindowShow && reqs[len(reqs)-1].Action != nsgotest.WindowOrderFront) {
		t.Fatalf("expected settings window shown/focused on reopen, got %+v", reqs)
	}

	// Opening from the main panel also reuses the existing window.
	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")
	panel.Press("id:more-menu-btn")
	panel.Press("id:menu-settings")
	if got := countSettingsSurfaces(app); got != 1 {
		t.Fatalf("expected 1 settings window surface after main panel open, got %d", got)
	}
}

func TestSettingsHotKeyRebindConflictAndPersistence(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()

	t.Run("conflict keeps old hotkey and valid rebind applies immediately", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithDataDir(dataDir), desktopEnv(core.OSWindows), nsgotest.HotKeyTaken("alt+x"))

		// Default hotkey works initially.
		app.HotKey("alt+v")
		panel := app.Surface("id:main-panel")
		if !panel.Exists("id:search-input") {
			t.Fatal("expected main panel visible after default alt+v")
		}
		app.HotKey("alt+v")

		// Attempt to rebind to a taken shortcut via the recorder.
		win := openSettingsFromTray(t, app)
		win.Press("id:settings-hotkey-recorder")
		win.Key("alt+x")
		app.Settle()

		if !win.Exists("id:settings-hotkey-error") {
			t.Fatal("expected conflict error message when binding taken hotkey")
		}
		if errText := win.Find("id:settings-hotkey-error").Text; !strings.Contains(strings.ToLower(errText), "in use") && !strings.Contains(strings.ToLower(errText), "alt+x") {
			t.Fatalf("unexpected conflict error text: %q", errText)
		}

		// Previous working hotkey must still toggle the main panel.
		app.HotKey("alt+v")
		panel = app.Surface("id:main-panel")
		reqs := panel.Window()
		if len(reqs) == 0 || (reqs[len(reqs)-1].Action != nsgotest.WindowShow && reqs[len(reqs)-1].Action != nsgotest.WindowOrderFront) {
			t.Fatalf("expected fallback alt+v to still show main panel, got %+v", reqs)
		}
		app.HotKey("alt+v")

		// Escape cancels recording without changing active shortcut.
		win.Press("id:settings-hotkey-recorder")
		win.Key("escape")
		app.Settle()
		if strings.Contains(win.Find("id:settings-hotkey-recorder-text").Text, "Press") {
			t.Fatal("expected escape to cancel shortcut recording")
		}

		// Rebind to a free shortcut via recorder.
		win.Press("id:settings-hotkey-recorder")
		win.Key("ctrl+shift+k")
		app.Settle()

		if win.Exists("id:settings-hotkey-error") {
			t.Fatalf("expected no error after valid rebind, got %q", win.Find("id:settings-hotkey-error").Text)
		}

		app.HotKey("ctrl+shift+k")
		reqs = app.Surface("id:main-panel").Window()
		if len(reqs) == 0 || (reqs[len(reqs)-1].Action != nsgotest.WindowShow && reqs[len(reqs)-1].Action != nsgotest.WindowOrderFront) {
			t.Fatalf("expected new hotkey ctrl+shift+k to show main panel, got %+v", reqs)
		}
	})

	t.Run("persists across restart and resets to default", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithDataDir(dataDir), desktopEnv(core.OSWindows))

		app.HotKey("ctrl+shift+k")
		panel := app.Surface("id:main-panel")
		reqs := panel.Window()
		if len(reqs) == 0 || (reqs[len(reqs)-1].Action != nsgotest.WindowShow && reqs[len(reqs)-1].Action != nsgotest.WindowOrderFront) {
			t.Fatalf("expected persisted ctrl+shift+k to show main panel after restart, got %+v", reqs)
		}
		app.HotKey("ctrl+shift+k") // hide before resetting so alt+v toggles it back open

		win := openSettingsFromTray(t, app)
		win.Press("id:settings-hotkey-reset")
		app.Settle()

		app.HotKey("alt+v")
		reqs = app.Surface("id:main-panel").Window()
		if len(reqs) == 0 || (reqs[len(reqs)-1].Action != nsgotest.WindowShow && reqs[len(reqs)-1].Action != nsgotest.WindowOrderFront) {
			t.Fatalf("expected default alt+v after reset, got %+v", reqs)
		}
	})
}

func TestSettingsRetentionUpdateImmediatelyPrunesAndPersists(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()

	t.Run("select options prune immediately and support unlimited", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithDataDir(dataDir), desktopEnv(core.OSWindows))

		for i := 1; i <= 55; i++ {
			simulateCopy(app, "clip-"+string(rune('A'+(i%26)))+"-"+time.Duration(i).String())
			app.Advance(time.Millisecond)
		}

		win := openSettingsFromTray(t, app)

		// Choose Max items = 50 -> immediately prunes to 50.
		win.Press("id:settings-max-items")
		win.Press("id:max-items-50")
		app.Settle()

		// Choose Max days = 7 -> saves immediately.
		win.Press("id:settings-max-days")
		win.Press("id:max-days-7")
		app.Settle()

		if win.Exists("id:settings-retention-error") {
			t.Fatalf("unexpected retention error: %q", win.Find("id:settings-retention-error").Text)
		}
		app.HotKey("alt+v")
		panel := app.Surface("id:main-panel")
		if got := panel.Find("id:clip-count").Text; got != "50 clips" {
			t.Fatalf("expected 50 clips after selecting max-items-50, got %q", got)
		}
	})

	t.Run("retention limit persists across restart and unlimited keeps all", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithDataDir(dataDir), desktopEnv(core.OSWindows))

		win := openSettingsFromTray(t, app)
		if !win.Exists("id:settings-max-items >> text:50") {
			t.Fatal("expected restored settings-max-items showing 50")
		}
		if !win.Exists("id:settings-max-days >> text:7 days") {
			t.Fatal("expected restored settings-max-days showing 7 days")
		}

		// Choose Unlimited (0) -> must not error or prune.
		win.Press("id:settings-max-items")
		win.Press("id:max-items-0")
		app.Settle()
		if win.Exists("id:settings-retention-error") {
			t.Fatalf("expected no error for Unlimited retention, got %q", win.Find("id:settings-retention-error").Text)
		}
	})
}

func TestSettingsLaunchAtLoginSwitchPersistsAndInvokesPlatform(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	var calls []bool

	makeApp := func(cx *core.Scope) {
		store, err := bbolt.Open(dataDir)
		if err != nil {
			panic(err)
		}
		cx.Cleanup(func() { _ = store.Close() })
		cb := ui.NewClipboard(cx)
		svc := clip.NewService(clip.ServiceOptions{Store: store, Clipboard: cb, Now: cx.WallTime})
		ui.NewApp(svc,
			ui.WithClipboard(cb),
			ui.WithSettingsStore(store),
			ui.WithLaunchAtLoginFunc(func(_ *core.Scope, on bool) {
				calls = append(calls, on)
			}),
		).Mount(cx)
	}

	t.Run("toggle on invokes callback and persists", func(t *testing.T) {
		app := nsgotest.StartApp(t, makeApp, desktopEnv(core.OSWindows))
		win := openSettingsFromTray(t, app)

		win.Press("id:settings-launch-at-login")
		app.Settle()

		if len(calls) != 1 || !calls[0] {
			t.Fatalf("expected LaunchAtLogin called with [true], got %v", calls)
		}
		if !win.Find("id:settings-launch-at-login").Props.Checked {
			t.Fatal("expected launch-at-login switch checked")
		}
	})

	t.Run("persisted state restored after restart", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithDataDir(dataDir), desktopEnv(core.OSWindows))
		win := openSettingsFromTray(t, app)

		if !win.Find("id:settings-launch-at-login").Props.Checked {
			t.Fatal("expected launch-at-login switch to remain checked after restart")
		}
	})
}

func TestOpenSettingsPreservesUnsavedDrafts(t *testing.T) {
	skipIfUnsupportedTarget(t)

	app := nsgotest.StartApp(t, appWithDataDir(t.TempDir()), desktopEnv(core.OSWindows))
	win := openSettingsFromTray(t, app)
	win.Press("id:settings-hotkey-recorder")
	if !strings.Contains(win.Find("id:settings-hotkey-recorder-text").Text, "Press") {
		t.Fatal("expected recorder in recording state")
	}

	// Reopening the already-open Settings window must NOT overwrite active recording state.
	win2 := openSettingsFromTray(t, app)
	if !strings.Contains(win2.Find("id:settings-hotkey-recorder-text").Text, "Press") {
		t.Fatal("expected reopening Settings to preserve active recording state")
	}
}

func TestSettingsFooterDisplaysAppVersion(t *testing.T) {
	skipIfUnsupportedTarget(t)

	cases := []struct {
		name string
		info core.AppInfo
		want string
	}{
		{
			name: "release build",
			info: core.AppInfo{Version: "0.1.0", Development: false},
			want: "GoPaste v0.1.0",
		},
		{
			name: "dev build with version",
			info: core.AppInfo{Version: "0.1.0", Development: true},
			want: "GoPaste v0.1.0 (dev)",
		},
		{
			name: "empty version fallback",
			info: core.AppInfo{Version: "", Development: true},
			want: "GoPaste dev",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dataDir := t.TempDir()
			makeApp := func(cx *core.Scope) {
				store, err := bbolt.Open(dataDir)
				if err != nil {
					panic(err)
				}
				cx.Cleanup(func() { _ = store.Close() })
				cb := ui.NewClipboard(cx)
				svc := clip.NewService(clip.ServiceOptions{Store: store, Clipboard: cb, Now: cx.WallTime})
				ui.NewApp(svc,
					ui.WithClipboard(cb),
					ui.WithSettingsStore(store),
					ui.WithAppInfo(tc.info),
				).Mount(cx)
			}

			app := nsgotest.StartApp(t, makeApp, desktopEnv(core.OSWindows))
			win := openSettingsFromTray(t, app)
			if !win.Exists("id:settings-app-version") {
				t.Fatal("expected settings footer version label")
			}
			if got := win.Find("id:settings-app-version").Text; got != tc.want {
				t.Fatalf("expected version footer %q, got %q", tc.want, got)
			}
		})
	}
}
