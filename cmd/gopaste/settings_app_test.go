package main

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"gopaste/internal/domain/clip"
	"gopaste/internal/storage/bbolt"
	"gopaste/internal/ui"
)

type failingSettingsStore struct {
	*bbolt.Store
	failSave bool
}

func (s *failingSettingsStore) SaveSettings(ctx context.Context, cfg clip.Settings) error {
	if s.failSave {
		return errors.New("disk full")
	}
	return s.Store.SaveSettings(ctx, cfg)
}

func approxEqual(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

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

func TestSettingsInputControlsShareOneWidth(t *testing.T) {
	skipIfUnsupportedTarget(t)

	app := nsgotest.StartApp(t, appWithDataDir(t.TempDir()), desktopEnv(core.OSWindows))
	win := openSettingsFromTray(t, app)

	recorder := win.Find("id:settings-hotkey-recorder")
	maxItems := win.Find("id:settings-max-items")
	maxDays := win.Find("id:settings-max-days")
	for name, v := range map[string]*nsgotest.View{
		"settings-hotkey-recorder": recorder,
		"settings-max-items":       maxItems,
		"settings-max-days":        maxDays,
	} {
		if v == nil {
			t.Fatalf("%s not found", name)
		}
		if math.Abs(float64(v.Bounds().Size.Width)-160) > 0.5 {
			t.Fatalf("%s width = %v, want 160", name, v.Bounds().Size.Width)
		}
	}
	recRight := recorder.Bounds().Origin.X + recorder.Bounds().Size.Width
	if diff := math.Abs(float64(recRight - (maxItems.Bounds().Origin.X + maxItems.Bounds().Size.Width))); diff > 0.5 {
		t.Fatalf("recorder and max-items right edges differ by %v", diff)
	}
	if diff := math.Abs(float64(recRight - (maxDays.Bounds().Origin.X + maxDays.Bounds().Size.Width))); diff > 0.5 {
		t.Fatalf("recorder and max-days right edges differ by %v", diff)
	}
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
		if win.Exists("id:settings-hotkey-reset") {
			t.Fatal("expected reset button hidden while active hotkey equals platform default")
		}
		win.Press("id:settings-hotkey-recorder")
		win.Key("alt+x")
		app.Settle()

		if !win.Exists("id:settings-hotkey-error") {
			t.Fatal("expected conflict error message when binding taken hotkey")
		}
		if errText := win.Find("id:settings-hotkey-error").Text; !strings.Contains(strings.ToLower(errText), "in use") && !strings.Contains(strings.ToLower(errText), "alt+x") {
			t.Fatalf("unexpected conflict error text: %q", errText)
		}
		if win.Exists("id:settings-hotkey-status") {
			t.Fatalf("expected no hotkey success status line, got %q", win.Find("id:settings-hotkey-status").Text)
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
		if win.Exists("id:settings-hotkey-status") {
			t.Fatalf("expected no transient hotkey status line after rebind, got %q", win.Find("id:settings-hotkey-status").Text)
		}
		if win.Exists("text:Updated to") {
			t.Fatal("expected no 'Updated to' success message after hotkey rebind")
		}
		if !win.Exists("id:settings-hotkey-reset") {
			t.Fatal("expected reset icon button visible when hotkey differs from platform default")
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
		if !win.Exists("id:settings-hotkey-reset") {
			t.Fatal("expected reset icon button visible for persisted custom hotkey")
		}
		win.Press("id:settings-hotkey-reset")
		app.Settle()

		if win.Exists("id:settings-hotkey-reset") {
			t.Fatal("expected reset icon button hidden after resetting to default hotkey")
		}
		if win.Exists("id:settings-hotkey-status") {
			t.Fatalf("expected no transient hotkey status line after reset, got %q", win.Find("id:settings-hotkey-status").Text)
		}
		if win.Exists("text:Updated to") {
			t.Fatal("expected no 'Updated to' success message after reset")
		}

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
		if win.Exists("id:settings-retention-status") {
			t.Fatalf("expected no transient retention status line, got %q", win.Find("id:settings-retention-status").Text)
		}
		if win.Exists("text:Saved.") {
			t.Fatal("expected no 'Saved.' success message after retention update")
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
		if win.Exists("id:settings-retention-status") {
			t.Fatalf("expected no transient retention status line for Unlimited, got %q", win.Find("id:settings-retention-status").Text)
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
			ui.WithDragExportDir(filepath.Join(dataDir, "drag-export")),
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
					ui.WithDragExportDir(filepath.Join(dataDir, "drag-export")),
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

func TestSettingsAlignmentResetButtonFeedbackAndSpacing(t *testing.T) {
	skipIfUnsupportedTarget(t)

	t.Run("heading, reset icon button placement/visibility, and section gaps with GitHub Sync", func(t *testing.T) {
		gh := newTestGitHubServer(t, "octocat", "gopaste-sync")
		dataDir := t.TempDir()
		app := nsgotest.StartApp(t, makeSyncTestApp(dataDir, gh, nil), desktopEnv(core.OSWindows), nsgotest.HotKeyTaken("alt+x"))

		win := openSettingsFromTray(t, app)
		app.Settle()

		heading := win.Find("text:Settings")
		shortcutTitle := win.Find("text:Global Shortcut")
		rowLabel := win.Find("text:Toggle shortcut")
		if heading == nil || shortcutTitle == nil || rowLabel == nil {
			t.Fatal("expected Settings heading, Global Shortcut title, and Toggle shortcut row label")
		}
		if !approxEqual(float64(heading.Bounds().Origin.X), float64(rowLabel.Bounds().Origin.X), 0.5) {
			t.Fatalf("expected heading X (%v) aligned with row label X (%v)", heading.Bounds().Origin.X, rowLabel.Bounds().Origin.X)
		}
		if shortcutTitle.Bounds().Origin.X >= rowLabel.Bounds().Origin.X {
			// FormSection title uses Text.Style.Padding directly (frame starts at outer padding 16; glyphs at 28).
			t.Fatalf("unexpected FormSection title frame X (%v) >= row label X (%v)", shortcutTitle.Bounds().Origin.X, rowLabel.Bounds().Origin.X)
		}

		// Verify vertical spacing (20pt) between consecutive FormSections including GitHub Sync.
		sectionTitles := []string{"Global Shortcut", "Interaction", "Retention", "System", "GitHub Sync", "Data"}
		for i := 0; i < len(sectionTitles)-1; i++ {
			cur := win.Find("text:" + sectionTitles[i]).Parent
			next := win.Find("text:" + sectionTitles[i+1]).Parent
			if cur == nil || next == nil {
				t.Fatalf("expected section parent views for %q and %q", sectionTitles[i], sectionTitles[i+1])
			}
			curBottom := cur.Bounds().Origin.Y + cur.Bounds().Size.Height
			nextTop := next.Bounds().Origin.Y
			gap := float64(nextTop - curBottom)
			if !approxEqual(gap, 20, 1.0) {
				t.Fatalf("expected 20pt gap between %q and %q, got %v", sectionTitles[i], sectionTitles[i+1], gap)
			}
		}

		// Reset Default is hidden when shortcut equals platform default.
		if win.Exists("id:settings-hotkey-reset") {
			t.Fatal("expected settings-hotkey-reset hidden at default shortcut")
		}

		// Conflict error aligns horizontally with FormSection title and row label.
		win.Press("id:settings-hotkey-recorder")
		win.Key("alt+x")
		app.Settle()
		hkErr := win.Find("id:settings-hotkey-error")
		if hkErr == nil {
			t.Fatal("expected settings-hotkey-error after conflict")
		}
		if !approxEqual(float64(hkErr.Bounds().Origin.X), float64(rowLabel.Bounds().Origin.X), 0.5) {
			t.Fatalf("expected hotkey error X (%v) aligned with row label X (%v)", hkErr.Bounds().Origin.X, rowLabel.Bounds().Origin.X)
		}

		// Customize shortcut -> Reset Default appears as an icon button immediately LEFT of recorder.
		win.Press("id:settings-hotkey-recorder")
		win.Key("ctrl+shift+k")
		app.Settle()

		resetBtn := win.Find("id:settings-hotkey-reset")
		recorder := win.Find("id:settings-hotkey-recorder")
		if resetBtn == nil || recorder == nil {
			t.Fatal("expected settings-hotkey-reset and settings-hotkey-recorder after customizing hotkey")
		}
		if resetBtn.Props.Label != "Reset Default" {
			t.Fatalf("expected reset icon button label/tooltip 'Reset Default', got %q", resetBtn.Props.Label)
		}
		if resetBtn.Text != "" {
			t.Fatalf("expected reset button to be icon-only (empty text), got %q", resetBtn.Text)
		}
		for _, ch := range resetBtn.Children {
			if ch.Text != "" {
				t.Fatalf("expected no text child in reset icon button, found %q", ch.Text)
			}
		}
		rb := resetBtn.Bounds()
		recb := recorder.Bounds()
		if rb.Origin.X+rb.Size.Width > recb.Origin.X {
			t.Fatalf("expected reset button (%+v) strictly left of recorder (%+v)", rb, recb)
		}
		resetMidY := float64(rb.Origin.Y + rb.Size.Height/2)
		recMidY := float64(recb.Origin.Y + recb.Size.Height/2)
		if !approxEqual(resetMidY, recMidY, 1.5) {
			t.Fatalf("expected reset button centered vertically with recorder (%v vs %v)", resetMidY, recMidY)
		}

		// Pressing reset restores default and hides button with no success status line.
		win.Press("id:settings-hotkey-reset")
		app.Settle()
		if win.Exists("id:settings-hotkey-reset") {
			t.Fatal("expected reset icon button hidden after resetting to default")
		}
		if win.Exists("id:settings-hotkey-status") || win.Exists("text:Updated to") {
			t.Fatal("expected no hotkey success status line after resetting")
		}
	})

	t.Run("retention error line aligns with section titles and row labels", func(t *testing.T) {
		dataDir := t.TempDir()
		var wrapped *failingSettingsStore
		makeApp := func(cx *core.Scope) {
			store, err := bbolt.Open(dataDir)
			if err != nil {
				panic(err)
			}
			cx.Cleanup(func() { _ = store.Close() })
			wrapped = &failingSettingsStore{Store: store, failSave: true}
			cb := ui.NewClipboard(cx)
			svc := clip.NewService(clip.ServiceOptions{Store: store, Clipboard: cb, Now: cx.WallTime})
			ui.NewApp(svc, ui.WithClipboard(cb), ui.WithDragExportDir(filepath.Join(dataDir, "drag-export")), ui.WithSettingsStore(wrapped)).Mount(cx)
		}

		app := nsgotest.StartApp(t, makeApp, desktopEnv(core.OSWindows))
		win := openSettingsFromTray(t, app)
		win.Press("id:settings-max-items")
		win.Press("id:max-items-50")
		app.Settle()

		retErr := win.Find("id:settings-retention-error")
		if retErr == nil {
			t.Fatal("expected settings-retention-error when saving fails")
		}
		rowLabel := win.Find("text:Max items")
		if rowLabel == nil {
			t.Fatal("expected Max items row label")
		}
		if !approxEqual(float64(retErr.Bounds().Origin.X), float64(rowLabel.Bounds().Origin.X), 0.5) {
			t.Fatalf("expected retention error X (%v) aligned with row label X (%v)", retErr.Bounds().Origin.X, rowLabel.Bounds().Origin.X)
		}
	})
}
