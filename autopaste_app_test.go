package main

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"gopaste/internal/platform"
)

type fakePaster struct {
	calls atomic.Int32
	err   error
}

func (p *fakePaster) Paste(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p.calls.Add(1)
	return p.err
}

func lastSurfaceWindowAction(panel *nsgotest.Surface) nsgotest.WindowAction {
	return lastWindowAction(panel.Window())
}

func TestAutoPasteViaEnterAndButtonWritesBackHidesAndCallsPaster(t *testing.T) {
	skipIfUnsupportedTarget(t)

	paster := &fakePaster{}
	app := nsgotest.StartApp(t, appWithPaster(t.TempDir(), paster), desktopEnv(core.OSWindows))

	simulateCopy(app, "first-clip")
	app.Advance(time.Second)
	simulateCopy(app, "second-clip")

	// Overwrite clipboard with a sensitive value so write-back is observable.
	simulateCopy(app, "temp-secret", core.ClipboardItem{
		Representations: []core.ClipboardRepresentation{
			{Type: "text/plain", Data: []byte("temp-secret")},
			{Type: "ExcludeClipboardContentFromMonitorProcessing"},
		},
	})

	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")

	panel.Key("enter")
	if app.Clipboard != "second-clip" {
		t.Fatalf("after enter clipboard = %q, want second-clip", app.Clipboard)
	}
	if got := lastSurfaceWindowAction(panel); got != nsgotest.WindowHide {
		t.Fatalf("after enter window action = %q, want %q", got, nsgotest.WindowHide)
	}
	if got := paster.calls.Load(); got != 0 {
		t.Fatalf("expected Auto-Paste to wait for focus return before calling Paster, got %d calls immediately", got)
	}

	app.Advance(60 * time.Millisecond)
	app.WaitUntil(time.Second, func() bool { return paster.calls.Load() == 1 })

	// Overwrite again and trigger Auto-Paste via the Paste button.
	simulateCopy(app, "temp-secret-2", core.ClipboardItem{
		Representations: []core.ClipboardRepresentation{
			{Type: "text/plain", Data: []byte("temp-secret-2")},
			{Type: "ExcludeClipboardContentFromMonitorProcessing"},
		},
	})

	app.HotKey("alt+v")
	panel = app.Surface("id:main-panel")
	panel.Press("id:paste-btn")
	if app.Clipboard != "second-clip" {
		t.Fatalf("after paste button clipboard = %q, want second-clip", app.Clipboard)
	}
	if got := lastSurfaceWindowAction(panel); got != nsgotest.WindowHide {
		t.Fatalf("after paste button window action = %q, want %q", got, nsgotest.WindowHide)
	}

	app.Advance(60 * time.Millisecond)
	app.WaitUntil(time.Second, func() bool { return paster.calls.Load() == 2 })

	// Self-write must not echo second-clip back over history order.
	app.Advance(500 * time.Millisecond)
	app.HotKey("alt+v")
	panel = app.Surface("id:main-panel")
	if !panel.Exists("id:clip-row-0 >> text:second-clip") {
		t.Fatal("expected second-clip at clip-row-0")
	}
	if !panel.Exists("id:clip-row-1 >> text:first-clip") {
		t.Fatal("expected first-clip at clip-row-1")
	}
}

func TestCopyOnlyViaShiftEnterAndButtonNeverCallsPaster(t *testing.T) {
	skipIfUnsupportedTarget(t)

	paster := &fakePaster{}
	app := nsgotest.StartApp(t, appWithPaster(t.TempDir(), paster), desktopEnv(core.OSWindows))

	simulateCopy(app, "copy-target")
	overwriteSensitive := func(val string) {
		simulateCopy(app, val, core.ClipboardItem{
			Representations: []core.ClipboardRepresentation{
				{Type: "text/plain", Data: []byte(val)},
				{Type: "ExcludeClipboardContentFromMonitorProcessing"},
			},
		})
	}

	// Default (alwaysOnTop off): Shift+Enter writes back, hides, never pastes.
	overwriteSensitive("secret-1")
	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")
	panel.Key("shift+enter")
	if app.Clipboard != "copy-target" {
		t.Fatalf("after shift+enter clipboard = %q, want copy-target", app.Clipboard)
	}
	if got := lastSurfaceWindowAction(panel); got != nsgotest.WindowHide {
		t.Fatalf("after shift+enter window action = %q, want %q", got, nsgotest.WindowHide)
	}
	app.Advance(200 * time.Millisecond)
	if got := paster.calls.Load(); got != 0 {
		t.Fatalf("shift+enter called Paster %d times, want 0", got)
	}

	// Default (alwaysOnTop off): Copy button writes back, hides, never pastes.
	overwriteSensitive("secret-2")
	app.HotKey("alt+v")
	panel = app.Surface("id:main-panel")
	panel.Press("id:copy-btn")
	if app.Clipboard != "copy-target" {
		t.Fatalf("after copy button clipboard = %q, want copy-target", app.Clipboard)
	}
	if got := lastSurfaceWindowAction(panel); got != nsgotest.WindowHide {
		t.Fatalf("after copy button window action = %q, want %q", got, nsgotest.WindowHide)
	}
	app.Advance(200 * time.Millisecond)
	if got := paster.calls.Load(); got != 0 {
		t.Fatalf("copy button called Paster %d times, want 0", got)
	}

	// With alwaysOnTop enabled: Copy keeps the main panel visible.
	app.HotKey("alt+v")
	panel = app.Surface("id:main-panel")
	panel.Press("id:always-on-top-btn")

	overwriteSensitive("secret-3")
	panel.Key("shift+enter")
	if app.Clipboard != "copy-target" {
		t.Fatalf("with alwaysOnTop shift+enter clipboard = %q, want copy-target", app.Clipboard)
	}
	if got := lastSurfaceWindowAction(panel); got == nsgotest.WindowHide {
		t.Fatal("expected panel to stay visible on shift+enter when alwaysOnTop is enabled")
	}

	overwriteSensitive("secret-4")
	panel.Press("id:copy-btn")
	if app.Clipboard != "copy-target" {
		t.Fatalf("with alwaysOnTop copy button clipboard = %q, want copy-target", app.Clipboard)
	}
	if got := lastSurfaceWindowAction(panel); got == nsgotest.WindowHide {
		t.Fatal("expected panel to stay visible on copy button when alwaysOnTop is enabled")
	}

	app.Advance(200 * time.Millisecond)
	if got := paster.calls.Load(); got != 0 {
		t.Fatalf("copy-only with alwaysOnTop called Paster %d times, want 0", got)
	}

	// Even with alwaysOnTop enabled, Enter (Auto-Paste) hides to yield focus and invokes Paster.
	overwriteSensitive("secret-5")
	panel.Key("enter")
	if app.Clipboard != "copy-target" {
		t.Fatalf("with alwaysOnTop enter clipboard = %q, want copy-target", app.Clipboard)
	}
	if got := lastSurfaceWindowAction(panel); got != nsgotest.WindowHide {
		t.Fatalf("with alwaysOnTop enter window action = %q, want %q", got, nsgotest.WindowHide)
	}
	app.Advance(60 * time.Millisecond)
	app.WaitUntil(time.Second, func() bool { return paster.calls.Load() == 1 })
}

func TestAutoPasteAccessibilityDeniedDegradesGracefully(t *testing.T) {
	skipIfUnsupportedTarget(t)

	paster := &fakePaster{err: platform.ErrAccessibilityDenied}
	app := nsgotest.StartApp(t, appWithPaster(t.TempDir(), paster), desktopEnv(core.OSMacOS))

	simulateCopy(app, "mac-clip")
	simulateCopy(app, "mac-temp-secret", core.ClipboardItem{
		Representations: []core.ClipboardRepresentation{
			{Type: "public.utf8-plain-text", Data: []byte("mac-temp-secret")},
			{Type: "org.nspasteboard.ConcealedType"},
		},
	})

	app.HotKey("ctrl+v")
	panel := app.Surface("id:main-panel")
	if panel.Exists("id:accessibility-banner") {
		t.Fatal("expected accessibility banner to be hidden before permission denial")
	}

	panel.Key("enter")
	if app.Clipboard != "mac-clip" {
		t.Fatalf("after denied Auto-Paste clipboard = %q, want mac-clip", app.Clipboard)
	}
	if got := lastSurfaceWindowAction(panel); got != nsgotest.WindowHide {
		t.Fatalf("after denied Auto-Paste window action = %q, want %q", got, nsgotest.WindowHide)
	}

	app.Advance(60 * time.Millisecond)
	app.WaitUntil(time.Second, func() bool { return paster.calls.Load() == 1 })

	// Reopening the panel shows the non-blocking banner with Settings jump and Dismiss.
	app.HotKey("ctrl+v")
	panel = app.Surface("id:main-panel")
	if !panel.Exists("id:accessibility-banner") {
		t.Fatal("expected accessibility banner to appear after ErrAccessibilityDenied")
	}

	panel.Press("id:open-accessibility-settings")
	found := false
	for _, p := range app.PermissionSettings {
		if p == core.PermissionAccessibility {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("PermissionSettings = %v, want %v", app.PermissionSettings, core.PermissionAccessibility)
	}

	panel.Press("id:dismiss-accessibility-banner")
	if panel.Exists("id:accessibility-banner") {
		t.Fatal("expected accessibility banner to hide after dismiss")
	}
}

func TestAutoPasteNonAccessibilityErrorShowsBanner(t *testing.T) {
	skipIfUnsupportedTarget(t)

	paster := &fakePaster{err: errors.New("SendInput denied by UIPI")}
	app := nsgotest.StartApp(t, appWithPaster(t.TempDir(), paster), desktopEnv(core.OSWindows))

	simulateCopy(app, "elevated-target")
	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")

	panel.Key("enter")
	app.Advance(60 * time.Millisecond)
	app.WaitUntil(time.Second, func() bool { return paster.calls.Load() == 1 })

	app.HotKey("alt+v")
	panel = app.Surface("id:main-panel")
	if !panel.Exists("id:paste-error-banner") {
		t.Fatal("expected non-accessibility paste error banner to appear")
	}
	panel.Press("id:dismiss-paste-error-banner")
	if panel.Exists("id:paste-error-banner") {
		t.Fatal("expected paste error banner hidden after dismiss")
	}
}
