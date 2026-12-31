package main

import (
	"context"
	"errors"
	"math"
	"os"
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
	maxStorage := win.Find("id:settings-max-storage")
	for name, v := range map[string]*nsgotest.View{
		"settings-hotkey-recorder": recorder,
		"settings-max-storage":     maxStorage,
	} {
		if v == nil {
			t.Fatalf("%s not found", name)
		}
		if math.Abs(float64(v.Bounds().Size.Width)-160) > 0.5 {
			t.Fatalf("%s width = %v, want 160", name, v.Bounds().Size.Width)
		}
	}
	recRight := recorder.Bounds().Origin.X + recorder.Bounds().Size.Width
	if diff := math.Abs(float64(recRight - (maxStorage.Bounds().Origin.X + maxStorage.Bounds().Size.Width))); diff > 0.5 {
		t.Fatalf("recorder and max-storage right edges differ by %v", diff)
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

func writeFakeMediaFile(t *testing.T, dataDir, hash string, size int64) string {
	t.Helper()
	mediaDir := filepath.Join(dataDir, "media")
	if err := os.MkdirAll(mediaDir, 0o755); err != nil {
		t.Fatalf("mkdir media: %v", err)
	}
	path := filepath.Join(mediaDir, hash+".png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create media file: %v", err)
	}
	if err := f.Truncate(size); err != nil {
		_ = f.Close()
		t.Fatalf("truncate media file: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close media file: %v", err)
	}
	return path
}

func TestSettingsStorageCapEvictsPinnedWarningAndPersists(t *testing.T) {
	skipIfUnsupportedTarget(t)

	now := time.Now().UTC()
	keepHash := clip.ComputeHash(clip.KindText, []byte("keep-small"))
	persistDir := t.TempDir()
	bigHash2 := clip.ComputeHash(clip.KindImage, []byte("big-unpinned-2"))
	bigPath2 := writeFakeMediaFile(t, persistDir, bigHash2, 52<<20)
	seedPersist := []clip.Clip{
		{
			ID:        "old-big",
			Kind:      clip.KindImage,
			Hash:      bigHash2,
			MediaPath: bigPath2,
			CreatedAt: now.Add(-time.Hour),
			UpdatedAt: now.Add(-time.Hour),
		},
		{
			ID:        "keep-small",
			Kind:      clip.KindText,
			Hash:      keepHash,
			Text:      "keep-small",
			CreatedAt: now,
			UpdatedAt: now,
		},
	}
	makePersistApp := func(cx *core.Scope) {
		store, err := bbolt.Open(persistDir)
		if err != nil {
			panic(err)
		}
		cx.Cleanup(func() { _ = store.Close() })
		cb := ui.NewClipboard(cx)
		svc := clip.NewService(clip.ServiceOptions{Store: store, Clipboard: cb, Now: cx.WallTime})
		ui.NewApp(svc,
			ui.WithDataDir(persistDir),
			ui.WithClipboard(cb),
			ui.WithDragExportDir(filepath.Join(persistDir, "drag-export")),
			ui.WithSettingsStore(store),
		).Mount(cx)
	}

	t.Run("select 50 MB evicts oldest unpinned and updates usage", func(t *testing.T) {
		// Seed records first.
		st, err := bbolt.Open(persistDir)
		if err != nil {
			t.Fatalf("bbolt.Open: %v", err)
		}
		for _, c := range seedPersist {
			if err := st.Save(context.Background(), c); err != nil {
				t.Fatalf("Save(%s): %v", c.ID, err)
			}
		}
		_ = st.Close()

		app := nsgotest.StartApp(t, makePersistApp, desktopEnv(core.OSWindows))
		win := openSettingsFromTray(t, app)
		if !win.Exists("id:settings-max-storage >> text:200 MB") {
			t.Fatal("expected default settings-max-storage showing 200 MB")
		}
		if !win.Exists("id:settings-storage-cap-row >> text:200.0 MB") {
			t.Fatal("expected usage detail showing / 200.0 MB")
		}
		if win.Exists("id:settings-pinned-exceeds-cap") {
			t.Fatal("expected no pinned-exceeds-cap warning initially")
		}

		win.Press("id:settings-max-storage")
		win.Press("id:max-storage-50mb")
		app.Settle()

		if win.Exists("id:settings-retention-error") {
			t.Fatalf("unexpected retention error: %q", win.Find("id:settings-retention-error").Text)
		}
		if _, err := os.Stat(bigPath2); !os.IsNotExist(err) {
			t.Fatalf("expected evicted big media file removed, err=%v", err)
		}
		app.HotKey("alt+v")
		panel := app.Surface("id:main-panel")
		if got := panel.Find("id:clip-count").Text; got != "1 clip" {
			t.Fatalf("expected 1 clip remaining after 50 MB cap eviction, got %q", got)
		}
		if !win.Exists("id:settings-storage-cap-row >> text:50.0 MB") {
			t.Fatal("expected usage detail showing / 50.0 MB")
		}
	})

	t.Run("cap persists across restart and unlimited omits cap denominator", func(t *testing.T) {
		app := nsgotest.StartApp(t, makePersistApp, desktopEnv(core.OSWindows))
		win := openSettingsFromTray(t, app)
		if !win.Exists("id:settings-max-storage >> text:50 MB") {
			t.Fatal("expected restored settings-max-storage showing 50 MB")
		}

		win.Press("id:settings-max-storage")
		win.Press("id:max-storage-0")
		app.Settle()
		if win.Exists("id:settings-retention-error") {
			t.Fatalf("expected no error for Unlimited storage cap, got %q", win.Find("id:settings-retention-error").Text)
		}
		if !win.Exists("id:settings-max-storage >> text:Unlimited") {
			t.Fatal("expected settings-max-storage showing Unlimited")
		}
		if win.Exists("id:settings-storage-cap-row >> text:/") {
			t.Fatal("expected Unlimited usage detail to omit '/ cap' denominator")
		}
	})

	t.Run("pinned clips alone exceeding cap are kept with inline notice", func(t *testing.T) {
		pinDir := t.TempDir()
		pinHash := clip.ComputeHash(clip.KindImage, []byte("pinned-huge"))
		pinPath := writeFakeMediaFile(t, pinDir, pinHash, 52<<20)
		st, err := bbolt.Open(pinDir)
		if err != nil {
			t.Fatalf("bbolt.Open: %v", err)
		}
		if err := st.Save(context.Background(), clip.Clip{
			ID:        "pinned-huge",
			Kind:      clip.KindImage,
			Hash:      pinHash,
			MediaPath: pinPath,
			Pinned:    true,
			CreatedAt: now,
			UpdatedAt: now,
		}); err != nil {
			t.Fatalf("Save pinned-huge: %v", err)
		}
		_ = st.Close()

		app := nsgotest.StartApp(t, func(cx *core.Scope) {
			store, err := bbolt.Open(pinDir)
			if err != nil {
				panic(err)
			}
			cx.Cleanup(func() { _ = store.Close() })
			cb := ui.NewClipboard(cx)
			svc := clip.NewService(clip.ServiceOptions{Store: store, Clipboard: cb, Now: cx.WallTime})
			ui.NewApp(svc,
				ui.WithDataDir(pinDir),
				ui.WithClipboard(cb),
				ui.WithDragExportDir(filepath.Join(pinDir, "drag-export")),
				ui.WithSettingsStore(store),
			).Mount(cx)
		}, desktopEnv(core.OSWindows))

		win := openSettingsFromTray(t, app)
		win.Press("id:settings-max-storage")
		win.Press("id:max-storage-50mb")
		app.Settle()

		if _, err := os.Stat(pinPath); err != nil {
			t.Fatalf("expected pinned media kept when exceeding cap: %v", err)
		}
		if !win.Exists("id:settings-pinned-exceeds-cap") {
			t.Fatal("expected inline notice settings-pinned-exceeds-cap when pinned clips alone exceed cap")
		}
		// Raising to Unlimited clears the notice.
		win.Press("id:settings-max-storage")
		win.Press("id:max-storage-0")
		app.Settle()
		if win.Exists("id:settings-pinned-exceeds-cap") {
			t.Fatal("expected settings-pinned-exceeds-cap hidden when Unlimited selected")
		}
	})
}

func TestSettingsGradedDeleteAndPinnedWarning(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	seeds := []clip.Clip{
		{ID: "pin-1h", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("pin-1h")), Text: "pin-1h", Pinned: true, CreatedAt: now.Add(-15 * time.Minute), UpdatedAt: now.Add(-15 * time.Minute)},
		{ID: "pin-40d", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("pin-40d")), Text: "pin-40d", Pinned: true, CreatedAt: now.Add(-40 * 24 * time.Hour), UpdatedAt: now.Add(-40 * 24 * time.Hour)},
		{ID: "u-30m", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("u-30m")), Text: "u-30m", CreatedAt: now.Add(-30 * time.Minute), UpdatedAt: now.Add(-30 * time.Minute)},
		{ID: "u-12h", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("u-12h")), Text: "u-12h", CreatedAt: now.Add(-12 * time.Hour), UpdatedAt: now.Add(-12 * time.Hour)},
		{ID: "u-3d", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("u-3d")), Text: "u-3d", CreatedAt: now.Add(-3 * 24 * time.Hour), UpdatedAt: now.Add(-3 * 24 * time.Hour)},
		{ID: "u-15d", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("u-15d")), Text: "u-15d", CreatedAt: now.Add(-15 * 24 * time.Hour), UpdatedAt: now.Add(-15 * 24 * time.Hour)},
		{ID: "u-35d", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("u-35d")), Text: "u-35d", CreatedAt: now.Add(-35 * 24 * time.Hour), UpdatedAt: now.Add(-35 * 24 * time.Hour)},
	}

	app := nsgotest.StartApp(t, appWithSeededStore(t, dataDir, seeds), desktopEnv(core.OSWindows), nsgotest.WallTime(now))
	win := openSettingsFromTray(t, app)
	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")

	// Last 1 hour -> count 1, keeps pinned.
	win.Press("id:settings-delete-menu-btn")
	win.Press("id:delete-range-1h")
	app.Settle()
	if !win.Exists("id:settings-delete-confirm-dialog >> text:1 Clips") || !win.Exists("id:settings-delete-confirm-dialog >> text:kept") {
		t.Fatal("expected Last 1 hour dialog to show count 1 and state Pinned Clips are kept")
	}
	win.Press("id:delete-confirm-btn")
	app.Settle()
	if got := panel.Find("id:clip-count").Text; got != "6 clips" {
		t.Fatalf("after Last 1 hour delete clip-count = %q, want 6 clips", got)
	}

	// Last 24 hours -> count 1 (u-12h).
	win.Press("id:settings-delete-menu-btn")
	win.Press("id:delete-range-1d")
	win.Press("id:delete-confirm-btn")
	app.Settle()
	if got := panel.Find("id:clip-count").Text; got != "5 clips" {
		t.Fatalf("after Last 24 hours delete clip-count = %q, want 5 clips", got)
	}

	// Last 7 days -> count 1 (u-3d).
	win.Press("id:settings-delete-menu-btn")
	win.Press("id:delete-range-7d")
	win.Press("id:delete-confirm-btn")
	app.Settle()
	if got := panel.Find("id:clip-count").Text; got != "4 clips" {
		t.Fatalf("after Last 7 days delete clip-count = %q, want 4 clips", got)
	}

	// Older than 30 days -> count 1 (u-35d), keeps pin-40d.
	win.Press("id:settings-delete-menu-btn")
	win.Press("id:delete-range-30d")
	win.Press("id:delete-confirm-btn")
	app.Settle()
	if got := panel.Find("id:clip-count").Text; got != "3 clips" {
		t.Fatalf("after Older than 30 days delete clip-count = %q, want 3 clips", got)
	}

	// All -> count 3, warns Pinned Clips are included, deletes everything.
	win.Press("id:settings-delete-menu-btn")
	win.Press("id:delete-range-all")
	app.Settle()
	if !win.Exists("id:settings-delete-confirm-dialog >> text:all 3 Clips") || !win.Exists("id:settings-delete-confirm-dialog >> text:including Pinned") {
		t.Fatal("expected All dialog to show count 3 and warn Pinned Clips are included")
	}
	win.Press("id:delete-confirm-btn")
	app.Settle()
	if got := panel.Find("id:clip-count").Text; got != "0 clips" {
		t.Fatalf("after All delete clip-count = %q, want 0 clips", got)
	}
}

func TestSettingsDirectoryRowsAndOpenAction(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	missingDragDir := filepath.Join(t.TempDir(), "not-yet-created-drag")
	var opened []string

	app := nsgotest.StartApp(t, func(cx *core.Scope) {
		store, err := bbolt.Open(dataDir)
		if err != nil {
			panic(err)
		}
		cx.Cleanup(func() { _ = store.Close() })
		cb := ui.NewClipboard(cx)
		svc := clip.NewService(clip.ServiceOptions{Store: store, Clipboard: cb, Now: cx.WallTime})
		ui.NewApp(svc,
			ui.WithDataDir(dataDir),
			ui.WithClipboard(cb),
			ui.WithDragExportDir(missingDragDir),
			ui.WithSettingsStore(store),
			ui.WithOpenDirFunc(func(_ *core.Scope, path string) {
				opened = append(opened, path)
			}),
		).Mount(cx)
	}, desktopEnv(core.OSWindows))

	win := openSettingsFromTray(t, app)
	for _, id := range []string{
		"data-dir-clip-path",
		"data-dir-appicons-path",
		"data-dir-dragexport-path",
		"data-dir-clip-open",
		"data-dir-appicons-open",
		"data-dir-dragexport-open",
	} {
		if !win.Exists("id:" + id) {
			t.Fatalf("expected %s to exist in Data section", id)
		}
	}

	if got := win.Find("id:data-dir-clip-path").Text; got != dataDir {
		t.Fatalf("data-dir-clip-path = %q, want %q", got, dataDir)
	}
	if got := win.Find("id:data-dir-dragexport-path").Text; got != missingDragDir {
		t.Fatalf("data-dir-dragexport-path = %q, want %q", got, missingDragDir)
	}

	// Clip data dir exists -> Open enabled and calls openDirFn with exact path.
	if win.Find("id:data-dir-clip-open").Props.Disabled {
		t.Fatal("expected data-dir-clip-open enabled for existing dataDir")
	}
	win.Press("id:data-dir-clip-open")
	app.Settle()
	if len(opened) != 1 || opened[0] != dataDir {
		t.Fatalf("opened dirs = %v, want [%q]", opened, dataDir)
	}

	// Missing drag-export dir -> shows Not created yet and disables Open button.
	if !win.Find("id:data-dir-dragexport-open").Props.Disabled {
		t.Fatal("expected data-dir-dragexport-open disabled when directory does not exist")
	}
	if !win.Exists("id:data-dir-dragexport-row >> text:Not created yet") {
		t.Fatal("expected data-dir-dragexport-row to show 'Not created yet'")
	}
	// Missing appicons cache dir -> disables Open button.
	if !win.Find("id:data-dir-appicons-open").Props.Disabled {
		t.Fatal("expected data-dir-appicons-open disabled when directory does not exist")
	}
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
			ui.WithDataDir(dataDir),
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
					ui.WithDataDir(dataDir),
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

		findExactText := func(want string) *nsgotest.View {
			for _, v := range win.Query("text:" + want) {
				if v.Text == want {
					return v
				}
			}
			return nil
		}
		heading := findExactText("Settings")
		shortcutTitle := findExactText("Global Shortcut")
		rowLabel := findExactText("Toggle visibility")
		if heading == nil || shortcutTitle == nil || rowLabel == nil {
			t.Fatal("expected Settings heading, Global Shortcut title, and Toggle visibility row label")
		}
		if !approxEqual(float64(heading.Bounds().Origin.X), float64(rowLabel.Bounds().Origin.X), 0.5) {
			t.Fatalf("expected heading X (%v) aligned with row label X (%v)", heading.Bounds().Origin.X, rowLabel.Bounds().Origin.X)
		}
		if shortcutTitle.Bounds().Origin.X >= rowLabel.Bounds().Origin.X {
			// FormSection title uses Text.Style.Padding directly (frame starts at outer padding 16; glyphs at 28).
			t.Fatalf("unexpected FormSection title frame X (%v) >= row label X (%v)", shortcutTitle.Bounds().Origin.X, rowLabel.Bounds().Origin.X)
		}

		// Standalone Retention section must be gone (consolidated into Data).
		if win.Exists("text:Retention") {
			t.Fatal("expected standalone Retention section removed")
		}

		// Verify vertical spacing (20pt) between consecutive FormSections including GitHub Sync.
		sectionTitles := []string{"Global Shortcut", "Interaction", "System", "GitHub Sync", "Data"}
		for i := 0; i < len(sectionTitles)-1; i++ {
			curView := findExactText(sectionTitles[i])
			nextView := findExactText(sectionTitles[i+1])
			if curView == nil || nextView == nil {
				t.Fatalf("expected section title views for %q and %q", sectionTitles[i], sectionTitles[i+1])
			}
			cur := curView.Parent
			next := nextView.Parent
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
			ui.NewApp(svc, ui.WithDataDir(dataDir), ui.WithClipboard(cb), ui.WithDragExportDir(filepath.Join(dataDir, "drag-export")), ui.WithSettingsStore(wrapped)).Mount(cx)
		}

		app := nsgotest.StartApp(t, makeApp, desktopEnv(core.OSWindows))
		win := openSettingsFromTray(t, app)
		win.Press("id:settings-max-storage")
		win.Press("id:max-storage-50mb")
		app.Settle()

		retErr := win.Find("id:settings-retention-error")
		if retErr == nil {
			t.Fatal("expected settings-retention-error when saving fails")
		}
		rowLabel := win.Find("text:Storage limit")
		if rowLabel == nil {
			t.Fatal("expected Storage limit row label")
		}
		if !approxEqual(float64(retErr.Bounds().Origin.X), float64(rowLabel.Bounds().Origin.X), 0.5) {
			t.Fatalf("expected retention error X (%v) aligned with row label X (%v)", retErr.Bounds().Origin.X, rowLabel.Bounds().Origin.X)
		}
	})
}
