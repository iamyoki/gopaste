package main

import (
	"context"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"gopaste/internal/domain/clip"
	"gopaste/internal/platform"
	"gopaste/internal/ui"
)

type fakeCaretLocator struct {
	rect  clip.CaretRect
	ok    bool
	calls int
}

func (f *fakeCaretLocator) CaretBounds(context.Context) (clip.CaretRect, bool) {
	f.calls++
	return f.rect, f.ok
}

func caretDisplayEnv(os core.OS) nsgotest.Option {
	disp := core.DisplayInfo{
		Frame:        core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 1920, Height: 1080}},
		VisibleFrame: core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 1920, Height: 1040}},
	}
	return nsgotest.Environment(core.Environment{
		OS:        os,
		Idiom:     core.IdiomDesktop,
		Locale:    "en-US",
		Lifecycle: core.LifecycleActive,
		Displays:  []core.DisplayInfo{disp},
	})
}

func TestSettingsShowAtCaretToggleAndOSDetail(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()

	t.Run("default off, toggles on, Windows copy", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithDataDir(dataDir), caretDisplayEnv(core.OSWindows))
		win := openSettingsFromTray(t, app)

		if !win.Exists("id:settings-show-at-caret") {
			t.Fatal("expected settings-show-at-caret switch in Settings -> Interaction")
		}
		if win.Find("id:settings-show-at-caret").Props.Checked {
			t.Fatal("expected settings-show-at-caret to default to off")
		}
		row := win.Find("id:settings-show-at-caret-row")
		if row == nil {
			t.Fatal("expected settings-show-at-caret-row")
		}
		rowText := strings.Join(collectTexts(row), " ")
		if !strings.Contains(rowText, "Show near text cursor") {
			t.Fatalf("missing label in row text: %q", rowText)
		}
		if !strings.Contains(rowText, "mouse pointer") {
			t.Fatalf("missing mouse pointer fallback detail in row text: %q", rowText)
		}
		if strings.Contains(rowText, "Accessibility") {
			t.Fatalf("Windows row text should not mention macOS Accessibility: %q", rowText)
		}

		win.Press("id:settings-show-at-caret")
		app.Settle()
		if !win.Find("id:settings-show-at-caret").Props.Checked {
			t.Fatal("expected settings-show-at-caret checked after press")
		}
	})

	t.Run("persists across restart", func(t *testing.T) {
		saved, found := readSettings(t, dataDir)
		if !found || !saved.ShowAtCaret {
			t.Fatalf("expected ShowAtCaret=true persisted, found=%v saved=%+v", found, saved)
		}

		app2 := nsgotest.StartApp(t, appWithDataDir(dataDir), caretDisplayEnv(core.OSWindows))
		win2 := openSettingsFromTray(t, app2)
		if !win2.Find("id:settings-show-at-caret").Props.Checked {
			t.Fatal("expected settings-show-at-caret checked after restart")
		}
	})

	t.Run("macOS copy mentions Accessibility", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithDataDir(t.TempDir()), caretDisplayEnv(core.OSMacOS))
		win := openSettingsFromTray(t, app)
		row := win.Find("id:settings-show-at-caret-row")
		if row == nil {
			t.Fatal("expected settings-show-at-caret-row")
		}
		rowText := strings.Join(collectTexts(row), " ")
		if !strings.Contains(rowText, "Accessibility") {
			t.Fatalf("expected macOS row detail to mention Accessibility, got %q", rowText)
		}
		if !strings.Contains(rowText, "mouse pointer") {
			t.Fatalf("expected macOS row detail to mention mouse pointer fallback, got %q", rowText)
		}
	})
}

func TestCaretAnchoredMainPanelFlowAndIsolation(t *testing.T) {
	skipIfUnsupportedTarget(t)

	// Default center-top on 1920x1080 (VisibleFrame 1920x1040):
	// X = (1920-780)/2 = 570, Y = 1080/3 - 520/2 = 100.
	const wantDefX core.Points = 570
	const wantDefY core.Points = 100

	t.Run("disabled setting skips CaretLocator", func(t *testing.T) {
		dataDir := t.TempDir()
		fake := &fakeCaretLocator{rect: clip.CaretRect{X: 100, Y: 150, Width: 2, Height: 20}, ok: true}
		app := nsgotest.StartApp(t, appWithOptions(dataDir, platform.NewPaster(), platform.NewOCR(), platform.NewFocusRestorer(), nil, ui.WithCaretLocator(fake)), caretDisplayEnv(core.OSWindows))

		app.HotKey("alt+v")
		app.Settle()
		if fake.calls != 0 {
			t.Fatalf("expected CaretLocator not called when ShowAtCaret=false, got %d calls", fake.calls)
		}
	})

	t.Run("enabled opens near caret lights restore button and resets to default", func(t *testing.T) {
		dataDir := t.TempDir()
		s := clip.DefaultSettings("alt+v")
		s.ShowAtCaret = true
		seedSettings(t, dataDir, s)

		fake := &fakeCaretLocator{rect: clip.CaretRect{X: 100, Y: 150, Width: 2, Height: 20}, ok: true}
		app := nsgotest.StartApp(t, appWithOptions(dataDir, platform.NewPaster(), platform.NewOCR(), platform.NewFocusRestorer(), nil, ui.WithCaretLocator(fake)), caretDisplayEnv(core.OSWindows))

		app.HotKey("alt+v")
		app.Settle()
		panel := app.Surface("id:main-panel")
		if fake.calls != 1 {
			t.Fatalf("expected 1 CaretLocator call, got %d", fake.calls)
		}
		// Right of caret: X = 100 + 2 + 12 = 114, Y = 150 (ShowAt anchor Y = 150 - 6 = 144).
		showReq, ok := lastWindowRequestOf(panel.Window(), nsgotest.WindowShow)
		if !ok || showReq.AnchorBounds.Origin.X != 114 || showReq.AnchorBounds.Origin.Y != 144 {
			t.Fatalf("expected ShowAt(114, 144), got %+v (ok=%v)", showReq, ok)
		}
		if !panel.Exists("id:restore-size-btn") {
			t.Fatal("expected restore-size-btn visible after caret-anchored open")
		}

		panel.Press("id:restore-size-btn")
		app.Settle()
		req, ok := lastWindowRequestOf(panel.Window(), nsgotest.WindowSetFrame)
		if !ok || req.Frame.X != wantDefX || req.Frame.Y != wantDefY {
			t.Fatalf("expected restore frame (%v, %v), got %+v (ok=%v)", wantDefX, wantDefY, req, ok)
		}
		if panel.Exists("id:restore-size-btn") {
			t.Fatal("expected restore-size-btn hidden after restore")
		}
	})

	t.Run("no caret falls back to mouse pointer and avoids right edge", func(t *testing.T) {
		dataDir := t.TempDir()
		s := clip.DefaultSettings("alt+v")
		s.ShowAtCaret = true
		seedSettings(t, dataDir, s)

		fake := &fakeCaretLocator{ok: false}
		pointer := core.Point{X: 300, Y: 400}
		cursorFn := func(_ *core.Scope, done func(core.Point, bool)) {
			done(pointer, true)
		}
		app := nsgotest.StartApp(t, appWithOptions(
			dataDir,
			platform.NewPaster(),
			platform.NewOCR(),
			platform.NewFocusRestorer(),
			nil,
			ui.WithCaretLocator(fake),
			ui.WithCursorPointFunc(cursorFn),
		), caretDisplayEnv(core.OSWindows))

		// Right of mouse pointer: X = 300 + 12 = 312, Y = 400 (anchor Y = 394).
		app.HotKey("alt+v")
		app.Settle()
		panel := app.Surface("id:main-panel")
		showReq, ok := lastWindowRequestOf(panel.Window(), nsgotest.WindowShow)
		if !ok || showReq.AnchorBounds.Origin.X != 312 || showReq.AnchorBounds.Origin.Y != 394 {
			t.Fatalf("expected mouse-pointer fallback ShowAt(312, 394), got %+v (ok=%v)", showReq, ok)
		}
		if !panel.Exists("id:restore-size-btn") {
			t.Fatal("expected restore-size-btn visible after mouse-pointer fallback open")
		}

		panel.Key("escape")
		app.Settle()

		// Near right edge: X = 1500 -> right overflows (1512 + 780 = 2292 > 1920), flips left: 1500 - 12 - 780 = 708.
		pointer = core.Point{X: 1500, Y: 200}
		app.HotKey("alt+v")
		app.Settle()
		showReq, ok = lastWindowRequestOf(panel.Window(), nsgotest.WindowShow)
		if !ok || showReq.AnchorBounds.Origin.X != 708 || showReq.AnchorBounds.Origin.Y != 194 {
			t.Fatalf("expected mouse-pointer flip left ShowAt(708, 194), got %+v (ok=%v)", showReq, ok)
		}
	})

	t.Run("caret placement does not pollute manual drag memory (Q7)", func(t *testing.T) {
		dataDir := t.TempDir()
		s := clip.DefaultSettings("alt+v")
		s.ShowAtCaret = true
		seedSettings(t, dataDir, s)

		fake := &fakeCaretLocator{rect: clip.CaretRect{X: 100, Y: 150, Width: 2, Height: 20}, ok: true}
		unavailableCursor := func(_ *core.Scope, done func(core.Point, bool)) {
			done(core.Point{}, false)
		}
		app := nsgotest.StartApp(t, appWithOptions(
			dataDir,
			platform.NewPaster(),
			platform.NewOCR(),
			platform.NewFocusRestorer(),
			nil,
			ui.WithCaretLocator(fake),
			ui.WithCursorPointFunc(unavailableCursor),
		), caretDisplayEnv(core.OSWindows))

		// First open: caret present -> opens at (114, 150).
		app.HotKey("alt+v")
		app.Settle()
		panel := app.Surface("id:main-panel")
		panel.Key("escape")
		app.Settle()

		// Second open: no caret AND cursor unavailable -> must fall back to center-top default (570, 100), not (114, 150).
		fake.ok = false
		app.HotKey("alt+v")
		app.Settle()
		showReq, ok := lastWindowRequestOf(panel.Window(), nsgotest.WindowShow)
		if !ok || showReq.AnchorBounds.Origin.X != wantDefX || showReq.AnchorBounds.Origin.Y != wantDefY-6 {
			t.Fatalf("expected fallback ShowAt(%v, %v), got %+v (ok=%v)", wantDefX, wantDefY-6, showReq, ok)
		}
		if panel.Exists("id:restore-size-btn") {
			t.Fatal("expected restore-size-btn hidden after fallback to default position")
		}
	})

	t.Run("user-resized panel drives caret edge avoidance", func(t *testing.T) {
		dataDir := t.TempDir()
		s := clip.DefaultSettings("alt+v")
		s.ShowAtCaret = true
		seedSettings(t, dataDir, s)

		fake := &fakeCaretLocator{rect: clip.CaretRect{X: 1000, Y: 150, Width: 2, Height: 20}, ok: true}
		app := nsgotest.StartApp(t, appWithOptions(dataDir, platform.NewPaster(), platform.NewOCR(), platform.NewFocusRestorer(), nil, ui.WithCaretLocator(fake)), caretDisplayEnv(core.OSWindows))

		// At default width 780, X = 1014 + 780 = 1794 <= 1920 -> fits on RIGHT (1014, 150).
		app.HotKey("alt+v")
		app.Settle()
		panel := app.Surface("id:main-panel")
		showReq, ok := lastWindowRequestOf(panel.Window(), nsgotest.WindowShow)
		if !ok || showReq.AnchorBounds.Origin.X != 1014 {
			t.Fatalf("default width should fit on right (X=1014), got %+v (ok=%v)", showReq, ok)
		}

		// Resize wider by +200 -> width = 980. Now 1014 + 980 = 1994 > 1920 -> must flip LEFT!
		panel.Pan("id:resize-handle-se", core.Point{X: 0, Y: 0}, core.Point{X: 200, Y: 0})
		app.Settle()
		panel.Key("escape")
		app.Settle()

		app.HotKey("alt+v")
		app.Settle()
		showReq, ok = lastWindowRequestOf(panel.Window(), nsgotest.WindowShow)
		// Left of caret: X = 1000 - 12 - 980 = 8, Y = 150 (anchor Y = 144).
		if !ok || showReq.AnchorBounds.Origin.X != 8 || showReq.AnchorBounds.Origin.Y != 144 {
			t.Fatalf("resized width 980 should flip left to ShowAt(8, 144), got %+v (ok=%v)", showReq, ok)
		}
	})

	t.Run("tray click keeps bottom-right and ignores caret", func(t *testing.T) {
		dataDir := t.TempDir()
		s := clip.DefaultSettings("alt+v")
		s.ShowAtCaret = true
		seedSettings(t, dataDir, s)

		fake := &fakeCaretLocator{rect: clip.CaretRect{X: 100, Y: 150, Width: 2, Height: 20}, ok: true}
		app := nsgotest.StartApp(t, appWithOptions(dataDir, platform.NewPaster(), platform.NewOCR(), platform.NewFocusRestorer(), nil, ui.WithCaretLocator(fake)), caretDisplayEnv(core.OSWindows))

		app.ClickTray("index:0", core.MouseButtonLeft)
		app.Settle()
		if fake.calls != 0 {
			t.Fatalf("expected tray click not to call CaretLocator, got %d calls", fake.calls)
		}
		panel := app.Surface("id:main-panel")
		showReq, ok := lastWindowRequestOf(panel.Window(), nsgotest.WindowShow)
		// Bottom-right: X = 1920 - 780 - 12 = 1128, Y = 1040 - 520 - 12 = 508 (anchor Y = 502).
		if !ok || showReq.AnchorBounds.Origin.X != 1128 || showReq.AnchorBounds.Origin.Y != 502 {
			t.Fatalf("expected tray ShowAt(1128, 502), got %+v (ok=%v)", showReq, ok)
		}
	})
}

func collectTexts(v *nsgotest.View) []string {
	if v == nil {
		return nil
	}
	var out []string
	if v.Kind == nsgotest.KindText && v.Text != "" {
		out = append(out, v.Text)
	}
	for _, ch := range v.Children {
		out = append(out, collectTexts(ch)...)
	}
	return out
}
