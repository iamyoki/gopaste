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

func assertAncestorWindowDragOff(t *testing.T, v *nsgotest.View, name string) {
	t.Helper()
	for cur := v; cur != nil; cur = cur.Parent {
		if cur.Props.WindowDrag == core.WindowDragOff {
			return
		}
		if cur.Props.WindowDrag == core.WindowDragOn {
			t.Fatalf("%s resolved WindowDragOn before WindowDragOff", name)
		}
	}
	t.Fatalf("%s has no ancestor with WindowDragOff", name)
}

func TestApplyPromotesClipDoubleClickAndDetailSelectable(t *testing.T) {
	skipIfUnsupportedTarget(t)

	paster := &fakePaster{}
	app := nsgotest.StartApp(t, appWithPaster(t.TempDir(), paster), desktopEnv(core.OSWindows))

	simulateCopy(app, "older-text")
	app.Advance(5 * time.Minute)
	simulateCopy(app, "https://example.com/link")
	app.Advance(2 * time.Second)
	simulateImageCopy(app, makeTestPNG(t, 12, 34, 56))

	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")

	// Image clip renders detail-ocr under WindowDragOff.
	if !panel.Exists("id:detail-ocr") {
		t.Fatal("expected detail-ocr card for image clip")
	}
	assertAncestorWindowDragOff(t, panel.Find("id:detail-ocr"), "detail-ocr")

	// Link clip renders selectable detail-link-text under WindowDragOff.
	panel.Press("id:clip-row-1")
	if !panel.Exists("id:detail-link-text") {
		t.Fatal("expected detail-link-text for link clip")
	}
	linkView := panel.Find("id:detail-link-text")
	if linkView.Props.Selectable != core.SelectableOn {
		t.Fatalf("detail-link-text Selectable = %v, want SelectableOn", linkView.Props.Selectable)
	}
	assertAncestorWindowDragOff(t, linkView, "detail-link-text")

	// Text clip renders selectable detail-body-text under WindowDragOff.
	panel.Press("id:clip-row-2")
	if !panel.Exists("id:detail-body-text") {
		t.Fatal("expected detail-body-text for text clip")
	}
	bodyView := panel.Find("id:detail-body-text")
	if bodyView.Props.Selectable != core.SelectableOn {
		t.Fatalf("detail-body-text Selectable = %v, want SelectableOn", bodyView.Props.Selectable)
	}
	assertAncestorWindowDragOff(t, bodyView, "detail-body-text")

	// Older text clip initially shows "5 min ago".
	if !panel.Exists("text:5 min ago") {
		t.Fatal("expected older-text timestamp to show '5 min ago' before Apply")
	}

	// Primary button is labeled "Apply", not "Paste".
	if !panel.Exists("id:paste-btn >> text:Apply") {
		t.Fatal("expected paste-btn label to contain 'Apply'")
	}
	if panel.Exists("id:paste-btn >> text:Paste") {
		t.Fatal("did not expect paste-btn label to contain 'Paste'")
	}

	// Pressing Apply promotes older-text to clip-row-0 and refreshes its timestamp.
	panel.Press("id:paste-btn")
	if app.Clipboard != "older-text" {
		t.Fatalf("after Apply clipboard = %q, want older-text", app.Clipboard)
	}
	app.Advance(60 * time.Millisecond)
	app.WaitUntil(time.Second, func() bool { return paster.calls.Load() == 1 })

	app.HotKey("alt+v")
	panel = app.Surface("id:main-panel")
	if !panel.Exists("id:clip-row-0 >> text:older-text") {
		t.Fatal("expected Apply to promote older-text to clip-row-0")
	}
	if !panel.Exists("text:Just now") {
		t.Fatal("expected promoted older-text timestamp refreshed to 'Just now'")
	}

	// Double-clicking a row in the left list applies it immediately and promotes it to clip-row-0.
	panel.DoublePress("id:clip-row-2")
	if app.Clipboard != "https://example.com/link" {
		t.Fatalf("after double-click clipboard = %q, want https://example.com/link", app.Clipboard)
	}
	app.Advance(60 * time.Millisecond)
	app.WaitUntil(time.Second, func() bool { return paster.calls.Load() == 2 })

	app.HotKey("alt+v")
	panel = app.Surface("id:main-panel")
	if !panel.Exists("id:clip-row-0 >> text:https://example.com/link") {
		t.Fatal("expected double-click Apply to promote link clip to clip-row-0")
	}
}
