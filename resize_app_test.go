package main

import (
	"context"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"gopaste/internal/domain/clip"
	"gopaste/internal/storage/bbolt"
	"gopaste/internal/ui"
)

func seedSettings(t *testing.T, dataDir string, s clip.Settings) {
	t.Helper()
	store, err := bbolt.Open(dataDir)
	if err != nil {
		t.Fatalf("bbolt.Open: %v", err)
	}
	defer func() { _ = store.Close() }()
	if err := store.SaveSettings(context.Background(), s); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
}

func readSettings(t *testing.T, dataDir string) (clip.Settings, bool) {
	t.Helper()
	store, err := bbolt.Open(dataDir)
	if err != nil {
		t.Fatalf("bbolt.Open: %v", err)
	}
	defer func() { _ = store.Close() }()
	s, found, err := store.LoadSettings(context.Background())
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	return s, found
}

func TestMainPanelStaysOpenPanelWithEightResizeHandles(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	app := nsgotest.StartApp(t, appWithDataDir(dataDir), desktopEnv(core.OSWindows))

	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")

	cfg := panel.Config()
	if cfg.Kind != nsgotest.SurfacePanel {
		t.Fatalf("main panel Kind = %v, want %v (must stay OpenPanel)", cfg.Kind, nsgotest.SurfacePanel)
	}
	if cfg.Width != ui.DefaultMainPanelWidth || cfg.Height != ui.DefaultMainPanelHeight {
		t.Fatalf("default main panel size = %vx%v, want %vx%v", cfg.Width, cfg.Height, ui.DefaultMainPanelWidth, ui.DefaultMainPanelHeight)
	}

	for _, id := range []string{
		"resize-handle-n",
		"resize-handle-s",
		"resize-handle-e",
		"resize-handle-w",
		"resize-handle-ne",
		"resize-handle-nw",
		"resize-handle-se",
		"resize-handle-sw",
	} {
		if !panel.Exists("id:" + id) {
			t.Fatalf("missing resize handle %q", id)
		}
	}

	if panel.Exists("id:restore-size-btn") {
		t.Fatal("restore-size-btn must be hidden when panel is at default size")
	}
}

func TestMainPanelResizePersistsAndRestores(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	initial := clip.DefaultSettings("alt+v")
	initial.SetEncryptionEnabled(false)
	seedSettings(t, dataDir, initial)

	t.Run("resize via SE handle shows restore button left of always-on-top and persists", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithDataDir(dataDir), desktopEnv(core.OSWindows))
		app.HotKey("alt+v")
		panel := app.Surface("id:main-panel")

		if panel.Exists("id:restore-size-btn") {
			t.Fatal("restore-size-btn should be hidden initially")
		}

		// Drag SE corner outward by (+160, +120).
		panel.Pan("id:resize-handle-se", core.Point{X: 0, Y: 0}, core.Point{X: 160, Y: 120})
		app.Settle()

		req, ok := lastWindowRequestOf(panel.Window(), nsgotest.WindowSetFrame)
		if !ok {
			t.Fatalf("expected WindowSetFrame request after pan, got %+v", panel.Window())
		}
		if req.Frame.Width != 940 || req.Frame.Height != 640 {
			t.Fatalf("resized frame = %vx%v, want 940x640", req.Frame.Width, req.Frame.Height)
		}

		if !panel.Exists("id:restore-size-btn") {
			t.Fatal("expected restore-size-btn to appear after resizing")
		}
		restoreView := panel.Find("id:restore-size-btn")
		aotView := panel.Find("id:always-on-top-btn")
		if restoreView.Frame.Origin.X >= aotView.Frame.Origin.X {
			t.Fatalf("expected restore-size-btn (x=%v) to the left of always-on-top-btn (x=%v)", restoreView.Frame.Origin.X, aotView.Frame.Origin.X)
		}
	})

	saved, found := readSettings(t, dataDir)
	if !found {
		t.Fatal("expected persisted settings after resize")
	}
	if saved.PanelWidth != 940 || saved.PanelHeight != 640 {
		t.Fatalf("persisted panel size = %vx%v, want 940x640", saved.PanelWidth, saved.PanelHeight)
	}
	if saved.IsEncryptionEnabled() {
		t.Fatal("resizing panel must preserve EncryptionEnabled=false")
	}

	t.Run("restart applies remembered size and restore button resets to default", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithDataDir(dataDir), desktopEnv(core.OSWindows))
		app.HotKey("alt+v")
		panel := app.Surface("id:main-panel")
		cfg := panel.Config()
		if cfg.Width != 940 || cfg.Height != 640 {
			t.Fatalf("restarted panel size = %vx%v, want 940x640", cfg.Width, cfg.Height)
		}
		if !panel.Exists("id:restore-size-btn") {
			t.Fatal("expected restore-size-btn visible after restart with custom size")
		}

		// Click Restore Size to reset to default, clear persistence, and hide the button.
		panel.Press("id:restore-size-btn")
		app.Settle()

		req, ok := lastWindowRequestOf(panel.Window(), nsgotest.WindowSetFrame)
		if !ok {
			t.Fatalf("expected WindowSetFrame request after clicking restore-size-btn, got %+v", panel.Window())
		}
		if req.Frame.Width != ui.DefaultMainPanelWidth || req.Frame.Height != ui.DefaultMainPanelHeight {
			t.Fatalf("restored frame = %vx%v, want %vx%v", req.Frame.Width, req.Frame.Height, ui.DefaultMainPanelWidth, ui.DefaultMainPanelHeight)
		}
		if panel.Exists("id:restore-size-btn") {
			t.Fatal("expected restore-size-btn to hide after restoring default size")
		}
	})

	cleared, found := readSettings(t, dataDir)
	if !found {
		t.Fatal("expected settings to still exist after restore")
	}
	if cleared.PanelWidth != 0 || cleared.PanelHeight != 0 {
		t.Fatalf("expected cleared panel size 0x0, got %vx%v", cleared.PanelWidth, cleared.PanelHeight)
	}
	if cleared.IsEncryptionEnabled() {
		t.Fatal("restoring panel size must preserve EncryptionEnabled=false")
	}

	t.Run("restart after restore opens at default size with button hidden", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithDataDir(dataDir), desktopEnv(core.OSWindows))
		app.HotKey("alt+v")
		panel := app.Surface("id:main-panel")
		cfg := panel.Config()
		if cfg.Width != ui.DefaultMainPanelWidth || cfg.Height != ui.DefaultMainPanelHeight {
			t.Fatalf("restarted panel size after restore = %vx%v, want %vx%v", cfg.Width, cfg.Height, ui.DefaultMainPanelWidth, ui.DefaultMainPanelHeight)
		}
		if panel.Exists("id:restore-size-btn") {
			t.Fatal("restore-size-btn should stay hidden after restart following restore")
		}
	})
}

func TestMainPanelResizeClampsAndHandlesEdges(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	t.Run("clamps min and max and clears persistence when resized back to default", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithDataDir(dataDir), desktopEnv(core.OSWindows))
		app.HotKey("alt+v")
		panel := app.Surface("id:main-panel")

		// Shrink far past minimum via SE handle.
		panel.Pan("id:resize-handle-se", core.Point{X: -1000, Y: -1000})
		app.Settle()
		req, _ := lastWindowRequestOf(panel.Window(), nsgotest.WindowSetFrame)
		if req.Frame.Width != ui.MinMainPanelWidth || req.Frame.Height != ui.MinMainPanelHeight {
			t.Fatalf("min clamp = %vx%v, want %vx%v", req.Frame.Width, req.Frame.Height, ui.MinMainPanelWidth, ui.MinMainPanelHeight)
		}

		// Grow far past maximum via NW handle.
		panel.Pan("id:resize-handle-nw", core.Point{X: -2000, Y: -2000})
		app.Settle()
		req, _ = lastWindowRequestOf(panel.Window(), nsgotest.WindowSetFrame)
		if req.Frame.Width != ui.MaxMainPanelWidth || req.Frame.Height != ui.MaxMainPanelHeight {
			t.Fatalf("max clamp = %vx%v, want %vx%v", req.Frame.Width, req.Frame.Height, ui.MaxMainPanelWidth, ui.MaxMainPanelHeight)
		}

		// Restore to default, then drag E edge (width only).
		panel.Press("id:restore-size-btn")
		app.Settle()
		panel.Pan("id:resize-handle-e", core.Point{X: 100, Y: 50})
		app.Settle()
		req, _ = lastWindowRequestOf(panel.Window(), nsgotest.WindowSetFrame)
		if req.Frame.Width != ui.DefaultMainPanelWidth+100 || req.Frame.Height != ui.DefaultMainPanelHeight {
			t.Fatalf("E edge resize = %vx%v, want %vx%v", req.Frame.Width, req.Frame.Height, ui.DefaultMainPanelWidth+100, ui.DefaultMainPanelHeight)
		}

		// Resize back to default width hides restore button and clears persisted size.
		panel.Pan("id:resize-handle-e", core.Point{X: -100, Y: 0})
		app.Settle()
		if panel.Exists("id:restore-size-btn") {
			t.Fatal("expected restore-size-btn to hide when dragged back to default size")
		}
	})

	saved, found := readSettings(t, dataDir)
	if found && (saved.PanelWidth != 0 || saved.PanelHeight != 0) {
		t.Fatalf("expected persisted panel size cleared to 0x0, got %vx%v", saved.PanelWidth, saved.PanelHeight)
	}
}
