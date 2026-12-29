package main

import (
	"errors"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestNotificationToggleSuppressesSystemNotifications(t *testing.T) {
	skipIfUnsupportedTarget(t)

	paster := &fakePaster{err: errors.New("paste blocked")}
	app := nsgotest.StartApp(t, appWithPaster(t.TempDir(), paster), desktopEnv(core.OSWindows))

	simulateCopy(app, "first")
	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")
	panel.Key("enter")
	app.WaitUntil(time.Second, func() bool { return paster.calls.Load() == 1 })
	app.Settle()
	if len(app.Notifications) == 0 {
		t.Fatal("expected startup notification permission request to allow notifications")
	}

	panel.Press("id:more-menu-btn")
	panel.Press("id:menu-settings")
	app.Settle()
	win := app.Surface("id:settings-window")
	if !win.Exists("id:settings-notifications") {
		t.Fatal("expected Notifications switch in Settings → System")
	}
	if !win.Find("id:settings-notifications").Props.Checked {
		t.Fatal("expected Notifications switch ON by default")
	}
	win.Press("id:settings-notifications")
	app.Settle()
	if win.Find("id:settings-notifications").Props.Checked {
		t.Fatal("expected Notifications switch OFF after toggle")
	}
	if len(app.Notifications) != 0 {
		t.Fatalf("expected existing notifications cleared when toggled off, got %+v", app.Notifications)
	}

	simulateCopy(app, "second")
	app.HotKey("alt+v")
	panel = app.Surface("id:main-panel")
	panel.Key("enter")
	app.WaitUntil(time.Second, func() bool { return paster.calls.Load() == 2 })
	app.Settle()
	if len(app.Notifications) != 0 {
		t.Fatalf("expected no notifications while switch is off, got %+v", app.Notifications)
	}
}

func TestSettingsSystemPermissionRowsPerPlatform(t *testing.T) {
	skipIfUnsupportedTarget(t)

	t.Run("windows shows notifications but not accessibility", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithPaster(t.TempDir(), &fakePaster{}), desktopEnv(core.OSWindows))
		win := openSettingsFromTray(t, app)
		if !win.Exists("id:settings-notifications") {
			t.Fatal("expected notifications row on Windows")
		}
		if win.Exists("id:settings-accessibility-row") {
			t.Fatal("expected no accessibility row on Windows")
		}
	})

	t.Run("macos shows accessibility permission row", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithPaster(t.TempDir(), &fakePaster{}), desktopEnv(core.OSMacOS))
		win := openSettingsFromTray(t, app)
		if !win.Exists("id:settings-accessibility-row") {
			t.Fatal("expected accessibility row on macOS")
		}
		if !win.Exists("id:settings-notifications") {
			t.Fatal("expected notifications row on macOS")
		}
	})
}

func TestSyncAuthExpiredNotifiesAndClearsConnection(t *testing.T) {
	skipIfUnsupportedTarget(t)

	gh := newTestGitHubServer(t, "alice", "gopaste-sync")
	dataDir := t.TempDir()
	app := nsgotest.StartApp(
		t,
		makeSyncTestApp(dataDir, gh, nil),
		desktopEnv(core.OSWindows),
		nsgotest.Secrets(map[string]string{"github.token": "gho_preseeded"}),
	)
	win := openSettingsFromTray(t, app)
	waitForCondition(t, app, 3*time.Second, func() bool {
		return win.Exists("id:settings-sync-disconnect") &&
			win.Exists("text:Synced") &&
			!win.Find("id:settings-sync-now").Props.Disabled
	}, "connected and initial startup sync finished")

	gh.mu.Lock()
	gh.unauthorized = true
	gh.mu.Unlock()

	win.Press("id:settings-sync-now")
	waitForCondition(t, app, 3*time.Second, func() bool {
		return win.Exists("id:settings-sync-connect")
	}, "auth expired disconnects")

	found := false
	for _, n := range app.Notifications {
		if n.Title == "GitHub authorization expired" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected auth-expired notification, got %+v", app.Notifications)
	}
	// Close Settings and verify pressing the notification re-opens it.
	win.Close()
	app.Settle()
	app.PressNotification("sync:auth-expired")
	app.Settle()
	if !app.Surface("id:settings-window").Exists("id:settings-sync-connect") {
		t.Fatal("expected notification press to open Settings")
	}
}
