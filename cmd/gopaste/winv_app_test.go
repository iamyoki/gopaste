package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"gopaste/internal/domain/clip"
	"gopaste/internal/platform"
	"gopaste/internal/storage/bbolt"
	"gopaste/internal/ui"
)

type fakeReservedShortcutGrabber struct {
	mu           sync.Mutex
	grabCalls    int
	lastShortcut string
	fail         bool
	releaseCalls int
	trigger      func()
}

func (f *fakeReservedShortcutGrabber) Grab(shortcut string, onTrigger func()) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.grabCalls++
	f.lastShortcut = shortcut
	if f.fail || f.trigger != nil {
		return false
	}
	f.trigger = onTrigger
	return true
}

func (f *fakeReservedShortcutGrabber) Release() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.trigger = nil
	f.releaseCalls++
}

func (f *fakeReservedShortcutGrabber) fire() {
	f.mu.Lock()
	fn := f.trigger
	f.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (f *fakeReservedShortcutGrabber) snapshot() (grabCalls, releaseCalls int, shortcut string, active bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.grabCalls, f.releaseCalls, f.lastShortcut, f.trigger != nil
}

type failingSaveSettingsStore struct {
	clip.SettingsStore
	mu       sync.Mutex
	failNext bool
	err      error
}

func (s *failingSaveSettingsStore) setFail(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failNext = on
}

func (s *failingSaveSettingsStore) SaveSettings(ctx context.Context, prefs clip.Settings) error {
	s.mu.Lock()
	fail := s.failNext
	err := s.err
	s.mu.Unlock()
	if fail {
		return err
	}
	return s.SettingsStore.SaveSettings(ctx, prefs)
}

func withWinVGrabber(dataDir string, g clip.ReservedShortcutGrabber) func(*core.Scope) {
	return appWithOptions(
		dataDir,
		platform.NewPaster(),
		platform.NewOCR(),
		platform.NewFocusRestorer(),
		nil,
		ui.WithReservedShortcutGrabber(g),
	)
}

func TestSettingsWinVTakeOverToggleAndCustomHotkeyPreserved(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()

	t.Run("enables takeover, grays recorder, toggles panel, and restores custom hotkey", func(t *testing.T) {
		grabber := &fakeReservedShortcutGrabber{}
		app := nsgotest.StartApp(t, withWinVGrabber(dataDir, grabber), desktopEnv(core.OSWindows))

		win := openSettingsFromTray(t, app)
		if !win.Exists("id:settings-takeover-winv") {
			t.Fatal("expected take-over Win+V switch on Windows")
		}
		if win.Find("id:settings-takeover-winv").Props.Checked {
			t.Fatal("expected take-over Win+V switch off by default")
		}
		if win.Find("id:settings-hotkey-recorder").Props.Disabled {
			t.Fatal("expected hotkey recorder enabled before takeover")
		}

		// Save a custom hotkey first; takeover must preserve it.
		win.Press("id:settings-hotkey-recorder")
		win.Key("ctrl+shift+k")
		app.Settle()
		if grabCalls, _, _, _ := grabber.snapshot(); grabCalls != 0 {
			t.Fatalf("expected grabber unused for normal hotkey, got %d Grab calls", grabCalls)
		}

		win.Press("id:settings-takeover-winv")
		app.Settle()

		grabCalls, _, shortcut, active := grabber.snapshot()
		if grabCalls != 1 || shortcut != clip.WinVShortcut || !active {
			t.Fatalf("expected one active Grab(%q), got calls=%d shortcut=%q active=%v", clip.WinVShortcut, grabCalls, shortcut, active)
		}
		if !win.Find("id:settings-takeover-winv").Props.Checked {
			t.Fatal("expected take-over Win+V switch checked")
		}
		recorder := win.Find("id:settings-hotkey-recorder")
		if !recorder.Props.Disabled {
			t.Fatal("expected hotkey recorder disabled while Win+V is taken over")
		}
		if got := win.Find("id:settings-hotkey-recorder-text").Text; got != "Win+V" {
			t.Fatalf("expected recorder to show Win+V, got %q", got)
		}
		if win.Exists("id:settings-hotkey-reset") {
			t.Fatal("expected reset button hidden while Win+V is taken over")
		}
		if win.Exists("id:settings-winv-error") {
			t.Fatalf("unexpected Win+V error: %q", win.Find("id:settings-winv-error").Text)
		}

		// Reserved shortcut triggers the Main Panel toggle.
		grabber.fire()
		app.Settle()
		panel := app.Surface("id:main-panel")
		if !panel.Exists("id:search-input") {
			t.Fatal("expected Win+V grabber callback to show main panel")
		}
		grabber.fire()
		app.Settle()
		if act := lastWindowAction(panel.Window()); act != nsgotest.WindowHide {
			t.Fatalf("expected Win+V grabber callback to hide main panel, got %v", act)
		}

		// Turning takeover off releases the grabber and restores the custom shortcut.
		win.Press("id:settings-takeover-winv")
		app.Settle()
		if _, releases, _, active := grabber.snapshot(); releases == 0 || active {
			t.Fatalf("expected Release when turning takeover off, got releases=%d active=%v", releases, active)
		}
		if win.Find("id:settings-takeover-winv").Props.Checked {
			t.Fatal("expected take-over Win+V switch unchecked")
		}
		if win.Find("id:settings-hotkey-recorder").Props.Disabled {
			t.Fatal("expected hotkey recorder enabled again after releasing Win+V")
		}
		if got := win.Find("id:settings-hotkey-recorder-text").Text; got == "Win+V" {
			t.Fatal("expected recorder no longer showing Win+V")
		}
		app.HotKey("ctrl+shift+k")
		if act := lastWindowAction(app.Surface("id:main-panel").Window()); act != nsgotest.WindowShow && act != nsgotest.WindowOrderFront {
			t.Fatalf("expected preserved custom hotkey ctrl+shift+k to show main panel, got %v", act)
		}
	})
}

func TestSettingsWinVTakeOverPersistsAcrossRestartAndReleasesOnClose(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()

	var firstGrabber *fakeReservedShortcutGrabber
	t.Run("enable takeover", func(t *testing.T) {
		firstGrabber = &fakeReservedShortcutGrabber{}
		app := nsgotest.StartApp(t, withWinVGrabber(dataDir, firstGrabber), desktopEnv(core.OSWindows))
		win := openSettingsFromTray(t, app)
		win.Press("id:settings-takeover-winv")
		app.Settle()
		if !win.Find("id:settings-takeover-winv").Props.Checked {
			t.Fatal("expected take-over Win+V switch checked")
		}
		if grabCalls, _, _, active := firstGrabber.snapshot(); grabCalls != 1 || !active {
			t.Fatalf("expected one active Grab call, got calls=%d active=%v", grabCalls, active)
		}
	})
	if _, releases, _, active := firstGrabber.snapshot(); releases == 0 || active {
		t.Fatalf("expected cx.Cleanup to release grabber on app teardown, got releases=%d active=%v", releases, active)
	}

	t.Run("restart grabs on startup", func(t *testing.T) {
		grabber := &fakeReservedShortcutGrabber{}
		app := nsgotest.StartApp(t, withWinVGrabber(dataDir, grabber), desktopEnv(core.OSWindows))

		if grabCalls, _, _, active := grabber.snapshot(); grabCalls != 1 || !active {
			t.Fatalf("expected startup Grab for persisted takeover, got calls=%d active=%v", grabCalls, active)
		}
		win := openSettingsFromTray(t, app)
		if !win.Find("id:settings-takeover-winv").Props.Checked {
			t.Fatal("expected take-over Win+V switch restored on restart")
		}
		if !win.Find("id:settings-hotkey-recorder").Props.Disabled {
			t.Fatal("expected recorder disabled after restart")
		}
		if got := win.Find("id:settings-hotkey-recorder-text").Text; got != "Win+V" {
			t.Fatalf("expected recorder showing Win+V after restart, got %q", got)
		}
		if win.Exists("id:settings-hotkey-reset") {
			t.Fatal("expected reset button hidden after restart")
		}
		if win.Exists("id:settings-winv-error") {
			t.Fatalf("unexpected Win+V error after restart: %q", win.Find("id:settings-winv-error").Text)
		}
		grabber.fire()
		app.Settle()
		if !app.Surface("id:main-panel").Exists("id:search-input") {
			t.Fatal("expected persisted Win+V takeover to toggle main panel after restart")
		}
	})
}

func TestSettingsWinVStartupFailureClearsFlagAndRestoresHotkey(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	store, err := bbolt.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	prefs := clip.DefaultSettings("ctrl+shift+k")
	prefs.TakeOverWinV = true
	if err := store.SaveSettings(context.Background(), prefs); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	t.Run("startup failure clears flag and restores hotkey", func(t *testing.T) {
		grabber := &fakeReservedShortcutGrabber{fail: true}
		app := nsgotest.StartApp(t, withWinVGrabber(dataDir, grabber), desktopEnv(core.OSWindows))
		win := openSettingsFromTray(t, app)

		if win.Find("id:settings-takeover-winv").Props.Checked {
			t.Fatal("expected take-over switch cleared after startup Grab failure")
		}
		if !win.Exists("id:settings-winv-error") {
			t.Fatal("expected inline error after startup Win+V takeover failure")
		}
		if win.Find("id:settings-hotkey-recorder").Props.Disabled {
			t.Fatal("expected hotkey recorder enabled after startup takeover failure")
		}
		app.HotKey("ctrl+shift+k")
		if act := lastWindowAction(app.Surface("id:main-panel").Window()); act != nsgotest.WindowShow && act != nsgotest.WindowOrderFront {
			t.Fatalf("expected saved shortcut ctrl+shift+k restored after startup failure, got %v", act)
		}
	})

	// Verify persisted flag was cleared (app scope has closed bbolt).
	store, err = bbolt.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	saved, ok, err := store.LoadSettings(context.Background())
	if err != nil || !ok {
		t.Fatalf("expected persisted settings after fallback, ok=%v err=%v", ok, err)
	}
	if saved.TakeOverWinV {
		t.Fatal("expected TakeOverWinV persisted as false after startup failure")
	}
}

func TestSettingsWinVPersistFailureRollsBackUIState(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	grabber := &fakeReservedShortcutGrabber{}
	var storeWrap *failingSaveSettingsStore

	mount := func(cx *core.Scope) {
		store, err := bbolt.Open(dataDir)
		if err != nil {
			panic(err)
		}
		cx.Cleanup(func() { _ = store.Close() })
		storeWrap = &failingSaveSettingsStore{
			SettingsStore: store,
			err:           errors.New("disk full"),
		}
		cb := ui.NewClipboard(cx)
		svc := clip.NewService(clip.ServiceOptions{
			Store:     store,
			Files:     platform.NewFileAccess(),
			Clipboard: cb,
			OCR:       platform.NewOCR(),
			Paster:    platform.NewPaster(),
			Now:       cx.WallTime,
		})
		ui.NewApp(svc,
			ui.WithClipboard(cb),
			ui.WithSettingsStore(storeWrap),
			ui.WithReservedShortcutGrabber(grabber),
		).Mount(cx)
	}

	app := nsgotest.StartApp(t, mount, desktopEnv(core.OSWindows))
	win := openSettingsFromTray(t, app)

	// Enable fails on persist: switch must stay OFF and grabber must be released.
	storeWrap.setFail(true)
	win.Press("id:settings-takeover-winv")
	app.Settle()
	if win.Find("id:settings-takeover-winv").Props.Checked {
		t.Fatal("expected switch to stay off when enabling persist fails")
	}
	if _, releases, _, active := grabber.snapshot(); releases == 0 || active {
		t.Fatalf("expected grabber released when enabling persist fails, releases=%d active=%v", releases, active)
	}
	if win.Find("id:settings-hotkey-recorder").Props.Disabled {
		t.Fatal("expected recorder to stay enabled when enabling persist fails")
	}
	if !win.Exists("id:settings-winv-error") || !strings.Contains(win.Find("id:settings-winv-error").Text, "disk full") {
		t.Fatalf("expected persist error shown, exists=%v", win.Exists("id:settings-winv-error"))
	}

	// Enable succeeds once persistence recovers.
	storeWrap.setFail(false)
	win.Press("id:settings-takeover-winv")
	app.Settle()
	if !win.Find("id:settings-takeover-winv").Props.Checked {
		t.Fatal("expected switch checked after persist succeeds")
	}

	// Disable fails on persist: switch must stay ON and grabber must remain active.
	storeWrap.setFail(true)
	win.Press("id:settings-takeover-winv")
	app.Settle()
	if !win.Find("id:settings-takeover-winv").Props.Checked {
		t.Fatal("expected switch to stay on when disabling persist fails")
	}
	if _, _, _, active := grabber.snapshot(); !active {
		t.Fatal("expected grabber to remain active when disabling persist fails")
	}
	if !win.Find("id:settings-hotkey-recorder").Props.Disabled {
		t.Fatal("expected recorder to stay disabled when disabling persist fails")
	}
	if !win.Exists("id:settings-winv-error") || !strings.Contains(win.Find("id:settings-winv-error").Text, "disk full") {
		t.Fatalf("expected persist error shown on disable failure, exists=%v", win.Exists("id:settings-winv-error"))
	}
}

func TestSettingsWinVTakeOverFailureKeepsPreviousHotkey(t *testing.T) {
	skipIfUnsupportedTarget(t)

	grabber := &fakeReservedShortcutGrabber{fail: true}
	app := nsgotest.StartApp(t, withWinVGrabber(t.TempDir(), grabber), desktopEnv(core.OSWindows))
	win := openSettingsFromTray(t, app)

	win.Press("id:settings-takeover-winv")
	app.Settle()

	if win.Find("id:settings-takeover-winv").Props.Checked {
		t.Fatal("expected take-over switch to stay off when Grab fails")
	}
	if !win.Exists("id:settings-winv-error") {
		t.Fatal("expected inline error when Win+V takeover fails")
	}
	if errText := win.Find("id:settings-winv-error").Text; !strings.Contains(errText, "Win+V") {
		t.Fatalf("unexpected Win+V error text: %q", errText)
	}
	if win.Find("id:settings-hotkey-recorder").Props.Disabled {
		t.Fatal("expected hotkey recorder to remain enabled after failed takeover")
	}
	app.HotKey("alt+v")
	if act := lastWindowAction(app.Surface("id:main-panel").Window()); act != nsgotest.WindowShow && act != nsgotest.WindowOrderFront {
		t.Fatalf("expected previous alt+v hotkey to keep working, got %v", act)
	}
}

func TestSettingsWinVTakeOverHiddenOnMacOS(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	store, err := bbolt.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	prefs := clip.DefaultSettings("ctrl+v")
	prefs.TakeOverWinV = true
	if err := store.SaveSettings(context.Background(), prefs); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	grabber := &fakeReservedShortcutGrabber{}
	app := nsgotest.StartApp(t, withWinVGrabber(dataDir, grabber), desktopEnv(core.OSMacOS))
	win := openSettingsFromTray(t, app)

	if win.Exists("id:settings-takeover-winv") {
		t.Fatal("expected take-over Win+V switch hidden on macOS")
	}
	if win.Exists("id:settings-winv-error") {
		t.Fatalf("expected no Windows Win+V error on macOS, got %q", win.Find("id:settings-winv-error").Text)
	}
	if grabCalls, _, _, _ := grabber.snapshot(); grabCalls != 0 {
		t.Fatalf("expected no Win+V Grab on macOS, got %d", grabCalls)
	}
}
