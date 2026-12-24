package main

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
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
		OS:     os,
		Idiom:  core.IdiomDesktop,
		Locale: "en-US",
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

func TestTrayAndHotKeyTogglePanel(t *testing.T) {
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

			app.HotKey(tc.hotkey)
			panel := app.Surface("id:main-panel")
			if !panel.Exists("id:search-input") {
				t.Fatal("expected main panel to render search input after hotkey")
			}
			reqs := panel.Window()
			if len(reqs) == 0 || (reqs[len(reqs)-1].Action != nsgotest.WindowShow && reqs[len(reqs)-1].Action != nsgotest.WindowOrderFront) {
				t.Fatalf("expected panel show/orderFront after first hotkey, got %+v", reqs)
			}

			app.HotKey(tc.hotkey)
			reqs = panel.Window()
			if len(reqs) == 0 || reqs[len(reqs)-1].Action != nsgotest.WindowHide {
				t.Fatalf("expected panel hide after second hotkey, got %+v", reqs)
			}
		})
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
	if got := panel.Find("id:clip-kind-0").Text; got != "Text" {
		t.Fatalf("clip-kind-0 = %q, want Text", got)
	}
	if !panel.Exists("id:clip-row-1 >> text:https://nsgo.dev/docs") {
		t.Fatal("expected URL at clip-row-1")
	}
	if got := panel.Find("id:clip-kind-1").Text; got != "Links" {
		t.Fatalf("clip-kind-1 = %q, want Links", got)
	}
	if !panel.Exists("id:clip-row-2 >> text:plain note") {
		t.Fatal("expected plain note at clip-row-2")
	}
	if got := panel.Find("id:clip-kind-2").Text; got != "Text" {
		t.Fatalf("clip-kind-2 = %q, want Text", got)
	}
	if panel.Exists("id:clip-row-3") {
		t.Fatal("expected sensitive clips to be skipped (no clip-row-3)")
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

func TestMainPanelClickAndShiftEnterWriteBackAndHide(t *testing.T) {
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
	reqs := panel.Window()
	if len(reqs) == 0 || reqs[len(reqs)-1].Action != nsgotest.WindowHide {
		t.Fatalf("expected panel hide after shift+enter, got %+v", reqs)
	}

	app.HotKey("alt+v")
	panel = app.Surface("id:main-panel")
	panel.Press("id:clip-row-1")
	if app.Clipboard != "first-item" {
		t.Fatalf("after click clipboard = %q, want first-item", app.Clipboard)
	}
	reqs = panel.Window()
	if len(reqs) == 0 || reqs[len(reqs)-1].Action != nsgotest.WindowHide {
		t.Fatalf("expected panel hide after row click, got %+v", reqs)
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
		if got := panel.Find("id:clip-kind-0").Text; got != "Links" {
			t.Fatalf("restored clip-kind-0 = %q, want Links", got)
		}
		if !panel.Exists("id:clip-row-1 >> text:persisted note") {
			t.Fatal("expected persisted note restored at clip-row-1 after restart")
		}
		if got := panel.Find("id:clip-kind-1").Text; got != "Text" {
			t.Fatalf("restored clip-kind-1 = %q, want Text", got)
		}
	})
}
