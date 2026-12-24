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
	if !win.Exists("id:settings-hotkey-input") {
		t.Fatal("expected settings window to render hotkey input")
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

		// Attempt to rebind to a taken shortcut.
		win := openSettingsFromTray(t, app)
		replaceField(win, "id:settings-hotkey-input", "alt+x")
		win.Press("id:settings-hotkey-apply")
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

		// Rebind to a free shortcut.
		replaceField(win, "id:settings-hotkey-input", "Ctrl+Shift+K")
		win.Press("id:settings-hotkey-apply")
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

	t.Run("update immediately prunes and rejects invalid input", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithDataDir(dataDir), desktopEnv(core.OSWindows))

		for _, txt := range []string{"clip-1", "clip-2", "clip-3", "clip-4", "clip-5"} {
			simulateCopy(app, txt)
			app.Advance(time.Second)
		}

		win := openSettingsFromTray(t, app)

		// Invalid input should show an error and not alter history.
		replaceField(win, "id:settings-max-items", "0")
		replaceField(win, "id:settings-max-days", "7")
		win.Press("id:settings-retention-save")
		app.Settle()
		if !win.Exists("id:settings-retention-error") {
			t.Fatal("expected error for non-positive max items")
		}

		app.HotKey("alt+v")
		panel := app.Surface("id:main-panel")
		if !panel.Exists("id:clip-row-4") {
			t.Fatal("expected all 5 clips preserved after invalid retention save")
		}

		// Valid retention save prunes immediately.
		replaceField(win, "id:settings-max-items", "2")
		replaceField(win, "id:settings-max-days", "7")
		win.Press("id:settings-retention-save")
		app.Settle()

		if win.Exists("id:settings-retention-error") {
			t.Fatalf("unexpected retention error: %q", win.Find("id:settings-retention-error").Text)
		}
		if !panel.Exists("id:clip-row-0 >> text:clip-5") {
			t.Fatal("expected clip-5 at clip-row-0 after prune")
		}
		if !panel.Exists("id:clip-row-1 >> text:clip-4") {
			t.Fatal("expected clip-4 at clip-row-1 after prune")
		}
		if panel.Exists("id:clip-row-2") {
			t.Fatal("expected clip-row-2 pruned immediately after saving MaxItems=2")
		}
	})

	t.Run("retention limit persists across restart", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithDataDir(dataDir), desktopEnv(core.OSWindows))

		// Advance the fresh test clock past timestamps written by the prior subtest.
		app.Advance(10 * time.Second)
		simulateCopy(app, "clip-6")
		app.HotKey("alt+v")
		panel := app.Surface("id:main-panel")

		if !panel.Exists("id:clip-row-0 >> text:clip-6") {
			t.Fatal("expected clip-6 at clip-row-0")
		}
		if !panel.Exists("id:clip-row-1 >> text:clip-5") {
			t.Fatal("expected clip-5 at clip-row-1")
		}
		if panel.Exists("id:clip-row-2") {
			t.Fatal("expected persisted MaxItems=2 enforced after restart")
		}

		win := openSettingsFromTray(t, app)
		if got := win.Find("id:settings-max-items").Text; got != "2" {
			t.Fatalf("restored settings-max-items = %q, want 2", got)
		}
		if got := win.Find("id:settings-max-days").Text; got != "7" {
			t.Fatalf("restored settings-max-days = %q, want 7", got)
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
	replaceField(win, "id:settings-hotkey-input", "ctrl+shift+p")
	replaceField(win, "id:settings-max-items", "77")

	// Reopening the already-open Settings window must NOT overwrite unsaved drafts.
	win2 := openSettingsFromTray(t, app)
	if got := win2.Find("id:settings-hotkey-input").Text; got != "ctrl+shift+p" {
		t.Fatalf("hotkey draft overwritten on reopen: got %q, want ctrl+shift+p", got)
	}
	if got := win2.Find("id:settings-max-items").Text; got != "77" {
		t.Fatalf("max-items draft overwritten on reopen: got %q, want 77", got)
	}
}
