package main

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"gopaste/internal/domain/clip"
	"gopaste/internal/platform"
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
	if !cfg.Floating {
		t.Fatal("main panel must request PanelOptions.Floating so NSGo 0.8 WindowDrag moves the panel")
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
		if gap := aotB.Origin.X - (restoreB.Origin.X + restoreB.Size.Width); math.Abs(float64(gap-8)) > 0.5 {
			t.Fatalf("expected restore-size-btn left of always-on-top-btn with spaceSM gap, gap=%vpt", gap)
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

	// Main Panel size is kept strictly in runtime memory (never persisted to disk).
	if saved, found := readSettings(t, dataDir); found && (saved.PanelWidth != 0 || saved.PanelHeight != 0) {
		t.Fatalf("expected panel size NOT persisted to disk, got %+v", saved)
	}

	t.Run("restart ignores stale persisted size and opens at default", func(t *testing.T) {
		stale := clip.DefaultSettings("alt+v")
		stale.PanelWidth = 940
		stale.PanelHeight = 640
		stale.SetEncryptionEnabled(false)
		seedSettings(t, dataDir, stale)

		app := nsgotest.StartApp(t, appWithDataDir(dataDir), desktopEnv(core.OSWindows))
		app.HotKey("alt+v")
		panel := app.Surface("id:main-panel")
		cfg := panel.Config()
		if cfg.Width != ui.DefaultMainPanelWidth || cfg.Height != ui.DefaultMainPanelHeight {
			t.Fatalf("restarted panel size = %vx%v, want default %vx%v", cfg.Width, cfg.Height, ui.DefaultMainPanelWidth, ui.DefaultMainPanelHeight)
		}
		if panel.Exists("id:restore-size-btn") {
			t.Fatal("restore-size-btn must stay hidden on fresh launch")
		}

		// Resize in memory, then click Restore Size to reset to default and hide the button.
		panel.Pan("id:resize-handle-se", core.Point{X: 0, Y: 0}, core.Point{X: 160, Y: 120})
		app.Settle()
		if !panel.Exists("id:restore-size-btn") {
			t.Fatal("expected restore-size-btn visible after runtime resize")
		}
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

func TestSidebarWidthInMemoryAndRestores(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	t.Run("drag resizes live and keeps width for the session", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithDataDir(dataDir), desktopEnv(core.OSWindows))
		app.HotKey("alt+v")
		app.Advance(0)
		panel := app.Surface("id:main-panel")
		if panel.Exists("id:restore-size-btn") {
			t.Fatal("restore-size-btn should be hidden initially")
		}

		steps := make([]core.Point, 31)
		for i := range steps {
			steps[i] = core.Point{X: core.Points(i * 2), Y: 0}
		}
		panel.Pan("label:Resize sidebar", steps...)
		app.Settle()

		if got := panel.Find("id:sidebar-slot").Bounds().Size.Width; math.Abs(float64(got-(ui.DefaultSidebarWidth+60))) > 0.5 {
			t.Fatalf("sidebar width after drag = %v, want %v", got, ui.DefaultSidebarWidth+60)
		}
		if !panel.Exists("id:restore-size-btn") {
			t.Fatal("restore-size-btn should appear after resizing the sidebar")
		}

		// Hide and reopen: the width stays remembered in memory for this session.
		panel.Key("escape")
		app.Settle()
		app.HotKey("alt+v")
		app.Advance(0)
		panel = app.Surface("id:main-panel")
		if got := panel.Find("id:sidebar-slot").Bounds().Size.Width; math.Abs(float64(got-(ui.DefaultSidebarWidth+60))) > 0.5 {
			t.Fatalf("sidebar width after hide/reopen = %v, want %v", got, ui.DefaultSidebarWidth+60)
		}
		if !panel.Exists("id:restore-size-btn") {
			t.Fatal("restore-size-btn should remain visible after hide/reopen")
		}
	})

	t.Run("restart resets sidebar to default and restore resets in-memory width", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithDataDir(dataDir), desktopEnv(core.OSWindows))
		app.HotKey("alt+v")
		app.Advance(0)
		panel := app.Surface("id:main-panel")

		if got := panel.Find("id:sidebar-slot").Bounds().Size.Width; math.Abs(float64(got-ui.DefaultSidebarWidth)) > 0.5 {
			t.Fatalf("sidebar width after restart = %v, want default %v", got, ui.DefaultSidebarWidth)
		}
		if panel.Exists("id:restore-size-btn") {
			t.Fatal("restore-size-btn should be hidden after restart")
		}

		panel.Pan("label:Resize sidebar", core.Point{X: 0, Y: 0}, core.Point{X: 60, Y: 0})
		app.Settle()
		if got := panel.Find("id:sidebar-slot").Bounds().Size.Width; math.Abs(float64(got-(ui.DefaultSidebarWidth+60))) > 0.5 {
			t.Fatalf("sidebar width after drag = %v, want %v", got, ui.DefaultSidebarWidth+60)
		}
		if !panel.Exists("id:restore-size-btn") {
			t.Fatal("restore-size-btn should appear after resizing the sidebar")
		}

		panel.Press("id:restore-size-btn")
		app.Settle()
		if got := panel.Find("id:sidebar-slot").Bounds().Size.Width; math.Abs(float64(got-ui.DefaultSidebarWidth)) > 0.5 {
			t.Fatalf("sidebar width after reset = %v, want %v", got, ui.DefaultSidebarWidth)
		}
		if panel.Exists("id:restore-size-btn") {
			t.Fatal("restore-size-btn should hide after resetting the sidebar width")
		}
	})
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

	t.Run("restart ignores stale persisted moved position and keeps restore button hidden", func(t *testing.T) {
		dataDir := t.TempDir()
		s := clip.DefaultSettings("alt+v")
		s.PanelMoved = true
		s.PanelX = 120
		s.PanelY = 90
		seedSettings(t, dataDir, s)

		app := nsgotest.StartApp(t, appWithDataDir(dataDir), displayEnv())
		app.HotKey("alt+v")
		panel := app.Surface("id:main-panel")
		if panel.Exists("id:restore-size-btn") {
			t.Fatal("expected restore-size-btn hidden on fresh launch even if stale PanelMoved exists in storage")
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

func TestMainPanelWindowLevelByOS(t *testing.T) {
	skipIfUnsupportedTarget(t)

	t.Run("macos stays floating when always-on-top is off and still blur-hides", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithDataDir(t.TempDir()), desktopEnv(core.OSMacOS))
		app.HotKey("ctrl+v")
		panel := app.Surface("id:main-panel")

		lvl, ok := lastWindowRequestOf(panel.Window(), nsgotest.WindowSetLevel)
		if !ok || lvl.Level != core.WindowLevelFloating {
			t.Fatalf("macos initial level = %+v (ok=%v), want WindowLevelFloating", lvl, ok)
		}

		// Blur-hide still triggers while always-on-top is off.
		app.SetEnvironment(core.Environment{
			OS:        core.OSMacOS,
			Idiom:     core.IdiomDesktop,
			Locale:    "en-US",
			Lifecycle: core.LifecycleInactive,
		})
		if act := lastWindowAction(panel.Window()); act != nsgotest.WindowHide {
			t.Fatalf("expected macos blur-hide when always-on-top is off, got %v", act)
		}

		// Reopen, toggle always-on-top on and back off: level stays floating, blur-hide pauses only while on.
		app.SetEnvironment(core.Environment{
			OS:        core.OSMacOS,
			Idiom:     core.IdiomDesktop,
			Locale:    "en-US",
			Lifecycle: core.LifecycleActive,
		})
		app.HotKey("ctrl+v")
		panel.Press("id:always-on-top-btn")
		app.Settle()
		app.SetEnvironment(core.Environment{
			OS:        core.OSMacOS,
			Idiom:     core.IdiomDesktop,
			Locale:    "en-US",
			Lifecycle: core.LifecycleInactive,
		})
		if act := lastWindowAction(panel.Window()); act == nsgotest.WindowHide {
			t.Fatal("expected macos NOT to blur-hide when always-on-top is on")
		}

		app.SetEnvironment(core.Environment{
			OS:        core.OSMacOS,
			Idiom:     core.IdiomDesktop,
			Locale:    "en-US",
			Lifecycle: core.LifecycleActive,
		})
		panel.Press("id:always-on-top-btn")
		app.Settle()
		lvl, ok = lastWindowRequestOf(panel.Window(), nsgotest.WindowSetLevel)
		if !ok || lvl.Level != core.WindowLevelFloating {
			t.Fatalf("macos level after toggling always-on-top off = %+v (ok=%v), want WindowLevelFloating", lvl, ok)
		}
		app.SetEnvironment(core.Environment{
			OS:        core.OSMacOS,
			Idiom:     core.IdiomDesktop,
			Locale:    "en-US",
			Lifecycle: core.LifecycleInactive,
		})
		if act := lastWindowAction(panel.Window()); act != nsgotest.WindowHide {
			t.Fatalf("expected macos blur-hide again after toggling always-on-top off, got %v", act)
		}
	})

	for _, tc := range []struct {
		name   string
		os     core.OS
		hotkey string
	}{
		{name: "windows", os: core.OSWindows, hotkey: "alt+v"},
		{name: "linux", os: core.OSLinux, hotkey: "alt+v"},
	} {
		t.Run(tc.name+" toggles level with always-on-top", func(t *testing.T) {
			app := nsgotest.StartApp(t, appWithDataDir(t.TempDir()), desktopEnv(tc.os))
			app.HotKey(tc.hotkey)
			panel := app.Surface("id:main-panel")

			lvl, ok := lastWindowRequestOf(panel.Window(), nsgotest.WindowSetLevel)
			if !ok || lvl.Level != core.WindowLevelNormal {
				t.Fatalf("%s initial level = %+v (ok=%v), want WindowLevelNormal", tc.name, lvl, ok)
			}

			panel.Press("id:always-on-top-btn")
			app.Settle()
			lvl, ok = lastWindowRequestOf(panel.Window(), nsgotest.WindowSetLevel)
			if !ok || lvl.Level != core.WindowLevelFloating {
				t.Fatalf("%s level with always-on-top on = %+v (ok=%v), want WindowLevelFloating", tc.name, lvl, ok)
			}

			panel.Press("id:always-on-top-btn")
			app.Settle()
			lvl, ok = lastWindowRequestOf(panel.Window(), nsgotest.WindowSetLevel)
			if !ok || lvl.Level != core.WindowLevelNormal {
				t.Fatalf("%s level with always-on-top off = %+v (ok=%v), want WindowLevelNormal", tc.name, lvl, ok)
			}
		})
	}
}

func TestMainPanelDragPersistsAcrossPreviewAndTrayFlows(t *testing.T) {
	skipIfUnsupportedTarget(t)

	disp := core.DisplayInfo{
		ID:           "main",
		Main:         true,
		Frame:        core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 1440, Height: 900}},
		VisibleFrame: core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 1440, Height: 860}},
	}
	baseEnv := func() core.Environment {
		return core.Environment{
			OS:        core.OSMacOS,
			Idiom:     core.IdiomDesktop,
			Locale:    "en-US",
			Lifecycle: core.LifecycleActive,
			Displays:  []core.DisplayInfo{disp},
		}
	}
	appWithPanelFrame := func(dataDir string, initial core.WindowFrame) (func(*core.Scope), func(core.WindowFrame)) {
		var frameSig *core.Signal[core.WindowFrame]
		var rootScope *core.Scope
		start := func(cx *core.Scope) {
			rootScope = cx
			frameSig = core.NewSignal(cx, initial)
			store, err := bbolt.Open(dataDir)
			if err != nil {
				panic(err)
			}
			cx.Cleanup(func() { _ = store.Close() })

			cb := ui.NewClipboard(cx)
			svc := clip.NewService(clip.ServiceOptions{
				Store:     store,
				Clipboard: cb,
				OCR:       platform.NewOCR(),
				Paster:    platform.NewPaster(),
				Now:       cx.WallTime,
			})
			ui.NewApp(svc,
				ui.WithClipboard(cb),
				ui.WithPaster(platform.NewPaster()),
				ui.WithOCR(platform.NewOCR()),
				ui.WithSettingsStore(store),
				ui.WithPanelFrameFunc(func(*core.Scope) core.WindowFrame {
					return frameSig.Get()
				}),
			).Mount(cx)
		}
		setFrame := func(f core.WindowFrame) {
			rootScope.Run(func() { frameSig.Set(f) })
		}
		return start, setFrame
	}
	// Canonical default for 1440x900: X=330, Y=40.
	// Tray bottom-right for 1440x860: X=1440-780-12=648, Y=860-520-12=328 (anchor Y=322).
	const (
		defX, defY   core.Points = 330, 40
		dragX, dragY core.Points = 160, 210
		trayX, trayY core.Points = 648, 328
	)

	t.Run("hotkey open -> drag -> open preview -> close preview keeps dragged anchor", func(t *testing.T) {
		dataDir := t.TempDir()
		start, setFrame := appWithPanelFrame(dataDir, core.WindowFrame{})
		app := nsgotest.StartApp(t, start, nsgotest.Environment(baseEnv()))
		simulateCopy(app, "preview me")

		app.HotKey("ctrl+v")
		panel := app.Surface("id:main-panel")

		// Initial placement at canonical default, then user drag.
		// Live dragging must NEVER emit WindowSetAnchor (MoveTo moves a visible window
		// immediately and fights the OS drag loop, causing flicker).
		setFrame(core.WindowFrame{X: defX, Y: defY, Width: ui.DefaultMainPanelWidth, Height: ui.DefaultMainPanelHeight, Move: true})
		app.Settle()
		setFrame(core.WindowFrame{X: dragX, Y: dragY, Width: ui.DefaultMainPanelWidth, Height: ui.DefaultMainPanelHeight, Move: true})
		app.Settle()

		if _, ok := lastWindowRequestOf(panel.Window(), nsgotest.WindowSetAnchor); ok {
			t.Fatalf("did not expect WindowSetAnchor during live drag, got %+v", panel.Window())
		}

		// Open Preview Panel and close it; because a fresh-launch hotkey open
		// never called ShowAt, NSGo has no stale anchor to snap back to, so no
		// WindowSetAnchor is needed before WindowOrderFront.
		panel.Key("down")
		panel.Key("up")
		panel.Key("space")
		app.Settle()
		preview := app.Surface("id:preview-panel")
		preview.Key("escape")
		app.Settle()

		reqs := panel.Window()
		orderIdx := -1
		for i := len(reqs) - 1; i >= 0; i-- {
			if reqs[i].Action == nsgotest.WindowOrderFront {
				orderIdx = i
				break
			}
		}
		if orderIdx < 0 {
			t.Fatalf("expected WindowOrderFront on main panel after closing preview, got %+v", reqs)
		}
		for _, req := range reqs {
			if req.Action == nsgotest.WindowSetAnchor {
				t.Fatalf("unexpected WindowSetAnchor when fresh-launch hotkey had no stale anchor: %+v", req)
			}
		}
	})

	t.Run("restore window then drag does not emit MoveTo mid-drag", func(t *testing.T) {
		dataDir := t.TempDir()
		start, setFrame := appWithPanelFrame(dataDir, core.WindowFrame{})
		app := nsgotest.StartApp(t, start, nsgotest.Environment(baseEnv()))
		simulateCopy(app, "restore and drag")

		app.HotKey("ctrl+v")
		panel := app.Surface("id:main-panel")

		// Move panel so restore button appears, then click Restore Window.
		setFrame(core.WindowFrame{X: defX, Y: defY, Width: ui.DefaultMainPanelWidth, Height: ui.DefaultMainPanelHeight, Move: true})
		app.Settle()
		setFrame(core.WindowFrame{X: dragX, Y: dragY, Width: ui.DefaultMainPanelWidth, Height: ui.DefaultMainPanelHeight, Move: true})
		app.Settle()
		panel.Press("id:restore-size-btn")
		app.Settle()
		app.Advance(200 * time.Millisecond)

		// Dragging after Restore must not call MoveTo (SetFrame already cleared NSGo's anchor).
		before := len(panel.Window())
		setFrame(core.WindowFrame{X: 220, Y: 140, Width: ui.DefaultMainPanelWidth, Height: ui.DefaultMainPanelHeight, Move: true})
		app.Settle()
		setFrame(core.WindowFrame{X: 260, Y: 180, Width: ui.DefaultMainPanelWidth, Height: ui.DefaultMainPanelHeight, Move: true})
		app.Settle()
		for _, req := range panel.Window()[before:] {
			if req.Action == nsgotest.WindowSetAnchor {
				t.Fatalf("unexpected WindowSetAnchor during post-restore drag: %+v", req)
			}
		}

		// Opening and closing Preview after post-restore drag must not emit WindowSetAnchor either.
		beforePreview := len(panel.Window())
		panel.Key("down")
		panel.Key("up")
		panel.Key("space")
		app.Settle()
		app.Surface("id:preview-panel").Key("escape")
		app.Settle()
		for _, req := range panel.Window()[beforePreview:] {
			if req.Action == nsgotest.WindowSetAnchor {
				t.Fatalf("unexpected WindowSetAnchor after post-restore preview close: %+v", req)
			}
		}
	})

	t.Run("reopen moved panel guards intermediate frame events", func(t *testing.T) {
		dataDir := t.TempDir()
		start, setFrame := appWithPanelFrame(dataDir, core.WindowFrame{})
		app := nsgotest.StartApp(t, start, nsgotest.Environment(baseEnv()))
		app.HotKey("ctrl+v")
		panel := app.Surface("id:main-panel")
		setFrame(core.WindowFrame{X: defX, Y: defY, Width: ui.DefaultMainPanelWidth, Height: ui.DefaultMainPanelHeight, Move: true})
		app.Settle()
		setFrame(core.WindowFrame{X: dragX, Y: dragY, Width: ui.DefaultMainPanelWidth, Height: ui.DefaultMainPanelHeight, Move: true})
		app.Settle()
		panel.Key("escape")
		app.Settle()

		app.HotKey("ctrl+v")
		// Intermediate bogus frame event arriving inside the 120ms restore guard must be ignored.
		setFrame(core.WindowFrame{X: defX, Y: defY, Width: ui.DefaultMainPanelWidth, Height: ui.DefaultMainPanelHeight, Move: true})
		app.Settle()

		panel.Key("escape")
		app.Settle()
		app.HotKey("ctrl+v")
		app.Settle()

		showReq, ok := lastWindowRequestOf(panel.Window(), nsgotest.WindowShow)
		if !ok || showReq.AnchorBounds.Origin.X != dragX || showReq.AnchorBounds.Origin.Y != dragY-6 {
			t.Fatalf("expected remembered hotkey position (%v, %v) preserved by restore guard, got %+v (ok=%v)", dragX, dragY-6, showReq, ok)
		}
	})

	t.Run("tray open without drag preserves remembered hotkey position", func(t *testing.T) {
		dataDir := t.TempDir()
		start, setFrame := appWithPanelFrame(dataDir, core.WindowFrame{})
		app := nsgotest.StartApp(t, start, nsgotest.Environment(baseEnv()))

		// Establish remembered hotkey position.
		app.HotKey("ctrl+v")
		panel := app.Surface("id:main-panel")
		setFrame(core.WindowFrame{X: defX, Y: defY, Width: ui.DefaultMainPanelWidth, Height: ui.DefaultMainPanelHeight, Move: true})
		app.Settle()
		setFrame(core.WindowFrame{X: dragX, Y: dragY, Width: ui.DefaultMainPanelWidth, Height: ui.DefaultMainPanelHeight, Move: true})
		app.Settle()
		panel.Key("escape")
		app.Settle()

		// Open from tray without dragging, simulate tray frame arriving during guard, close.
		app.ClickTray("index:0", core.MouseButtonLeft)
		app.Settle()
		setFrame(core.WindowFrame{X: trayX, Y: trayY, Width: ui.DefaultMainPanelWidth, Height: ui.DefaultMainPanelHeight, Move: true})
		app.Settle()
		trayShow, ok := lastWindowRequestOf(panel.Window(), nsgotest.WindowShow)
		if !ok || trayShow.AnchorBounds.Origin.X != trayX || trayShow.AnchorBounds.Origin.Y != trayY-6 {
			t.Fatalf("expected tray open at (%v, %v), got %+v (ok=%v)", trayX, trayY-6, trayShow, ok)
		}
		panel.Key("escape")
		app.Settle()

		// Hotkey reopen must still use remembered dragged position, NOT tray bottom-right.
		app.HotKey("ctrl+v")
		app.Settle()
		hotkeyShow, ok := lastWindowRequestOf(panel.Window(), nsgotest.WindowShow)
		if !ok || hotkeyShow.AnchorBounds.Origin.X != dragX || hotkeyShow.AnchorBounds.Origin.Y != dragY-6 {
			t.Fatalf("expected hotkey reopen at remembered (%v, %v), got %+v (ok=%v)", dragX, dragY-6, hotkeyShow, ok)
		}
	})

	t.Run("tray open -> hide -> hotkey reopen shows directly at default without flashing at tray corner", func(t *testing.T) {
		dataDir := t.TempDir()
		start, _ := appWithPanelFrame(dataDir, core.WindowFrame{})
		app := nsgotest.StartApp(t, start, nsgotest.Environment(baseEnv()))

		app.ClickTray("index:0", core.MouseButtonLeft)
		app.Settle()
		panel := app.Surface("id:main-panel")
		panel.Key("escape")
		app.Settle()

		before := len(panel.Window())
		app.HotKey("ctrl+v")
		app.Settle()

		var shows []nsgotest.WindowRequest
		for _, req := range panel.Window()[before:] {
			if req.Action == nsgotest.WindowShow {
				shows = append(shows, req)
			}
			if req.Action == nsgotest.WindowOrderFront && len(shows) == 0 {
				t.Fatalf("WindowOrderFront emitted before ShowAt at default position (would flash at stale tray anchor): %+v", panel.Window()[before:])
			}
		}
		if len(shows) == 0 {
			t.Fatalf("expected WindowShow on hotkey reopen after tray hide, got %+v", panel.Window()[before:])
		}
		if shows[0].AnchorBounds.Origin.X != defX || shows[0].AnchorBounds.Origin.Y != defY-6 {
			t.Fatalf("first WindowShow after tray hide = (%v, %v), want canonical default (%v, %v) with no tray flash", shows[0].AnchorBounds.Origin.X, shows[0].AnchorBounds.Origin.Y, defX, defY-6)
		}
	})

	t.Run("fresh-launch tray open then resize without drag does not persist moved or tray coords", func(t *testing.T) {
		dataDir := t.TempDir()
		t.Run("ui", func(t *testing.T) {
			start, setFrame := appWithPanelFrame(dataDir, core.WindowFrame{})
			app := nsgotest.StartApp(t, start, nsgotest.Environment(baseEnv()))

			app.ClickTray("index:0", core.MouseButtonLeft)
			app.Settle()
			app.Advance(200 * time.Millisecond)

			setFrame(core.WindowFrame{X: trayX, Y: trayY, Width: 940, Height: 640, Move: true})
			app.Settle()

			panel := app.Surface("id:main-panel")
			panel.Pan("id:resize-handle-se", core.Point{X: 0, Y: 0}, core.Point{X: 160, Y: 120})
			app.Settle()
		})
		if saved, found := readSettings(t, dataDir); found && (saved.PanelMoved || saved.PanelX != 0 || saved.PanelY != 0 || saved.PanelWidth != 0 || saved.PanelHeight != 0) {
			t.Fatalf("expected geometry NOT persisted to disk, got %+v", saved)
		}
	})

	t.Run("tray open -> drag -> open preview -> close preview keeps dragged position", func(t *testing.T) {
		const trayDragX, trayDragY core.Points = 420, 180
		t.Run("after fresh launch", func(t *testing.T) {
			dataDir := t.TempDir()
			t.Run("ui", func(t *testing.T) {
				start, setFrame := appWithPanelFrame(dataDir, core.WindowFrame{})
				app := nsgotest.StartApp(t, start, nsgotest.Environment(baseEnv()))
				simulateCopy(app, "tray preview")

				app.ClickTray("index:0", core.MouseButtonLeft)
				app.Settle()
				app.Advance(200 * time.Millisecond)

				panel := app.Surface("id:main-panel")
				setFrame(core.WindowFrame{X: trayDragX, Y: trayDragY, Width: ui.DefaultMainPanelWidth, Height: ui.DefaultMainPanelHeight, Move: true})
				app.Settle()

				if _, ok := lastWindowRequestOf(panel.Window(), nsgotest.WindowSetAnchor); ok {
					t.Fatalf("did not expect WindowSetAnchor during live tray drag, got %+v", panel.Window())
				}

				panel.Key("down")
				panel.Key("up")
				panel.Key("space")
				app.Settle()
				app.Surface("id:preview-panel").Key("escape")
				app.Settle()

				reqs := panel.Window()
				var latestPlace nsgotest.WindowRequest
				var foundPlace bool
				for i := len(reqs) - 1; i >= 0; i-- {
					if reqs[i].Action == nsgotest.WindowSetAnchor || (reqs[i].Action == nsgotest.WindowShow && reqs[i].Placement != 0) {
						latestPlace = reqs[i]
						foundPlace = true
						break
					}
				}
				if !foundPlace || latestPlace.AnchorBounds.Origin.X != trayDragX || latestPlace.AnchorBounds.Origin.Y != trayDragY-6 {
					t.Fatalf("expected anchor after closing preview to be (%v, %v), got %+v (found=%v)", trayDragX, trayDragY-6, latestPlace, foundPlace)
				}
			})
			if saved, found := readSettings(t, dataDir); found && (saved.PanelMoved || saved.PanelX != 0 || saved.PanelY != 0) {
				t.Fatalf("expected dragged tray position kept in memory only, got %+v", saved)
			}
		})

		t.Run("after prior hotkey drag", func(t *testing.T) {
			dataDir := t.TempDir()
			t.Run("ui", func(t *testing.T) {
				start, setFrame := appWithPanelFrame(dataDir, core.WindowFrame{})
				app := nsgotest.StartApp(t, start, nsgotest.Environment(baseEnv()))
				simulateCopy(app, "tray preview")

				// First establish a remembered hotkey position.
				app.HotKey("ctrl+v")
				panel := app.Surface("id:main-panel")
				setFrame(core.WindowFrame{X: defX, Y: defY, Width: ui.DefaultMainPanelWidth, Height: ui.DefaultMainPanelHeight, Move: true})
				app.Settle()
				setFrame(core.WindowFrame{X: dragX, Y: dragY, Width: ui.DefaultMainPanelWidth, Height: ui.DefaultMainPanelHeight, Move: true})
				app.Settle()
				panel.Key("escape")
				app.Settle()

				// Open from tray, wait past restore guard, drag to new spot.
				app.ClickTray("index:0", core.MouseButtonLeft)
				app.Settle()
				app.Advance(200 * time.Millisecond)
				setFrame(core.WindowFrame{X: trayDragX, Y: trayDragY, Width: ui.DefaultMainPanelWidth, Height: ui.DefaultMainPanelHeight, Move: true})
				app.Settle()

				if _, ok := lastWindowRequestOf(panel.Window(), nsgotest.WindowSetAnchor); ok {
					t.Fatalf("did not expect WindowSetAnchor during live tray drag, got %+v", panel.Window())
				}

				panel.Key("down")
				panel.Key("up")
				panel.Key("space")
				app.Settle()
				app.Surface("id:preview-panel").Key("escape")
				app.Settle()

				reqs := panel.Window()
				var latestPlace nsgotest.WindowRequest
				var foundPlace bool
				for i := len(reqs) - 1; i >= 0; i-- {
					if reqs[i].Action == nsgotest.WindowSetAnchor || (reqs[i].Action == nsgotest.WindowShow && reqs[i].Placement != 0) {
						latestPlace = reqs[i]
						foundPlace = true
						break
					}
				}
				if !foundPlace || latestPlace.AnchorBounds.Origin.X != trayDragX || latestPlace.AnchorBounds.Origin.Y != trayDragY-6 {
					t.Fatalf("expected anchor after closing preview to be (%v, %v), got %+v (found=%v)", trayDragX, trayDragY-6, latestPlace, foundPlace)
				}
			})
			if saved, found := readSettings(t, dataDir); found && (saved.PanelMoved || saved.PanelX != 0 || saved.PanelY != 0) {
				t.Fatalf("expected dragged tray position kept in memory only, got %+v", saved)
			}
		})
	})
}
