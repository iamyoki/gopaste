package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"gopaste/internal/platform"
)

type fakeFocusRestorer struct {
	captureCalls atomic.Int32
	restoreCalls atomic.Int32
	restoreOK    bool
	onEvent      func(event string)
}

func (f *fakeFocusRestorer) Capture() {
	f.captureCalls.Add(1)
	if f.onEvent != nil {
		f.onEvent("capture")
	}
}

func (f *fakeFocusRestorer) Restore() bool {
	f.restoreCalls.Add(1)
	if f.onEvent != nil {
		f.onEvent("restore")
	}
	return f.restoreOK
}

type fakePaster struct {
	calls   atomic.Int32
	err     error
	onPaste func()
}

func (p *fakePaster) Paste(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p.calls.Add(1)
	if p.onPaste != nil {
		p.onPaste()
	}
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
	focus := &fakeFocusRestorer{restoreOK: true}
	app := nsgotest.StartApp(t, appWithPasterAndFocus(t.TempDir(), paster, focus), desktopEnv(core.OSWindows))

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

	// With alwaysOnTop enabled, Enter (Auto-Paste) keeps Main Panel visible,
	// restores focus to the previous window, and invokes Paster.
	overwriteSensitive("secret-5")
	panel.Key("enter")
	if app.Clipboard != "copy-target" {
		t.Fatalf("with alwaysOnTop enter clipboard = %q, want copy-target", app.Clipboard)
	}
	if got := lastSurfaceWindowAction(panel); got == nsgotest.WindowHide {
		t.Fatal("expected panel to stay visible on enter when alwaysOnTop is enabled")
	}
	if got := focus.restoreCalls.Load(); got != 1 {
		t.Fatalf("with alwaysOnTop enter focus.Restore calls = %d, want 1", got)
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
		t.Fatal("expected no inline accessibility banner")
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
	app.Settle()
	if len(app.Notifications) == 0 {
		t.Fatal("expected accessibility notification after ErrAccessibilityDenied")
	}
	n := app.Notifications[len(app.Notifications)-1]
	if !strings.Contains(n.Title, "Accessibility permission needed") {
		t.Fatalf("notification title = %q", n.Title)
	}

	// Red dot badge on the More button guides to Settings → System → Accessibility.
	app.HotKey("ctrl+v")
	panel = app.Surface("id:main-panel")
	if !panel.Exists("id:more-menu-badge") {
		t.Fatal("expected red dot badge on More button when accessibility is denied")
	}

	// Notification action opens the macOS permission settings page.
	app.ChooseNotificationAction("accessibility:missing", "open-settings", "")
	app.Settle()
	found := slices.Contains(app.PermissionSettings, core.PermissionAccessibility)
	if !found {
		t.Fatalf("PermissionSettings = %v, want %v", app.PermissionSettings, core.PermissionAccessibility)
	}
}

func TestAutoPasteNonAccessibilityErrorNotifies(t *testing.T) {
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
	if panel.Exists("id:paste-error-banner") {
		t.Fatal("expected no inline paste error banner")
	}
	if len(app.Notifications) == 0 {
		t.Fatal("expected a system notification for generic paste failure")
	}
	n := app.Notifications[len(app.Notifications)-1]
	if !strings.Contains(n.Title, "Apply failed") {
		t.Fatalf("notification title = %q", n.Title)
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

	// Link clip renders a clickable ui.Link detail item under WindowDragOff.
	panel.Press("id:clip-row-1")
	if !panel.Exists("id:detail-link") {
		t.Fatal("expected clickable detail-link for link clip")
	}
	assertAncestorWindowDragOff(t, panel.Find("id:detail-link"), "detail-link")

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

	// Default PromoteOnApply is false: pressing Apply leaves order and timestamp untouched.
	panel.Press("id:paste-btn")
	if app.Clipboard != "older-text" {
		t.Fatalf("after Apply clipboard = %q, want older-text", app.Clipboard)
	}
	app.Advance(60 * time.Millisecond)
	app.WaitUntil(time.Second, func() bool { return paster.calls.Load() == 1 })

	app.HotKey("alt+v")
	panel = app.Surface("id:main-panel")
	if !panel.Exists("id:clip-row-2 >> text:older-text") {
		t.Fatal("expected Apply with PromoteOnApply off to keep older-text at clip-row-2")
	}

	// Enable "Move to top on Apply" in Settings.
	panel.Press("id:more-menu-btn")
	panel.Press("id:menu-settings")
	settingsWin := app.Surface("id:settings-window")
	settingsWin.Press("id:settings-promote-on-apply")
	settingsWin.Window()

	app.HotKey("alt+v")
	panel = app.Surface("id:main-panel")
	panel.Press("id:clip-row-2")
	panel.Press("id:paste-btn")
	if app.Clipboard != "older-text" {
		t.Fatalf("after Apply with PromoteOnApply on clipboard = %q, want older-text", app.Clipboard)
	}
	app.Advance(60 * time.Millisecond)
	app.WaitUntil(time.Second, func() bool { return paster.calls.Load() == 2 })

	app.HotKey("alt+v")
	panel = app.Surface("id:main-panel")
	if !panel.Exists("id:clip-row-0 >> text:older-text") {
		t.Fatal("expected Apply with PromoteOnApply on to promote older-text to clip-row-0")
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
	app.WaitUntil(time.Second, func() bool { return paster.calls.Load() == 3 })

	app.HotKey("alt+v")
	panel = app.Surface("id:main-panel")
	if !panel.Exists("id:clip-row-0 >> text:https://example.com/link") {
		t.Fatal("expected double-click Apply to promote link clip to clip-row-0")
	}
}

func TestAutoPasteAlwaysOnTopRestoresFocusAndKeepsPanelsVisible(t *testing.T) {
	skipIfUnsupportedTarget(t)

	var events []string
	focus := &fakeFocusRestorer{
		restoreOK: true,
		onEvent: func(ev string) {
			events = append(events, ev)
		},
	}
	paster := &fakePaster{
		onPaste: func() {
			events = append(events, "paste")
		},
	}

	app := nsgotest.StartApp(t, appWithPasterAndFocus(t.TempDir(), paster, focus), desktopEnv(core.OSWindows))

	simulateCopy(app, "older-aot")
	app.Advance(5 * time.Minute)
	simulateCopy(app, "newer-aot")

	// Open via hotkey: focus must be captured before taking focus.
	app.HotKey("alt+v")
	if got := focus.captureCalls.Load(); got != 1 {
		t.Fatalf("captureCalls after hotkey open = %d, want 1", got)
	}
	panel := app.Surface("id:main-panel")
	panel.Press("id:always-on-top-btn")

	// Open Preview Panel as well to verify both panels stay visible on Apply.
	panel.Key("down")
	panel.Key("space")
	preview := app.Surface("id:preview-panel")
	if !preview.Exists("id:preview-panel") {
		t.Fatal("expected preview panel to open")
	}

	app.Clipboard = "sentinel"
	panel.Press("id:paste-btn")
	if app.Clipboard != "older-aot" {
		t.Fatalf("clipboard = %q, want older-aot", app.Clipboard)
	}
	if !panel.Exists("id:clip-row-1 >> text:older-aot") {
		t.Fatal("expected older-aot to remain at clip-row-1 by default (PromoteOnApply off)")
	}
	if got := lastSurfaceWindowAction(panel); got == nsgotest.WindowHide {
		t.Fatal("expected Main Panel to stay visible on Apply with alwaysOnTop")
	}
	if got := lastSurfaceWindowAction(preview); got != nsgotest.WindowHide {
		t.Fatalf("expected Preview Panel to close on Apply, got %q", got)
	}
	if got := focus.restoreCalls.Load(); got != 1 {
		t.Fatalf("restoreCalls = %d, want 1", got)
	}
	if got := paster.calls.Load(); got != 0 {
		t.Fatalf("expected Auto-Paste to wait autoPasteDelay before calling Paster, got %d", got)
	}

	app.Advance(60 * time.Millisecond)
	app.WaitUntil(time.Second, func() bool { return paster.calls.Load() == 1 })

	wantEvents := []string{"capture", "restore", "paste"}
	if len(events) != len(wantEvents) {
		t.Fatalf("events = %v, want %v", events, wantEvents)
	}
	for i := range wantEvents {
		if events[i] != wantEvents[i] {
			t.Fatalf("events = %v, want %v", events, wantEvents)
		}
	}

	// Closing Main Panel and reopening from tray also captures focus.
	app.HotKey("alt+v") // hide
	app.ClickTray("index:0", core.MouseButtonLeft)
	if got := focus.captureCalls.Load(); got != 2 {
		t.Fatalf("captureCalls after tray open = %d, want 2", got)
	}
}

func TestAutoPasteAlwaysOnTopSkipsPasteWhenFocusRestoreFails(t *testing.T) {
	skipIfUnsupportedTarget(t)

	focus := &fakeFocusRestorer{restoreOK: false}
	paster := &fakePaster{}
	app := nsgotest.StartApp(t, appWithPasterAndFocus(t.TempDir(), paster, focus), desktopEnv(core.OSWindows))

	simulateCopy(app, "older-safe")
	app.Advance(time.Second)
	simulateCopy(app, "newer-safe")

	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")
	panel.Press("id:always-on-top-btn")
	panel.Key("down") // select older-safe

	app.Clipboard = "sentinel"
	panel.Key("enter")
	if app.Clipboard != "older-safe" {
		t.Fatalf("clipboard = %q, want older-safe", app.Clipboard)
	}
	if !panel.Exists("id:clip-row-1 >> text:older-safe") {
		t.Fatal("expected older-safe to remain at clip-row-1 by default (PromoteOnApply off)")
	}
	if got := lastSurfaceWindowAction(panel); got == nsgotest.WindowHide {
		t.Fatal("expected Main Panel to remain visible when focus restore fails")
	}
	if got := focus.restoreCalls.Load(); got != 1 {
		t.Fatalf("restoreCalls = %d, want 1", got)
	}

	app.Advance(200 * time.Millisecond)
	if got := paster.calls.Load(); got != 0 {
		t.Fatalf("expected Paster NOT to be called when focus restore fails, got %d calls", got)
	}
}

func TestAutoPasteAlwaysOnTopWithoutFocusRestorerSkipsPaste(t *testing.T) {
	skipIfUnsupportedTarget(t)

	paster := &fakePaster{}
	app := nsgotest.StartApp(t, appWithPasterAndFocus(t.TempDir(), paster, nil), desktopEnv(core.OSWindows))

	simulateCopy(app, "safe-copy-only")
	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")
	panel.Press("id:always-on-top-btn")

	app.Clipboard = "sentinel"
	panel.Press("id:paste-btn")
	if app.Clipboard != "safe-copy-only" {
		t.Fatalf("clipboard = %q, want safe-copy-only", app.Clipboard)
	}
	if got := lastSurfaceWindowAction(panel); got == nsgotest.WindowHide {
		t.Fatal("expected Main Panel to remain visible without focus restorer")
	}

	app.Advance(200 * time.Millisecond)
	if got := paster.calls.Load(); got != 0 {
		t.Fatalf("expected Paster NOT to be called without focus restorer, got %d calls", got)
	}
}

func TestAutoPasteAlwaysOnTopRecapturesFocusOnDeactivateAndCancelsQuickReturn(t *testing.T) {
	skipIfUnsupportedTarget(t)

	focus := &fakeFocusRestorer{restoreOK: true}
	paster := &fakePaster{}
	env := func(lc core.Lifecycle) core.Environment {
		return core.Environment{
			OS:        core.OSWindows,
			Idiom:     core.IdiomDesktop,
			Locale:    "en-US",
			Lifecycle: lc,
		}
	}

	app := nsgotest.StartApp(t, appWithPasterAndFocus(t.TempDir(), paster, focus), nsgotest.Environment(env(core.LifecycleActive)))
	app.HotKey("alt+v")
	if got := focus.captureCalls.Load(); got != 1 {
		t.Fatalf("initial captureCalls = %d, want 1", got)
	}

	panel := app.Surface("id:main-panel")
	panel.Press("id:always-on-top-btn")

	// Quick Active -> Inactive -> Active inside the 80ms delay cancels the pending capture.
	app.SetEnvironment(env(core.LifecycleInactive))
	app.Advance(30 * time.Millisecond)
	if got := focus.captureCalls.Load(); got != 1 {
		t.Fatalf("captureCalls before delay elapsed = %d, want 1", got)
	}
	app.SetEnvironment(env(core.LifecycleActive))
	app.Advance(100 * time.Millisecond)
	if got := focus.captureCalls.Load(); got != 1 {
		t.Fatalf("captureCalls after quick return to Active = %d, want 1 (cancelled)", got)
	}

	// Sustained Active -> Inactive while pinned captures the newly foregrounded app.
	app.SetEnvironment(env(core.LifecycleInactive))
	app.Advance(100 * time.Millisecond)
	if got := focus.captureCalls.Load(); got != 2 {
		t.Fatalf("captureCalls after sustained deactivation = %d, want 2", got)
	}

	// Staying Inactive continues polling so switching App B -> App C updates target.
	app.Advance(200 * time.Millisecond)
	if got := focus.captureCalls.Load(); got < 3 {
		t.Fatalf("captureCalls after continued inactive polling = %d, want >= 3", got)
	}

	// Hiding the panel while a capture timer is pending cancels it.
	prevCalls := focus.captureCalls.Load()
	app.SetEnvironment(env(core.LifecycleActive))
	app.SetEnvironment(env(core.LifecycleInactive))
	app.Advance(30 * time.Millisecond)
	app.HotKey("alt+v") // hide
	app.Advance(250 * time.Millisecond)
	if got := focus.captureCalls.Load(); got != prevCalls {
		t.Fatalf("captureCalls after hiding before delay = %d, want %d (cancelled)", got, prevCalls)
	}
}

type fakeElevatedFocusRestorer struct {
	fakeFocusRestorer
	elevated bool
}

func (f *fakeElevatedFocusRestorer) IsTargetElevated() bool { return f.elevated }

func TestApplyElevatedTargetSkipsPasterAndNotifies(t *testing.T) {
	skipIfUnsupportedTarget(t)

	focus := &fakeElevatedFocusRestorer{
		restoreOK: true,
		elevated:  true,
	}
	paster := &fakePaster{}
	app := nsgotest.StartApp(t, appWithPasterAndFocus(t.TempDir(), paster, focus), desktopEnv(core.OSWindows))

	simulateCopy(app, "admin-target-text")
	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")
	panel.Press("id:always-on-top-btn")

	app.Clipboard = "sentinel"
	panel.Press("id:paste-btn")
	if app.Clipboard != "admin-target-text" {
		t.Fatalf("clipboard = %q, want admin-target-text", app.Clipboard)
	}
	if panel.Exists("id:paste-error-banner") {
		t.Fatal("expected no inline paste error banner")
	}
	app.Settle()
	found := false
	for _, n := range app.Notifications {
		if strings.Contains(n.Title, "Copied — paste manually") &&
			strings.Contains(n.Body, "administrator") &&
			strings.Contains(n.Body, "paste it manually") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected elevated target notification, got %+v", app.Notifications)
	}
	app.Advance(200 * time.Millisecond)
	if got := paster.calls.Load(); got != 0 {
		t.Fatalf("expected Paster NOT to be called for elevated target, got %d", got)
	}
}

func TestApplyPromoteOnApplyAlwaysOnTopKeepsSelectionAtOldIndex(t *testing.T) {
	skipIfUnsupportedTarget(t)

	focus := &fakeFocusRestorer{restoreOK: true}
	paster := &fakePaster{}
	app := nsgotest.StartApp(t, appWithPasterAndFocus(t.TempDir(), paster, focus), desktopEnv(core.OSWindows))

	simulateCopy(app, "item-a")
	app.Advance(time.Second)
	simulateCopy(app, "item-b")
	app.Advance(time.Second)
	simulateCopy(app, "item-c")

	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")
	panel.Press("id:more-menu-btn")
	panel.Press("id:menu-settings")
	settingsWin := app.Surface("id:settings-window")
	settingsWin.Press("id:settings-promote-on-apply")

	app.HotKey("alt+v")
	panel = app.Surface("id:main-panel")
	panel.Press("id:always-on-top-btn")
	// List order is [item-c (0), item-b (1), item-a (2)]. Select and Apply item-a (idx 2).
	panel.Press("id:clip-row-2")
	panel.Press("id:paste-btn")
	app.Advance(60 * time.Millisecond)
	app.WaitUntil(time.Second, func() bool { return paster.calls.Load() == 1 })

	// After promotion list is [item-a (0), item-c (1), item-b (2)].
	// Option A keeps selection at idx 2 (item-b) instead of jumping to idx 0.
	if !panel.Exists("id:clip-row-0 >> text:item-a") {
		t.Fatal("expected item-a promoted to clip-row-0")
	}
	if !panel.Exists("id:clip-row-2 >> text:item-b") {
		t.Fatal("expected item-b shifted into clip-row-2")
	}
	if got := panel.Find("id:detail-body-text").Text; got != "item-b" {
		t.Fatalf("expected selection to stay at old index (item-b) when Always on Top, got %q", got)
	}
}

func TestApplyKeepFocusOnApplyUnpinnedStaysOpenAndRefocuses(t *testing.T) {
	skipIfUnsupportedTarget(t)

	focus := &fakeFocusRestorer{restoreOK: true}
	paster := &fakePaster{}
	app := nsgotest.StartApp(t, appWithPasterAndFocus(t.TempDir(), paster, focus), desktopEnv(core.OSWindows))

	simulateCopy(app, "keep-focus-clip")
	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")
	panel.Press("id:more-menu-btn")
	panel.Press("id:menu-settings")
	settingsWin := app.Surface("id:settings-window")
	settingsWin.Press("id:settings-keep-focus-on-apply")
	settingsWin.Close()

	// Unpinned mode with KeepFocusOnApply on: Apply must keep Main Panel open,
	// avoid blur-hide while focus briefly visits target app, paste, and refocus.
	app.Clipboard = "sentinel"
	beforeActions := len(panel.Window())
	panel.Press("id:paste-btn")
	if app.Clipboard != "keep-focus-clip" {
		t.Fatalf("clipboard = %q, want keep-focus-clip", app.Clipboard)
	}
	for _, req := range panel.Window()[beforeActions:] {
		if req.Action == nsgotest.WindowHide {
			t.Fatalf("expected Main Panel NOT to hide on Apply when KeepFocusOnApply is enabled, got %+v", panel.Window()[beforeActions:])
		}
	}
	if got := focus.restoreCalls.Load(); got != 1 {
		t.Fatalf("restoreCalls = %d, want 1", got)
	}
	sawFloating := false
	for _, req := range panel.Window()[beforeActions:] {
		if req.Action == nsgotest.WindowSetLevel && req.Level == core.WindowLevelFloating {
			sawFloating = true
		}
	}
	if !sawFloating {
		t.Fatalf("expected Main Panel temporarily lifted to WindowLevelFloating during KeepFocusOnApply handoff, got %+v", panel.Window()[beforeActions:])
	}
	app.Advance(60 * time.Millisecond)
	app.WaitUntil(time.Second, func() bool { return paster.calls.Load() == 1 })
	app.Advance(60 * time.Millisecond)
	app.WaitUntil(time.Second, func() bool {
		orderFrontIdx, backToNormalIdx := -1, -1
		for i, req := range panel.Window()[beforeActions:] {
			if req.Action == nsgotest.WindowOrderFront {
				orderFrontIdx = i
			}
			if req.Action == nsgotest.WindowSetLevel && req.Level == core.WindowLevelNormal {
				backToNormalIdx = i
			}
		}
		return orderFrontIdx >= 0 && backToNormalIdx > orderFrontIdx
	})
}
