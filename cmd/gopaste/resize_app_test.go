package main

import (
	"context"
	"math"
	"testing"
	"time"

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
		headerView := panel.Find("id:content-header")
		restoreB := restoreView.Bounds()
		aotB := aotView.Bounds()
		headerB := headerView.Bounds()
		if restoreB.Origin.X >= aotB.Origin.X {
			t.Fatalf("expected restore-size-btn (x=%v) to the left of always-on-top-btn (x=%v)", restoreB.Origin.X, aotB.Origin.X)
		}
		if math.Abs(float64(restoreB.Origin.Y-aotB.Origin.Y)) > 2 {
			t.Fatalf("expected restore-size-btn (y=%v) in footer row with always-on-top-btn (y=%v), not header (y=%v)", restoreB.Origin.Y, aotB.Origin.Y, headerB.Origin.Y)
		}
		if gap := aotB.Origin.X - (restoreB.Origin.X + restoreB.Size.Width); gap > 6 {
			t.Fatalf("expected restore-size-btn immediately left of always-on-top-btn, gap=%vpt", gap)
		}
		if restoreView.Props.Label != "Restore default size and position" {
			t.Fatalf("restore-size-btn label = %q, want %q", restoreView.Props.Label, "Restore default size and position")
		}
		for _, ch := range restoreView.Children {
			if ch.Kind == nsgotest.KindText {
				t.Fatalf("expected restore-size-btn to be an icon button without text child, found %q", ch.Text)
			}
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

func TestMainPanelMoveAlwaysOnTopRestoreAndHideReopen(t *testing.T) {
	skipIfUnsupportedTarget(t)

	baseEnv := func(frame core.WindowFrame) core.Environment {
		return core.Environment{
			OS:          core.OSWindows,
			Idiom:       core.IdiomDesktop,
			Locale:      "en-US",
			Lifecycle:   core.LifecycleActive,
			WindowFrame: frame,
			Displays: []core.DisplayInfo{
				{
					ID:           "main",
					Main:         true,
					Frame:        core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 1440, Height: 900}},
					VisibleFrame: core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 1440, Height: 860}},
				},
			},
		}
	}
	displayEnv := func() nsgotest.Option {
		return nsgotest.Environment(baseEnv(core.WindowFrame{}))
	}
	// Canonical default for 1440x900: X=(1440-780)/2=330, Y=900/3-520/2=40.
	const wantDefX, wantDefY core.Points = 330, 40

	t.Run("move then always-on-top then restore resets position and keeps always-on-top", func(t *testing.T) {
		dataDir := t.TempDir()
		t.Run("ui", func(t *testing.T) {
			app := nsgotest.StartApp(t, appWithDataDir(dataDir), displayEnv())
			app.HotKey("alt+v")
			panel := app.Surface("id:main-panel")

			// Simulate OS initial placement at default (330, 40), then user drag to (100, 120).
			app.SetEnvironment(baseEnv(core.WindowFrame{X: wantDefX, Y: wantDefY, Width: ui.DefaultMainPanelWidth, Height: ui.DefaultMainPanelHeight, Move: true}))
			app.SetEnvironment(baseEnv(core.WindowFrame{X: 100, Y: 120, Width: ui.DefaultMainPanelWidth, Height: ui.DefaultMainPanelHeight, Move: true}))

			if !panel.Exists("id:restore-size-btn") {
				t.Fatal("expected restore-size-btn visible after moving panel")
			}

			// Turn on Always-on-Top and verify floating level.
			panel.Press("id:always-on-top-btn")
			app.Settle()
			if lvlReq, ok := lastWindowRequestOf(panel.Window(), nsgotest.WindowSetLevel); !ok || lvlReq.Level != core.WindowLevelFloating {
				t.Fatalf("expected WindowLevelFloating after toggling always-on-top, got %+v (ok=%v)", lvlReq, ok)
			}

			// Click Restore: must restore BOTH size and canonical upper-1/3 position, keep Always-on-Top.
			panel.Press("id:restore-size-btn")
			app.Settle()
			req, ok := lastWindowRequestOf(panel.Window(), nsgotest.WindowSetFrame)
			if !ok {
				t.Fatal("expected WindowSetFrame request after restore-size-btn")
			}
			if req.Frame.X != wantDefX || req.Frame.Y != wantDefY || req.Frame.Width != ui.DefaultMainPanelWidth || req.Frame.Height != ui.DefaultMainPanelHeight {
				t.Fatalf("restored frame = %+v, want X=%v Y=%v %vx%v", req.Frame, wantDefX, wantDefY, ui.DefaultMainPanelWidth, ui.DefaultMainPanelHeight)
			}
			if panel.Exists("id:restore-size-btn") {
				t.Fatal("expected restore-size-btn hidden after restore")
			}
			lvlReq, ok := lastWindowRequestOf(panel.Window(), nsgotest.WindowSetLevel)
			if !ok || lvlReq.Level != core.WindowLevelFloating {
				t.Fatalf("expected WindowLevelFloating preserved after restore, got %+v (ok=%v)", lvlReq, ok)
			}
		})
		saved, found := readSettings(t, dataDir)
		if found && (saved.PanelMoved || saved.PanelX != 0 || saved.PanelY != 0) {
			t.Fatalf("expected cleared persisted move state, got %+v", saved)
		}
	})

	t.Run("restart with persisted moved position restores to canonical default, not moved origin", func(t *testing.T) {
		dataDir := t.TempDir()
		s := clip.DefaultSettings("alt+v")
		s.PanelMoved = true
		s.PanelX = 120
		s.PanelY = 90
		seedSettings(t, dataDir, s)

		app := nsgotest.StartApp(t, appWithDataDir(dataDir), displayEnv())
		app.HotKey("alt+v")
		panel := app.Surface("id:main-panel")
		if !panel.Exists("id:restore-size-btn") {
			t.Fatal("expected restore-size-btn visible after restart with PanelMoved=true")
		}
		panel.Press("id:always-on-top-btn")
		app.Settle()
		panel.Press("id:restore-size-btn")
		app.Settle()

		req, ok := lastWindowRequestOf(panel.Window(), nsgotest.WindowSetFrame)
		if !ok {
			t.Fatal("expected WindowSetFrame request on restore after restart")
		}
		if req.Frame.X != wantDefX || req.Frame.Y != wantDefY {
			t.Fatalf("restored frame after restart = (%v, %v), want canonical default (%v, %v)", req.Frame.X, req.Frame.Y, wantDefX, wantDefY)
		}
		if lvlReq, ok := lastWindowRequestOf(panel.Window(), nsgotest.WindowSetLevel); !ok || lvlReq.Level != core.WindowLevelFloating {
			t.Fatalf("expected WindowLevelFloating preserved after restore on restart, got %+v (ok=%v)", lvlReq, ok)
		}
	})

	t.Run("move then hide and reopen preserves moved position until restore", func(t *testing.T) {
		dataDir := t.TempDir()
		app := nsgotest.StartApp(t, appWithDataDir(dataDir), displayEnv())
		app.HotKey("alt+v")
		panel := app.Surface("id:main-panel")

		app.SetEnvironment(baseEnv(core.WindowFrame{X: wantDefX, Y: wantDefY, Width: ui.DefaultMainPanelWidth, Height: ui.DefaultMainPanelHeight, Move: true}))
		app.SetEnvironment(baseEnv(core.WindowFrame{X: 160, Y: 210, Width: ui.DefaultMainPanelWidth, Height: ui.DefaultMainPanelHeight, Move: true}))

		panel.Key("escape")
		app.Settle()

		app.HotKey("alt+v")
		app.Settle()
		showReq, ok := lastWindowRequestOf(panel.Window(), nsgotest.WindowShow)
		if !ok || showReq.AnchorBounds.Origin.X != 160 || showReq.AnchorBounds.Origin.Y != 204 || showReq.Placement == 0 || showReq.Align == 0 {
			t.Fatalf("expected reopen to call ShowAt(160, 204, PlaceBottom, AlignStart), got %+v (ok=%v)", showReq, ok)
		}
		sizeReq, ok := lastWindowRequestOf(panel.Window(), nsgotest.WindowSetFrame)
		if !ok || sizeReq.Frame.Move || sizeReq.Frame.Width != ui.DefaultMainPanelWidth || sizeReq.Frame.Height != ui.DefaultMainPanelHeight {
			t.Fatalf("expected reopen to apply size-only frame %dx%d (Move:false), got %+v (ok=%v)", ui.DefaultMainPanelWidth, ui.DefaultMainPanelHeight, sizeReq, ok)
		}
	})
}

func TestTrayClickOpensBottomRightAndTogglesHide(t *testing.T) {
	skipIfUnsupportedTarget(t)

	disp := core.DisplayInfo{
		Frame:        core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 1920, Height: 1080}},
		VisibleFrame: core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 1920, Height: 1040}},
	}
	env := func(lc core.Lifecycle) nsgotest.Option {
		return nsgotest.Environment(core.Environment{
			OS:        core.OSWindows,
			Idiom:     core.IdiomDesktop,
			Locale:    "en-US",
			Lifecycle: lc,
			Displays:  []core.DisplayInfo{disp},
		})
	}

	app := nsgotest.StartApp(t, appWithDataDir(t.TempDir()), env(core.LifecycleActive))
	panel := app.Surface("id:main-panel")

	// First tray click opens at bottom-right (1920 - 780 - 12 = 1128, 1040 - 520 - 12 = 508 -> anchor Y = 502).
	app.ClickTray("index:0", core.MouseButtonLeft)
	app.Settle()
	showReq, ok := lastWindowRequestOf(panel.Window(), nsgotest.WindowShow)
	if !ok || showReq.AnchorBounds.Origin.X != 1128 || showReq.AnchorBounds.Origin.Y != 502 {
		t.Fatalf("expected tray open at bottom-right anchor (1128, 502), got %+v (ok=%v)", showReq, ok)
	}

	// Second tray click while visible hides the panel.
	app.ClickTray("index:0", core.MouseButtonLeft)
	app.Settle()
	reqs := panel.Window()
	if len(reqs) == 0 || reqs[len(reqs)-1].Action != nsgotest.WindowHide {
		t.Fatalf("expected second tray click to hide panel, last=%+v", reqs[len(reqs)-1])
	}

	// Reopen via tray, simulate taskbar click blur-hide, then immediate tray click must NOT reopen.
	app.Advance(500 * time.Millisecond)
	app.ClickTray("index:0", core.MouseButtonLeft)
	app.Settle()
	app.SetEnvironment(core.Environment{
		OS:        core.OSWindows,
		Idiom:     core.IdiomDesktop,
		Locale:    "en-US",
		Lifecycle: core.LifecycleInactive,
		Displays:  []core.DisplayInfo{disp},
	})
	app.Advance(50 * time.Millisecond)
	app.ClickTray("index:0", core.MouseButtonLeft)
	app.Settle()
	reqs = panel.Window()
	if len(reqs) == 0 || reqs[len(reqs)-1].Action != nsgotest.WindowHide {
		t.Fatalf("expected blur-hide + tray click not to reopen panel, last=%+v", reqs[len(reqs)-1])
	}
}
