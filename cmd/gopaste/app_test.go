package main

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"gopaste/internal/domain/clip"
	"gopaste/internal/platform"
	"gopaste/internal/storage/bbolt"
	"gopaste/internal/storage/memory"
	"gopaste/internal/ui"
)

// TestMain gives the platform the main thread under nsgo test -target.
func TestMain(m *testing.M) { nsgotest.Main(m) }

func skipIfUnsupportedTarget(t *testing.T) {
	t.Helper()
	if target := nsgotest.Target(); target != "" && target != "macos" && target != "windows" {
		t.Skipf("GoPaste desktop shell targets macOS and Windows, not %s", target)
	}
}

func desktopEnv(os core.OS) nsgotest.Option {
	return nsgotest.Environment(core.Environment{
		OS:        os,
		Idiom:     core.IdiomDesktop,
		Locale:    "en-US",
		Lifecycle: core.LifecycleActive,
	})
}

func simulateCopy(app *nsgotest.App, text string, items ...core.ClipboardItem) {
	app.Clipboard = text
	if len(items) > 0 {
		app.ClipboardItems = items
	} else {
		app.ClipboardItems = nil
	}
	app.ClipboardChangeCount++
	app.Advance(300 * time.Millisecond)
}

func appWithSeededStore(t *testing.T, dataDir string, seeds []clip.Clip, opts ...ui.AppOption) func(*core.Scope) {
	t.Helper()
	store, err := bbolt.Open(dataDir)
	if err != nil {
		t.Fatalf("bbolt.Open: %v", err)
	}
	ctx := context.Background()
	for _, c := range seeds {
		if err := store.Save(ctx, c); err != nil {
			_ = store.Close()
			t.Fatalf("store.Save(%s): %v", c.ID, err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatalf("store.Close: %v", err)
	}
	return func(cx *core.Scope) {
		s, err := bbolt.Open(dataDir)
		if err != nil {
			panic(err)
		}
		cx.Cleanup(func() { _ = s.Close() })

		cb := ui.NewClipboard(cx)
		svc := clip.NewService(clip.ServiceOptions{
			Store:     s,
			Files:     platform.NewFileAccess(),
			Clipboard: cb,
			OCR:       platform.NewOCR(),
			Paster:    platform.NewPaster(),
			Now:       cx.WallTime,
		})
		allOpts := append([]ui.AppOption{
			ui.WithDataDir(dataDir),
			ui.WithClipboard(cb),
			ui.WithFileAccess(platform.NewFileAccess()),
			ui.WithIncognitoStoreFactory(func() clip.Store { return memory.NewStore() }),
			ui.WithDragExportDir(filepath.Join(dataDir, "drag-export")),
		}, opts...)
		ui.NewApp(svc, allOpts...).Mount(cx)
	}
}

func lastWindowAction(reqs []nsgotest.WindowRequest) nsgotest.WindowAction {
	if len(reqs) == 0 {
		return ""
	}
	return reqs[len(reqs)-1].Action
}

func lastWindowRequestOf(reqs []nsgotest.WindowRequest, action nsgotest.WindowAction) (nsgotest.WindowRequest, bool) {
	for _, req := range slices.Backward(reqs) {
		if req.Action == action {
			return req, true
		}
	}
	return nsgotest.WindowRequest{}, false
}

func TestTrayAndHotKeyTogglePanelNoDebounce(t *testing.T) {
	skipIfUnsupportedTarget(t)

	cases := []struct {
		name   string
		os     core.OS
		hotkey string
	}{
		{name: "windows", os: core.OSWindows, hotkey: "alt+v"},
		{name: "macos", os: core.OSMacOS, hotkey: "ctrl+v"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := nsgotest.StartApp(t, App, desktopEnv(tc.os))

			_ = app.Tray("index:0")

			// Rapid consecutive toggles must work immediately with zero debounce.
			app.HotKey(tc.hotkey)
			panel := app.Surface("id:main-panel")
			if !panel.Exists("id:search-input") {
				t.Fatal("expected main panel to render search input after hotkey")
			}
			reqs := panel.Window()
			if act := lastWindowAction(reqs); act != nsgotest.WindowShow && act != nsgotest.WindowOrderFront {
				t.Fatalf("expected panel show/orderFront after first hotkey, got %+v", reqs)
			}

			app.HotKey(tc.hotkey)
			reqs = panel.Window()
			if act := lastWindowAction(reqs); act != nsgotest.WindowHide {
				t.Fatalf("expected panel hide after second hotkey (no debounce), got %+v", reqs)
			}

			app.HotKey(tc.hotkey)
			reqs = panel.Window()
			if act := lastWindowAction(reqs); act != nsgotest.WindowShow && act != nsgotest.WindowOrderFront {
				t.Fatalf("expected panel show/orderFront after rapid third hotkey, got %+v", reqs)
			}
		})
	}
}

func TestV3ShellHidesWindowControlsAndUsesPopoverMaterial(t *testing.T) {
	skipIfUnsupportedTarget(t)

	app := nsgotest.StartApp(t, App, desktopEnv(core.OSWindows))
	app.HotKey("alt+v")
	app.Advance(0)

	panel := app.Surface("id:main-panel")
	if !panel.Exists("id:sidebar-shell") {
		t.Fatal("expected V3 SidebarShell (id:sidebar-shell)")
	}
	if !panel.Exists("id:always-on-top-btn") {
		t.Fatal("expected icon-only always-on-top button in sidebar footer")
	}
	if !panel.Exists("id:more-menu-btn") {
		t.Fatal("expected more menu button in sidebar footer")
	}

	ctrlReq, ok := lastWindowRequestOf(panel.Window(), nsgotest.WindowSetControls)
	if !ok || !ctrlReq.Controls.Hidden {
		t.Fatalf("expected WindowControls Hidden:true, got ok=%v req=%+v", ok, ctrlReq)
	}
	if matReq, ok := lastWindowRequestOf(panel.Window(), nsgotest.WindowSetMaterial); ok {
		if matReq.Material != core.WindowMaterialPopover {
			t.Fatalf("expected WindowMaterialPopover, got %v", matReq.Material)
		}
	}
}

func TestBackgroundCaptureTextLinkAndSkipSensitive(t *testing.T) {
	skipIfUnsupportedTarget(t)

	app := nsgotest.StartApp(t, App, desktopEnv(core.OSWindows))

	simulateCopy(app, "plain note")
	simulateCopy(app, "https://nsgo.dev/docs")

	// Sensitive markers should all be skipped.
	simulateCopy(app, "mac-secret", core.ClipboardItem{
		Representations: []core.ClipboardRepresentation{
			{Type: "public.utf8-plain-text", Data: []byte("mac-secret")},
			{Type: "org.nspasteboard.ConcealedType"},
		},
	})
	simulateCopy(app, "win-excluded", core.ClipboardItem{
		Representations: []core.ClipboardRepresentation{
			{Type: "text/plain", Data: []byte("win-excluded")},
			{Type: "ExcludeClipboardContentFromMonitorProcessing"},
		},
	})
	simulateCopy(app, "win-opt-out", core.ClipboardItem{
		Representations: []core.ClipboardRepresentation{
			{Type: "text/plain", Data: []byte("win-opt-out")},
			{Type: "CanIncludeInClipboardHistory", Data: []byte{0, 0, 0, 0}},
		},
	})
	simulateCopy(app, "win-malformed-opt-out", core.ClipboardItem{
		Representations: []core.ClipboardRepresentation{
			{Type: "text/plain", Data: []byte("win-malformed-opt-out")},
			{Type: "CanIncludeInClipboardHistory", Data: []byte{0x00}},
		},
	})
	simulateCopy(app, "mac-transient", core.ClipboardItem{
		Representations: []core.ClipboardRepresentation{
			{Type: "public.utf8-plain-text", Data: []byte("mac-transient")},
			{Type: "org.nspasteboard.TransientType"},
		},
	})
	simulateCopy(app, "win-viewer-ignore", core.ClipboardItem{
		Representations: []core.ClipboardRepresentation{
			{Type: "text/plain", Data: []byte("win-viewer-ignore")},
			{Type: "Clipboard Viewer Ignore"},
		},
	})

	// Explicit opt-in (DWORD 1) must still be captured.
	simulateCopy(app, "win-allowed", core.ClipboardItem{
		Representations: []core.ClipboardRepresentation{
			{Type: "text/plain", Data: []byte("win-allowed")},
			{Type: "CanIncludeInClipboardHistory", Data: []byte{1, 0, 0, 0}},
		},
	})

	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")

	if !panel.Exists("id:clip-row-0 >> text:win-allowed") {
		t.Fatal("expected win-allowed at clip-row-0")
	}
	if panel.Exists("id:detail-kind-icon") {
		t.Fatal("expected detail-kind-icon removed")
	}
	if !panel.Exists("id:clip-row-1 >> text:https://nsgo.dev/docs") {
		t.Fatal("expected URL at clip-row-1")
	}
	if !panel.Exists("id:clip-row-2 >> text:plain note") {
		t.Fatal("expected plain note at clip-row-2")
	}
	if panel.Exists("id:clip-row-3") {
		t.Fatal("expected sensitive clips to be skipped (no clip-row-3)")
	}

	// Selecting the link row shows the localized Link metadata value and clickable link button.
	panel.Press("id:clip-row-1")
	if !panel.Exists("text:Link") {
		t.Fatalf("expected Link metadata value for link row, texts=%v", panel.Texts())
	}
	if !panel.Exists("id:detail-link") {
		t.Fatal("expected clickable ui.Link (id:detail-link) for Link clip")
	}
	panel.Press("id:detail-link")
	if len(app.OpenedURLs) != 1 || app.OpenedURLs[0] != "https://nsgo.dev/docs" {
		t.Fatalf("OpenedURLs = %v, want [https://nsgo.dev/docs]", app.OpenedURLs)
	}
}

func TestDuplicateCapturePromotesToTopWithoutDuplicates(t *testing.T) {
	skipIfUnsupportedTarget(t)

	app := nsgotest.StartApp(t, App, desktopEnv(core.OSWindows))

	simulateCopy(app, "alpha")
	app.Advance(time.Second)
	simulateCopy(app, "beta")
	app.Advance(time.Second)
	simulateCopy(app, "alpha")

	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")

	if !panel.Exists("id:clip-row-0 >> text:alpha") {
		t.Fatal("expected promoted alpha at clip-row-0")
	}
	if !panel.Exists("id:clip-row-1 >> text:beta") {
		t.Fatal("expected beta at clip-row-1")
	}
	if panel.Exists("id:clip-row-2") {
		t.Fatal("expected no duplicate clip-row-2")
	}
}

func TestMainPanelSelectCopyPasteAndNoEcho(t *testing.T) {
	skipIfUnsupportedTarget(t)

	app := nsgotest.StartApp(t, App, desktopEnv(core.OSWindows))

	simulateCopy(app, "first-item")
	app.Advance(time.Second)
	simulateCopy(app, "second-item")

	// Overwrite clipboard with a sensitive value so Shift+Enter visibly writes second-item back.
	simulateCopy(app, "temp-secret", core.ClipboardItem{
		Representations: []core.ClipboardRepresentation{
			{Type: "text/plain", Data: []byte("temp-secret")},
			{Type: "ExcludeClipboardContentFromMonitorProcessing"},
		},
	})

	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")

	panel.Key("shift+enter")
	if app.Clipboard != "second-item" {
		t.Fatalf("after shift+enter clipboard = %q, want second-item", app.Clipboard)
	}
	if act := lastWindowAction(panel.Window()); act != nsgotest.WindowHide {
		t.Fatalf("expected panel hide after shift+enter, got %v", act)
	}

	// Clicking a row selects it in detail pane; clicking Copy button writes back and hides.
	app.HotKey("alt+v")
	panel = app.Surface("id:main-panel")
	panel.Press("id:clip-row-1")
	if !panel.Exists("id:copy-btn") || !panel.Exists("id:paste-btn") {
		t.Fatal("expected copy-btn and paste-btn in detail footer")
	}
	panel.Press("id:copy-btn")
	if app.Clipboard != "first-item" {
		t.Fatalf("after copy-btn clipboard = %q, want first-item", app.Clipboard)
	}
	if act := lastWindowAction(panel.Window()); act != nsgotest.WindowHide {
		t.Fatalf("expected panel hide after copy-btn, got %v", act)
	}

	// Self-write must not echo first-item back to the top of Clip History.
	app.Advance(500 * time.Millisecond)
	app.HotKey("alt+v")
	panel = app.Surface("id:main-panel")
	if !panel.Exists("id:clip-row-0 >> text:second-item") {
		t.Fatal("expected second-item to stay at clip-row-0 (no self-write echo)")
	}
}

func TestHistoryPersistsAcrossAppRestart(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()

	t.Run("capture before restart", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithDataDir(dataDir), desktopEnv(core.OSWindows))

		simulateCopy(app, "persisted note")
		app.Advance(time.Second)
		simulateCopy(app, "https://example.com/saved")

		app.HotKey("alt+v")
		panel := app.Surface("id:main-panel")
		if !panel.Exists("id:clip-row-0 >> text:https://example.com/saved") {
			t.Fatal("expected saved URL at clip-row-0 before restart")
		}
		if !panel.Exists("id:clip-row-1 >> text:persisted note") {
			t.Fatal("expected persisted note at clip-row-1 before restart")
		}
	})

	t.Run("restore after restart", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithDataDir(dataDir), desktopEnv(core.OSWindows))

		app.HotKey("alt+v")
		panel := app.Surface("id:main-panel")
		if !panel.Exists("id:clip-row-0 >> text:https://example.com/saved") {
			t.Fatal("expected saved URL restored at clip-row-0 after restart")
		}
		if !panel.Exists("id:detail-link") {
			t.Fatal("expected restored link detail for row 0")
		}
		if !panel.Exists("id:clip-row-1 >> text:persisted note") {
			t.Fatal("expected persisted note restored at clip-row-1 after restart")
		}
		panel.Press("id:clip-row-1")
		if got := panel.Find("id:detail-body-text").Text; got != "persisted note" {
			t.Fatalf("expected restored text detail for row 1, got %q", got)
		}
	})
}

func TestDynamicFilterToolbarBilingualSearchAndAutoReset(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	now := time.Now().UTC()
	seeds := []clip.Clip{
		{ID: "t1", Kind: clip.KindText, Hash: "h-t1", Text: "GoPaste architecture notes", Source: "VS Code", CreatedAt: now, UpdatedAt: now},
		{ID: "a1", Kind: clip.KindAudio, Hash: "h-a1", FilePath: `C:\Music\memo.m4a`, FileName: "memo.m4a", FileSize: 1024, Source: "Recorder", CreatedAt: now.Add(-time.Minute), UpdatedAt: now.Add(-time.Minute)},
		{ID: "i1", Kind: clip.KindImage, Hash: "h-i1", FileName: "invoice.png", Source: "Snipaste", OCRText: "电子发票 298元", CreatedAt: now.Add(-2 * time.Minute), UpdatedAt: now.Add(-2 * time.Minute)},
	}

	app := nsgotest.StartApp(t, appWithSeededStore(t, dataDir, seeds), desktopEnv(core.OSWindows))
	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")

	// Only non-empty kinds (plus All) appear in the filter bar.
	for _, present := range []string{"id:filter-all", "id:filter-text", "id:filter-audio", "id:filter-image"} {
		if !panel.Exists(present) {
			t.Fatalf("expected filter button %s to exist", present)
		}
	}
	for _, absent := range []string{"id:filter-link", "id:filter-video", "id:filter-file"} {
		if panel.Exists(absent) {
			t.Fatalf("expected empty kind filter %s to be hidden", absent)
		}
	}

	// Footer shows clip count.
	if got := panel.Find("id:clip-count").Text; got != "3 clips" {
		t.Fatalf("clip-count = %q, want 3 clips", got)
	}

	// Bilingual kind keyword search (ZH "图片" -> image, EN "AUDIO" -> audio, OCR text -> image).
	panel.Type("id:search-input", "图片")
	if !panel.Exists("id:clip-row-0 >> text:电子发票 298元") || panel.Exists("id:clip-row-1") {
		t.Fatalf("ZH kind search '图片' failed, texts=%v", panel.Texts())
	}
	panel.Press("id:search-clear")
	panel.Type("id:search-input", "AUDIO")
	if !panel.Exists("id:clip-row-0 >> text:memo.m4a") || panel.Exists("id:clip-row-1") {
		t.Fatalf("EN kind search 'AUDIO' failed, texts=%v", panel.Texts())
	}
	panel.Press("id:search-clear")
	panel.Type("id:search-input", "电子发票")
	if !panel.Exists("id:clip-row-0 >> text:电子发票 298元") || panel.Exists("id:clip-row-1") {
		t.Fatalf("OCR text search '电子发票' failed, texts=%v", panel.Texts())
	}
	panel.Press("id:search-clear")

	// Filter to Audio, delete the only audio clip -> filter auto-resets to All and hides filter-audio.
	panel.Press("id:filter-audio")
	if !panel.Exists("id:clip-row-0 >> text:memo.m4a") || panel.Exists("id:clip-row-1") {
		t.Fatal("expected only audio clip under filter-audio")
	}
	panel.Press("id:delete-btn")
	if panel.Exists("id:filter-audio") {
		t.Fatal("expected filter-audio to disappear after last audio clip was deleted")
	}
	if got := panel.Find("id:clip-count").Text; got != "2 clips" {
		t.Fatalf("clip-count after delete = %q, want 2 clips", got)
	}
	if !panel.Exists("id:clip-row-0") || !panel.Exists("id:clip-row-1") {
		t.Fatal("expected auto-reset to All showing remaining 2 clips")
	}
}

func TestKeyboardNavigationTypeToSearchAndEsc(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	now := time.Now().UTC()
	seeds := []clip.Clip{
		{ID: "t1", Kind: clip.KindText, Hash: "h-t1", Text: "alpha text", CreatedAt: now, UpdatedAt: now},
		{ID: "l1", Kind: clip.KindLink, Hash: "h-l1", Text: "https://example.com", URL: "https://example.com", CreatedAt: now.Add(-time.Minute), UpdatedAt: now.Add(-time.Minute)},
	}

	app := nsgotest.StartApp(t, appWithSeededStore(t, dataDir, seeds), desktopEnv(core.OSWindows))
	app.HotKey("alt+v")
	app.Advance(0)
	panel := app.Surface("id:main-panel")

	// Opening focuses the selected Clip row rather than search-input, so Space
	// opens Preview Panel and typing moves focus to search-input via
	// FocusOnTyping (including IME composition from the first key).
	if panel.Find("id:search-input").Focused {
		t.Fatal("expected search-input NOT to be auto-focused on panel show")
	}
	if !panel.Find("id:clip-row-0").Props.Selected {
		t.Fatal("expected clip-row-0 to remain selected on panel show")
	}

	// Arrow Down moves selection and blurs search to panel focus root.
	panel.Key("down")
	if panel.Find("id:search-input").Focused {
		t.Fatal("expected search-input to blur on Arrow Down")
	}
	if !panel.Exists("id:detail-link") {
		t.Fatal("after Arrow Down expected link detail selected")
	}

	// Arrow Right cycles visible Clip Kinds (All -> Text).
	panel.Key("right")
	if got := panel.Find("id:clip-count").Text; got != "1 clip" {
		t.Fatalf("after Arrow Right (Text filter) clip-count = %q, want 1 clip", got)
	}

	// Arrow Left cycles back to All.
	panel.Key("left")
	if got := panel.Find("id:clip-count").Text; got != "2 clips" {
		t.Fatalf("after Arrow Left (All filter) clip-count = %q, want 2 clips", got)
	}

	// Typing a printable key while no control is focused hands focus to
	// search-input through FocusOnTyping and lands the key in the field.
	panel.Key("a")
	if !panel.Find("id:search-input").Focused {
		t.Fatal("expected search-input to refocus on typing a printable char")
	}
	if got := panel.Find("id:search-input").Text; got != "a" {
		t.Fatalf("search-input text = %q, want 'a'", got)
	}

	// Esc first clears query without hiding panel.
	panel.Key("escape")
	if got := panel.Find("id:search-input").Text; got != "" {
		t.Fatalf("after first Esc search-input = %q, want empty", got)
	}
	if act := lastWindowAction(panel.Window()); act == nsgotest.WindowHide {
		t.Fatal("expected first Esc with non-empty query NOT to hide panel")
	}

	// Second Esc with empty query hides panel.
	panel.Key("escape")
	if act := lastWindowAction(panel.Window()); act != nsgotest.WindowHide {
		t.Fatalf("expected second Esc with empty query to hide panel, got %v", act)
	}

	// Backspace when panel focused removes last char and refocuses search input.
	app.HotKey("alt+v")
	app.Advance(0)
	panel = app.Surface("id:main-panel")
	panel.Type("id:search-input", "al")
	panel.Key("down")
	panel.Key("backspace")
	if !panel.Find("id:search-input").Focused {
		t.Fatal("expected search-input to refocus on backspace")
	}
	if got := panel.Find("id:search-input").Text; got != "a" {
		t.Fatalf("after backspace search-input = %q, want 'a'", got)
	}
}

func TestPinTogglePersistsAcrossRestartAndClearConfirmKeepsPinned(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	now := time.Now().UTC()
	seeds := []clip.Clip{
		{ID: "c1", Kind: clip.KindText, Hash: "h-c1", Text: "newest unpinned", CreatedAt: now, UpdatedAt: now},
		{ID: "c2", Kind: clip.KindText, Hash: "h-c2", Text: "older clip to pin", CreatedAt: now.Add(-time.Minute), UpdatedAt: now.Add(-time.Minute)},
	}

	t.Run("pin and clear with cancel then confirm", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithSeededStore(t, dataDir, seeds), desktopEnv(core.OSWindows))
		app.HotKey("alt+v")
		panel := app.Surface("id:main-panel")

		// Pin the second row -> promotes immediately above unpinned clips.
		panel.Press("id:pin-btn-1")
		if !panel.Exists("id:clip-row-0 >> text:older clip to pin") {
			t.Fatal("expected pinned clip to sort first at clip-row-0")
		}

		// Clear All moved to bottom of Settings window and clears ALL clips (including pinned).
		panel.Press("id:more-menu-btn")
		if panel.Exists("id:menu-clear") {
			t.Fatal("expected menu-clear removed from ... menu")
		}
		panel.Press("id:menu-settings")
		settingsWin := app.Surface("id:settings-window")
		settingsWin.Press("id:settings-delete-menu-btn")
		settingsWin.Press("id:delete-range-all")
		if !settingsWin.Exists("id:delete-confirm-btn") {
			t.Fatal("expected confirm dialog after pressing Delete -> All")
		}
		settingsWin.Press("id:delete-cancel-btn")
		if got := panel.Find("id:clip-count").Text; got != "2 clips" {
			t.Fatalf("after canceling clear clip-count = %q, want 2 clips", got)
		}
	})

	t.Run("pinned state persists after restart", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithSeededStore(t, dataDir, nil), desktopEnv(core.OSWindows))
		app.HotKey("alt+v")
		panel := app.Surface("id:main-panel")
		if !panel.Exists("id:clip-row-0 >> text:older clip to pin") {
			t.Fatal("expected pinned clip restored after restart")
		}
		if got := panel.Find("id:clip-count").Text; got != "2 clips" {
			t.Fatalf("clip-count after restart = %q, want 2 clips", got)
		}

		// Confirm Delete -> All removes ALL clips including pinned.
		panel.Press("id:more-menu-btn")
		panel.Press("id:menu-settings")
		settingsWin := app.Surface("id:settings-window")
		settingsWin.Press("id:settings-delete-menu-btn")
		settingsWin.Press("id:delete-range-all")
		settingsWin.Press("id:delete-confirm-btn")
		if got := panel.Find("id:clip-count").Text; got != "0 clips" {
			t.Fatalf("after confirming clear all clip-count = %q, want 0 clips", got)
		}
	})
}

func TestAlwaysOnTopSyncsWithTrayAndGuardsBlurHide(t *testing.T) {
	skipIfUnsupportedTarget(t)

	app := nsgotest.StartApp(t, App, desktopEnv(core.OSWindows))
	app.HotKey("alt+v")
	app.Advance(0)
	panel := app.Surface("id:main-panel")

	// Hide first while active, then transition to inactive, then open -> untracked guard must NOT hide on show!
	app.HotKey("alt+v") // hide
	app.SetEnvironment(core.Environment{
		OS:        core.OSWindows,
		Idiom:     core.IdiomDesktop,
		Locale:    "en-US",
		Lifecycle: core.LifecycleInactive,
	})
	app.HotKey("alt+v") // show while lifecycle is already inactive
	if act := lastWindowAction(panel.Window()); act == nsgotest.WindowHide {
		t.Fatal("expected panel NOT to immediately hide when opened while already inactive")
	}

	// Active -> Inactive hides normally when alwaysOnTop is off and menu is closed.
	app.SetEnvironment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, Locale: "en-US", Lifecycle: core.LifecycleActive})
	app.SetEnvironment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, Locale: "en-US", Lifecycle: core.LifecycleInactive})
	if act := lastWindowAction(panel.Window()); act != nsgotest.WindowHide {
		t.Fatalf("expected blur-hide on Active->Inactive transition, got %v", act)
	}

	// Reopen, toggle alwaysOnTop via footer icon button -> sets WindowLevelFloating & prevents blur-hide.
	app.HotKey("alt+v")
	app.SetEnvironment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, Locale: "en-US", Lifecycle: core.LifecycleActive})
	panel.Press("id:always-on-top-btn")
	if lvl, ok := lastWindowRequestOf(panel.Window(), nsgotest.WindowSetLevel); !ok || lvl.Level != core.WindowLevelFloating {
		t.Fatalf("expected WindowLevelFloating after always-on-top toggle, got ok=%v req=%+v", ok, lvl)
	}
	app.SetEnvironment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, Locale: "en-US", Lifecycle: core.LifecycleInactive})
	if act := lastWindowAction(panel.Window()); act == nsgotest.WindowHide {
		t.Fatal("expected panel NOT to blur-hide when alwaysOnTop is enabled")
	}

	// Tray menu reflects checked state and can toggle it back to normal.
	app.ClickTray("index:0", core.MouseButtonRight)
	var foundChecked bool
	for _, it := range app.PopupMenu {
		if strings.Contains(it.Label, "Always on top") {
			foundChecked = it.Checkable && it.Checked
		}
	}
	if !foundChecked {
		t.Fatalf("expected tray menu 'Always on top' to be checked, got %+v", app.PopupMenu)
	}
	app.ChoosePopup("Always on top")
	if lvl, ok := lastWindowRequestOf(panel.Window(), nsgotest.WindowSetLevel); !ok || lvl.Level != core.WindowLevelNormal {
		t.Fatalf("expected WindowLevelNormal after toggling off via tray menu, got ok=%v req=%+v", ok, lvl)
	}

	// Open ... menu -> blur-hide must pause while menu is open.
	app.SetEnvironment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, Locale: "en-US", Lifecycle: core.LifecycleActive})
	panel.Press("id:more-menu-btn")
	app.SetEnvironment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, Locale: "en-US", Lifecycle: core.LifecycleInactive})
	if act := lastWindowAction(panel.Window()); act == nsgotest.WindowHide {
		t.Fatal("expected panel NOT to blur-hide while menu is open")
	}
}

func TestMenuSyncAndSettingsHooks(t *testing.T) {
	skipIfUnsupportedTarget(t)

	var syncCalls, settingsCalls int
	dataDir := t.TempDir()
	app := nsgotest.StartApp(t, appWithSeededStore(t, dataDir, nil,
		ui.WithOnSync(func() { syncCalls++ }),
		ui.WithOnSettings(func() { settingsCalls++ }),
	), desktopEnv(core.OSWindows))

	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")

	// menu-sync must be removed from the ... menu and externalized as footer-sync-btn.
	panel.Press("id:more-menu-btn")
	if panel.Exists("id:menu-sync") {
		t.Fatal("expected menu-sync removed from ... menu")
	}
	panel.Press("id:menu-settings")
	if settingsCalls != 1 {
		t.Fatalf("settingsCalls = %d, want 1", settingsCalls)
	}

	panel.Press("id:footer-sync-btn")
	if syncCalls != 1 {
		t.Fatalf("syncCalls = %d, want 1", syncCalls)
	}
}

func TestMainPanelMenuHasNoQuitItemAndSourceCapturedFromFrontmost(t *testing.T) {
	skipIfUnsupportedTarget(t)

	env := nsgotest.Environment(core.Environment{
		OS:                  core.OSWindows,
		Idiom:               core.IdiomDesktop,
		Locale:              "en-US",
		Lifecycle:           core.LifecycleActive,
		CanReadFrontmostApp: true,
		FrontmostApp:        core.FrontmostAppInfo{ID: "com.microsoft.VSCode", Name: "VS Code"},
	})
	app := nsgotest.StartApp(t, App, env)

	simulateCopy(app, "from editor")
	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")

	if strings.Contains(panel.Find("id:detail-header-meta").Text, "VS Code") {
		t.Fatalf("expected detail header time to omit Source name, got %q", panel.Find("id:detail-header-meta").Text)
	}
	if !panel.Exists("text:VS Code") {
		t.Fatalf("expected Source 'VS Code' in detail metadata section, texts=%v", panel.Texts())
	}

	panel.Press("id:more-menu-btn")
	if panel.Exists("id:menu-quit") {
		t.Fatal("expected main panel ... menu NOT to contain menu-quit (Quit stays in tray menu)")
	}
}

func TestDetailPaneOmitsLiteralImageLabelAndUnconfiguredOCRStaysSilent(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	img := makeTestPNG(t, 10, 80, 120)
	app := nsgotest.StartApp(t, appWithOCR(dataDir, nil), desktopEnv(core.OSWindows))

	simulateImageCopy(app, img)
	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")

	if panel.Exists("id:detail-ocr-status >> text:OCR failed") {
		t.Fatalf("expected unconfigured OCR to emit no error spam, got %q", panel.Find("id:detail-ocr-status").Text)
	}
	// Only the sidebar row preview fallback may show "image"; the detail pane omits any literal "image" code block.
	var imageTextCount int
	for _, txt := range panel.Texts() {
		if txt == "image" {
			imageTextCount++
		}
	}
	if imageTextCount > 1 {
		t.Fatalf("expected no literal 'image' code block in detail pane (only row preview fallback), count=%d texts=%v", imageTextCount, panel.Texts())
	}
}

func TestMainPanelEmptyStateRendersOnceAndRowAccessibleName(t *testing.T) {
	skipIfUnsupportedTarget(t)

	now := time.Now().UTC()

	t.Run("empty and no-match copy appears once", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithDataDir(t.TempDir()), desktopEnv(core.OSWindows))
		app.HotKey("alt+v")
		app.Advance(0)
		panel := app.Surface("id:main-panel")

		count := func(want string) int {
			n := 0
			for _, txt := range panel.Texts() {
				if txt == want {
					n++
				}
			}
			return n
		}
		if got := count("Copy something to see it here."); got != 1 {
			t.Fatalf("empty history message count = %d, want 1 (texts=%v)", got, panel.Texts())
		}
		panel.Type("id:search-input", "no-such-clip")
		if got := count("No matching clips"); got != 1 {
			t.Fatalf("no-match message count = %d, want 1 (texts=%v)", got, panel.Texts())
		}
	})

	t.Run("clip row accessible name includes source, kind, and preview", func(t *testing.T) {
		seeds := []clip.Clip{
			{ID: "t1", Kind: clip.KindText, Hash: "h-t1", Text: "plain clipboard note", Source: "VS Code", CreatedAt: now, UpdatedAt: now},
		}
		app := nsgotest.StartApp(t, appWithSeededStore(t, t.TempDir(), seeds), desktopEnv(core.OSWindows))
		app.HotKey("alt+v")
		app.Advance(0)
		panel := app.Surface("id:main-panel")

		want := "VS Code · Text · plain clipboard note"
		if got := panel.Find("id:clip-row-0").Props.Label; got != want {
			t.Fatalf("clip-row-0 Label = %q, want %q", got, want)
		}
	})
}

func TestRowPreviewAccentColorsLinksAndFilesBlue(t *testing.T) {
	skipIfUnsupportedTarget(t)

	now := time.Now().UTC()
	seeds := []clip.Clip{
		{ID: "t1", Kind: clip.KindText, Hash: "h-t1", Text: "plain text preview", CreatedAt: now, UpdatedAt: now},
		{ID: "l1", Kind: clip.KindLink, Hash: "h-l1", Text: "https://example.com/docs", URL: "https://example.com/docs", CreatedAt: now.Add(-time.Second), UpdatedAt: now.Add(-time.Second)},
		{ID: "f1", Kind: clip.KindFile, Hash: "h-f1", FilePath: `C:\tmp\report.pdf`, FileName: "report.pdf", CreatedAt: now.Add(-2 * time.Second), UpdatedAt: now.Add(-2 * time.Second)},
		{ID: "i1", Kind: clip.KindImage, Hash: "h-i1", FilePath: `C:\tmp\shot.png`, FileName: "shot.png", OCRText: "file backed image text", CreatedAt: now.Add(-3 * time.Second), UpdatedAt: now.Add(-3 * time.Second)},
		{ID: "i2", Kind: clip.KindImage, Hash: "h-i2", OCRText: "embedded screenshot ocr", CreatedAt: now.Add(-4 * time.Second), UpdatedAt: now.Add(-4 * time.Second)},
	}
	app := nsgotest.StartApp(t, appWithSeededStore(t, t.TempDir(), seeds), desktopEnv(core.OSWindows))
	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")

	isBlue := func(v *nsgotest.View) bool {
		if v == nil {
			return false
		}
		r, _, b, _ := v.TextStyle.Color.Components()
		return b > r
	}
	if !isBlue(panel.Find("id:clip-row-1 >> text:https://example.com/docs")) {
		t.Fatal("expected link row preview to use link blue")
	}
	if !isBlue(panel.Find("id:clip-row-2 >> text:report.pdf")) {
		t.Fatal("expected file row preview to use link blue")
	}
	if isBlue(panel.Find("id:clip-ocr-text-3")) {
		t.Fatal("expected file-path-backed image OCR preview to keep muted ink")
	}
	if isBlue(panel.Find("id:clip-row-0 >> text:plain text preview")) {
		t.Fatal("expected plain text row preview to keep body ink")
	}
	if isBlue(panel.Find("id:clip-ocr-text-4")) {
		t.Fatal("expected embedded image OCR preview to keep muted ink")
	}
}

func TestSearchArrowKeysYieldWhenQueryNonEmpty(t *testing.T) {
	skipIfUnsupportedTarget(t)

	now := time.Now().UTC()
	seeds := []clip.Clip{
		{ID: "t1", Kind: clip.KindText, Hash: "h-t1", Text: "alpha text", CreatedAt: now, UpdatedAt: now},
		{ID: "l1", Kind: clip.KindLink, Hash: "h-l1", Text: "https://example.com", URL: "https://example.com", CreatedAt: now.Add(-time.Minute), UpdatedAt: now.Add(-time.Minute)},
	}
	app := nsgotest.StartApp(t, appWithSeededStore(t, t.TempDir(), seeds), desktopEnv(core.OSWindows))
	app.HotKey("alt+v")
	app.Advance(0)
	panel := app.Surface("id:main-panel")

	// Empty focused search: Right blurs and cycles to the next visible Kind.
	panel.Key("right")
	if panel.Find("id:search-input").Focused {
		t.Fatal("expected Right on empty focused search to blur to panel")
	}
	if got := panel.Find("id:clip-count").Text; got != "1 clip" {
		t.Fatalf("after Right on empty search clip-count = %q, want 1 clip", got)
	}
	panel.Key("left")
	if got := panel.Find("id:clip-count").Text; got != "2 clips" {
		t.Fatalf("after Left clip-count = %q, want 2 clips", got)
	}

	// Non-empty focused search: arrows stay in the field and never blur or cycle.
	panel.Press("id:search-input")
	if !panel.Find("id:search-input").Focused {
		t.Fatal("expected clicking search-input to focus it")
	}
	panel.Type("id:search-input", "https")
	panel.Key("right")
	panel.Key("left")
	if !panel.Find("id:search-input").Focused {
		t.Fatal("expected Left/Right in non-empty search to keep focus in the field")
	}
	if got := panel.Find("id:search-input").Text; got != "https" {
		t.Fatalf("search text after Left/Right = %q, want %q", got, "https")
	}
}

func TestClipListVirtualizesLongHistory(t *testing.T) {
	skipIfUnsupportedTarget(t)

	now := time.Now().UTC()
	seeds := make([]clip.Clip, 0, 200)
	for i := range 200 {
		seeds = append(seeds, clip.Clip{
			ID:        "v" + strconv.Itoa(i),
			Kind:      clip.KindText,
			Hash:      "hv" + strconv.Itoa(i),
			Text:      "virtualized clip " + strconv.Itoa(i),
			CreatedAt: now.Add(-time.Duration(i) * time.Second),
			UpdatedAt: now.Add(-time.Duration(i) * time.Second),
		})
	}
	app := nsgotest.StartApp(t, appWithSeededStore(t, t.TempDir(), seeds), desktopEnv(core.OSWindows))
	app.HotKey("alt+v")
	app.Advance(0)
	panel := app.Surface("id:main-panel")

	if !panel.Exists("id:clip-row-0") {
		t.Fatal("expected first clip row to be mounted")
	}
	if panel.Exists("id:clip-row-199") {
		t.Fatal("expected far-off clip rows to stay unmounted (core.List virtualization)")
	}
	mounted := 0
	var walk func(*nsgotest.View)
	walk = func(v *nsgotest.View) {
		if v == nil {
			return
		}
		if id := v.Props.TestID; strings.HasPrefix(id, "clip-row-") {
			mounted++
		}
		for _, ch := range v.Children {
			walk(ch)
		}
	}
	walk(panel.Find("id:clip-list"))
	if mounted == 0 || mounted >= 40 {
		t.Fatalf("mounted %d clip rows for a 200-Clip history, want a bounded virtualized window", mounted)
	}
}

func TestAlwaysOnTopPreservesSelectionOnNewCapture(t *testing.T) {
	skipIfUnsupportedTarget(t)

	app := nsgotest.StartApp(t, appWithDataDir(t.TempDir()), desktopEnv(core.OSWindows))
	simulateCopy(app, "older-reading")
	app.Advance(time.Second)
	simulateCopy(app, "newer-top")

	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")
	panel.Press("id:always-on-top-btn")
	panel.Press("id:clip-row-1") // select older-reading

	// Capturing a new clip while Always-on-Top is open must NOT jump selection away.
	simulateCopy(app, "latest-bg")
	if !panel.Exists("id:clip-row-0 >> text:latest-bg") {
		t.Fatal("expected latest-bg at row 0")
	}
	app.Clipboard = "sentinel"
	panel.Press("id:copy-btn")
	if app.Clipboard != "older-reading" {
		t.Fatalf("expected selection preserved on 'older-reading', copied %q", app.Clipboard)
	}
}

func TestSemanticColorsRestyleOnAppearanceAndAccentChange(t *testing.T) {
	skipIfUnsupportedTarget(t)

	now := time.Now().UTC()
	seeds := []clip.Clip{
		{ID: "l1", Kind: clip.KindLink, Hash: "h-l1", Text: "https://example.com/theme", URL: "https://example.com/theme", CreatedAt: now, UpdatedAt: now},
	}
	app := nsgotest.StartApp(t, appWithSeededStore(t, t.TempDir(), seeds), desktopEnv(core.OSWindows))
	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")

	// Open Preview Panel on the link clip so both windows are live simultaneously.
	panel.Press("id:clip-row-0")
	panel.Key("space")
	preview := app.Surface("id:preview-panel")
	if preview == nil {
		t.Fatal("expected preview-panel to open")
	}

	lightCount := panel.Find("id:clip-count").TextStyle.Color
	lightPasteBg := panel.Find("id:paste-btn").Style.Background
	lightPreviewBg := preview.Find("id:preview-panel").Style.Background
	lightPreviewLink := preview.Find("id:preview-link >> text:https://example.com/theme").TextStyle.Color

	// Switch to Dark mode in place without reopening either surface.
	app.SetEnvironment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, Dark: true})
	darkCount := panel.Find("id:clip-count").TextStyle.Color
	darkPreviewBg := preview.Find("id:preview-panel").Style.Background
	darkPreviewLink := preview.Find("id:preview-link >> text:https://example.com/theme").TextStyle.Color

	if darkCount == lightCount {
		t.Fatalf("expected clip-count color to restyle in dark mode, stayed %v", darkCount)
	}
	if darkPreviewBg == lightPreviewBg {
		t.Fatalf("expected preview-panel background to restyle in dark mode, stayed %v", darkPreviewBg)
	}
	if darkPreviewLink == lightPreviewLink {
		t.Fatalf("expected preview-link color to restyle in dark mode, stayed %v", darkPreviewLink)
	}

	// Switch system accent color in place.
	customAccent := core.RGB(0xff3b30)
	app.SetAccentColor(customAccent)
	accentPasteBg := panel.Find("id:paste-btn").Style.Background
	accentPreviewLink := preview.Find("id:preview-link >> text:https://example.com/theme").TextStyle.Color
	if accentPasteBg == lightPasteBg || accentPasteBg != customAccent {
		t.Fatalf("expected paste-btn background to follow accent %v, got %v (was %v)", customAccent, accentPasteBg, lightPasteBg)
	}
	if accentPreviewLink != customAccent {
		t.Fatalf("expected preview-link color to follow accent %v, got %v", customAccent, accentPreviewLink)
	}
}
