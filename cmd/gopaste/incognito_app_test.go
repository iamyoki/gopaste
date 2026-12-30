package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"gopaste/internal/domain/clip"
	"gopaste/internal/platform"
	"gopaste/internal/storage/bbolt"
	"gopaste/internal/storage/memory"
	"gopaste/internal/sync/github"
	"gopaste/internal/ui"
)

type fakeAppIcon struct {
	png   []byte
	calls atomic.Int32
}

func (f *fakeAppIcon) ExtractIcon(_ context.Context, _ string) ([]byte, error) {
	f.calls.Add(1)
	return append([]byte(nil), f.png...), nil
}

func makeIncognitoTestPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

type dirSnapshotEntry struct {
	size    int64
	modTime int64
	sha256  string
	isDir   bool
}

func snapshotDir(t *testing.T, dir string) map[string]dirSnapshotEntry {
	t.Helper()
	snap := make(map[string]dirSnapshotEntry)
	if strings.TrimSpace(dir) == "" {
		return snap
	}
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return snap
	}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		entry := dirSnapshotEntry{
			isDir: info.IsDir(),
		}
		if !info.IsDir() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(data)
			entry.size = info.Size()
			entry.modTime = info.ModTime().UnixNano()
			entry.sha256 = hex.EncodeToString(sum[:])
		}
		snap[filepath.ToSlash(rel)] = entry
		return nil
	})
	if err != nil {
		t.Fatalf("snapshotDir(%s): %v", dir, err)
	}
	return snap
}

func TestIncognitoModeFullLifecycleAndZeroDiskIsolation(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	srcImgDir := t.TempDir()
	dragExportDir := filepath.Join(dataDir, "drag-export")
	var appIconDir string
	srcImgPath := filepath.Join(srcImgDir, "photo.png")
	srcImgBytes := makeIncognitoTestPNG(t, 24, 16, color.RGBA{R: 30, G: 120, B: 220, A: 255})
	if err := os.WriteFile(srcImgPath, srcImgBytes, 0o600); err != nil {
		t.Fatalf("WriteFile srcImg: %v", err)
	}
	clipImgBytes := makeIncognitoTestPNG(t, 12, 10, color.RGBA{R: 220, G: 60, B: 90, A: 255})
	iconPNG := makeIncognitoTestPNG(t, 16, 16, color.RGBA{R: 10, G: 200, B: 100, A: 255})
	iconAdapter := &fakeAppIcon{png: iconPNG}

	gh := newTestGitHubServer(t, "alice", "gopaste-sync")
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	persisted := []clip.Clip{
		{
			ID:        "persist-1",
			Kind:      clip.KindText,
			Hash:      clip.ComputeHash(clip.KindText, []byte("persistent note")),
			Text:      "persistent note",
			Source:    "Notes",
			CreatedAt: now,
			UpdatedAt: now,
		},
	}

	// Pre-seed persistent store & settings pointing to mock GitHub sync.
	seedStore, err := bbolt.Open(dataDir)
	if err != nil {
		t.Fatalf("bbolt.Open: %v", err)
	}
	for _, c := range persisted {
		if err := seedStore.Save(context.Background(), c); err != nil {
			_ = seedStore.Close()
			t.Fatalf("seedStore.Save: %v", err)
		}
	}
	prefs := clip.DefaultSettings("alt+v")
	prefs.SyncRepoFullName = "alice/gopaste-sync"
	prefs.SetSyncRepoPrivate(true)
	if err := seedStore.SaveSettings(context.Background(), prefs); err != nil {
		_ = seedStore.Close()
		t.Fatalf("seedStore.SaveSettings: %v", err)
	}
	if err := seedStore.Close(); err != nil {
		t.Fatalf("seedStore.Close: %v", err)
	}

	var uiApp *ui.App
	var syncerRef *github.Syncer
	var appSecrets *ui.ScopeSecrets

	rootFn := func(cx *core.Scope) {
		appIconDir = filepath.Join(cx.CacheDir(), "appicons")
		s, err := bbolt.Open(dataDir)
		if err != nil {
			panic(err)
		}
		cx.Cleanup(func() { _ = s.Close() })

		cb := ui.NewClipboard(cx)
		appSecrets = ui.NewScopeSecrets(cx)
		syncerRef = github.NewSyncerWithConfig(appSecrets, s, github.Config{
			APIBaseURL:   gh.server.URL,
			RepoFullName: "alice/gopaste-sync",
		})

		svc := clip.NewService(clip.ServiceOptions{
			Store:     s,
			Files:     platform.NewFileAccess(),
			Clipboard: cb,
			OCR:       platform.NewOCR(),
			Paster:    platform.NewPaster(),
			Syncer:    syncerRef,
			Now:       cx.WallTime,
		})
		uiApp = ui.NewApp(svc,
			ui.WithDataDir(dataDir),
			ui.WithDragExportDir(dragExportDir),
			ui.WithClipboard(cb),
			ui.WithFileAccess(platform.NewFileAccess()),
			ui.WithIncognitoStoreFactory(func() clip.Store { return memory.NewStore() }),
			ui.WithAppIcon(iconAdapter),
			ui.WithSettingsStore(s),
			ui.WithSecrets(appSecrets),
			ui.WithSyncer(syncerRef),
			ui.WithSyncSchedule(20*time.Millisecond, 50*time.Millisecond, 20*time.Millisecond),
		)
		uiApp.Mount(cx)
	}

	app := nsgotest.StartApp(t, rootFn,
		nsgotest.Environment(core.Environment{
			OS:                  core.OSWindows,
			Idiom:               core.IdiomDesktop,
			Locale:              "en-US",
			Lifecycle:           core.LifecycleActive,
			CanReadFrontmostApp: true,
			FrontmostApp:        core.FrontmostAppInfo{ID: "com.example.editor", Name: "Editor"},
		}),
		nsgotest.Secrets(map[string]string{github.SecretTokenKey: "test-token"}),
	)
	app.Advance(150 * time.Millisecond)

	// Starts in normal mode with persistent clip visible and sync connected.
	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")
	if !panel.Exists("id:clip-row-0") {
		t.Fatal("expected persistent clip row in normal mode")
	}
	if !strings.Contains(panel.Find("id:clip-row-0").Props.Label, "persistent note") {
		t.Fatalf("expected persistent note in row 0, got %q", panel.Find("id:clip-row-0").Props.Label)
	}
	if panel.Exists("id:incognito-active-btn") {
		t.Fatal("expected incognito-active-btn to be hidden on launch")
	}
	waitForCondition(t, app, 3*time.Second, func() bool {
		return panel.Exists("id:footer-sync-btn") && !panel.Find("id:footer-sync-btn").Props.Disabled
	}, "footer-sync-btn visible and enabled in normal connected mode")
	// Wait for the initial startup sync to finish committing to gopaste.db before snapshotting baseline.
	waitForCondition(t, app, 3*time.Second, func() bool {
		return gh.pullCalls.Load() >= 1 &&
			panel.Exists("id:detail-meta-sync-value") &&
			panel.Find("id:detail-meta-sync-value").Text == "Just now"
	}, "initial startup sync commit")

	// Open More menu and enter Incognito Mode.
	panel.Press("id:more-menu-btn")
	if !panel.Exists("id:menu-incognito") {
		t.Fatal("expected menu-incognito inside More menu")
	}
	panel.Press("id:menu-incognito")
	app.Advance(50 * time.Millisecond)

	// Active indicator visible on the left of footer button row; sync controls hidden/disabled.
	if !panel.Exists("id:incognito-active-btn") {
		t.Fatal("expected incognito-active-btn while Incognito Mode is active")
	}
	if panel.Exists("id:footer-sync-btn") {
		t.Fatal("expected footer-sync-btn hidden while Incognito Mode is active")
	}
	if panel.Exists("id:clip-row-0") {
		t.Fatal("expected fresh empty Clip History immediately upon entering Incognito Mode")
	}
	if got := panel.Find("id:clip-count").Text; !strings.Contains(got, "0") {
		t.Fatalf("expected clip-count to show 0 in fresh incognito session, got %q", got)
	}

	// Check active button is positioned to the left of always-on-top-btn.
	incFrame := panel.Find("id:incognito-active-btn").Bounds()
	pinFrame := panel.Find("id:always-on-top-btn").Bounds()
	if incFrame.Origin.X >= pinFrame.Origin.X {
		t.Fatalf("expected incognito-active-btn to the left of always-on-top-btn (inc.X=%.1f pin.X=%.1f)", incFrame.Origin.X, pinFrame.Origin.X)
	}

	// Check tray menu Sync item is disabled while incognito is active.
	app.ClickTray("index:0", core.MouseButtonRight)
	syncItemFound := false
	for _, it := range app.PopupMenu {
		if it.Label == "Sync" {
			syncItemFound = true
			if !it.Disabled {
				t.Fatalf("expected tray menu Sync item disabled during Incognito Mode, got %+v", it)
			}
		}
	}
	if !syncItemFound {
		t.Fatalf("expected tray menu to contain Sync item, got %+v", app.PopupMenu)
	}
	app.Key("escape")

	// Empty exit: clicking incognito-active-btn when empty exits immediately with no confirm dialog.
	panel.Press("id:incognito-active-btn")
	app.Advance(30 * time.Millisecond)
	if panel.Exists("id:incognito-exit-confirm-dialog") {
		t.Fatal("expected no confirmation dialog when exiting empty Incognito Mode")
	}
	if panel.Exists("id:incognito-active-btn") {
		t.Fatal("expected incognito-active-btn gone after empty exit")
	}
	if !panel.Exists("id:footer-sync-btn") {
		t.Fatal("expected footer-sync-btn restored after exit")
	}
	if !strings.Contains(panel.Find("id:clip-row-0").Props.Label, "persistent note") {
		t.Fatalf("expected persistent clip restored after exit, got %q", panel.Find("id:clip-row-0").Props.Label)
	}

	// Re-enter Incognito Mode and snapshot disk + sync counters AFTER entering.
	panel.Press("id:more-menu-btn")
	panel.Press("id:menu-incognito")
	app.Advance(80 * time.Millisecond)

	pushBefore := gh.pushCalls.Load()
	pullBefore := gh.pullCalls.Load()
	dataSnapBefore := snapshotDir(t, dataDir)
	appIconSnapBefore := snapshotDir(t, appIconDir)
	dragSnapBefore := snapshotDir(t, dragExportDir)

	// Capture Text, Link, Color, Image (bytes), and file-backed Image during Incognito Mode.
	simulateCopy(app, "secret incognito text")
	simulateCopy(app, "https://example.com/private")
	simulateCopy(app, "#ff5500")
	simulateImageCopy(app, clipImgBytes)
	simulateFilesCopy(app, []string{srcImgPath})

	// Trigger manual SyncNow and wait longer than auto-sync debounce/interval.
	uiApp.SyncNow()
	app.Advance(200 * time.Millisecond)

	// Verify all 5 clips are present in memory UI.
	if got := panel.Find("id:clip-count").Text; !strings.Contains(got, "5") {
		t.Fatalf("expected 5 incognito clips captured in memory, clip-count=%q texts=%v", got, panel.Texts())
	}

	// Verify zero DragFileList exports for incognito clips (text/link/color/mem://).
	for i := 0; i < 5; i++ {
		row := panel.Find("id:clip-row-" + string(rune('0'+i)))
		if row != nil {
			if files := row.Props.DragFileList(); len(files) != 0 {
				t.Fatalf("expected no DragFileList for incognito clip row %d, got %v", i, files)
			}
		}
	}

	// Verify detail sync metadata row is hidden during Incognito Mode.
	if panel.Exists("id:detail-meta-sync") {
		t.Fatal("expected detail-meta-sync hidden during Incognito Mode")
	}

	// Verify in-memory image clip renders (not marked missing).
	if panel.Exists("id:detail-media-missing") {
		t.Fatal("expected mem:// image clip not to be marked missing")
	}
	if !panel.Exists("id:detail-media") {
		t.Fatal("expected detail-media rendered for incognito image clip")
	}

	// Verify app icon extraction happened in memory with zero disk writes to appicons/.
	waitForCondition(t, app, 2*time.Second, func() bool {
		return iconAdapter.calls.Load() > 0 && panel.Exists("id:detail-app-icon")
	}, "in-memory app icon extraction and render")

	// Verify zero sync calls occurred during Incognito Mode.
	if gotPush, gotPull := gh.pushCalls.Load(), gh.pullCalls.Load(); gotPush != pushBefore || gotPull != pullBefore {
		t.Fatalf("expected zero sync calls during Incognito Mode, push=%d->%d pull=%d->%d", pushBefore, gotPush, pullBefore, gotPull)
	}

	// Verify zero disk writes to dataDir (gopaste.db, media/), cacheDir/appicons/, and drag-export/.
	if got := snapshotDir(t, dataDir); !reflect.DeepEqual(got, dataSnapBefore) {
		t.Fatalf("dataDir changed during Incognito Mode:\nbefore=%+v\nafter=%+v", dataSnapBefore, got)
	}
	if got := snapshotDir(t, appIconDir); !reflect.DeepEqual(got, appIconSnapBefore) {
		t.Fatalf("appIconDir changed during Incognito Mode:\nbefore=%+v\nafter=%+v", appIconSnapBefore, got)
	}
	if got := snapshotDir(t, dragExportDir); !reflect.DeepEqual(got, dragSnapBefore) {
		t.Fatalf("dragExportDir changed during Incognito Mode:\nbefore=%+v\nafter=%+v", dragSnapBefore, got)
	}

	// Settings Data controls are disabled during Incognito Mode.
	app.ClickTray("index:0", core.MouseButtonRight)
	app.ChoosePopup("Settings")
	settingsWin := app.Surface("id:settings-window")
	if !settingsWin.Exists("id:settings-incognito-data-disabled") {
		t.Fatal("expected settings-incognito-data-disabled notice during Incognito Mode")
	}
	if !settingsWin.Find("id:settings-max-storage").Props.Disabled {
		t.Fatal("expected settings-max-storage disabled during Incognito Mode")
	}
	if !settingsWin.Find("id:settings-delete-menu-btn").Props.Disabled {
		t.Fatal("expected settings-delete-menu-btn disabled during Incognito Mode")
	}
	if settingsWin.Exists("id:settings-delete-confirm-dialog") {
		t.Fatal("expected delete confirmation dialog not to open during Incognito Mode")
	}

	// Non-empty exit: clicking incognito-active-btn opens confirmation dialog with honest boundary copy.
	panel.Press("id:incognito-active-btn")
	app.Advance(30 * time.Millisecond)
	if !panel.Exists("id:incognito-exit-confirm-dialog") {
		t.Fatal("expected incognito-exit-confirm-dialog when exiting non-empty Incognito Mode")
	}
	dlgText := strings.Join(panel.Texts(), " ")
	if !strings.Contains(dlgText, "Incognito data stays in memory, never syncs, and clears on exit.") {
		t.Fatalf("expected simplified exit confirmation copy, texts=%v", panel.Texts())
	}

	// Cancel keeps incognito mode and all 5 clips intact.
	panel.Press("id:incognito-exit-cancel-btn")
	app.Advance(30 * time.Millisecond)
	if !panel.Exists("id:incognito-active-btn") {
		t.Fatal("expected Incognito Mode active after cancelling exit")
	}
	if got := panel.Find("id:clip-count").Text; !strings.Contains(got, "5") {
		t.Fatalf("expected 5 incognito clips retained after cancel, got %q", got)
	}

	// Confirm exits, clears memory, restores persistent clip & sync button.
	panel.Press("id:incognito-active-btn")
	panel.Press("id:incognito-exit-confirm-btn")
	app.Advance(50 * time.Millisecond)
	if panel.Exists("id:incognito-active-btn") {
		t.Fatal("expected incognito-active-btn gone after confirmed exit")
	}
	if !panel.Exists("id:footer-sync-btn") {
		t.Fatal("expected footer-sync-btn restored after confirmed exit")
	}
	if got := panel.Find("id:clip-count").Text; !strings.Contains(got, "1") {
		t.Fatalf("expected persistent clip count 1 after exit, got %q", got)
	}
	if !strings.Contains(panel.Find("id:clip-row-0").Props.Label, "persistent note") {
		t.Fatalf("expected persistent note restored after exit, got %q", panel.Find("id:clip-row-0").Props.Label)
	}
	// Settings Data controls are re-enabled after exiting Incognito Mode.
	if settingsWin.Exists("id:settings-incognito-data-disabled") {
		t.Fatal("expected settings-incognito-data-disabled hidden after exiting Incognito Mode")
	}
	if settingsWin.Find("id:settings-max-storage").Props.Disabled {
		t.Fatal("expected settings-max-storage re-enabled after exiting Incognito Mode")
	}
	if settingsWin.Find("id:settings-delete-menu-btn").Props.Disabled {
		t.Fatal("expected settings-delete-menu-btn re-enabled after exiting Incognito Mode")
	}

	// Tray menu Sync item is re-enabled after exit.
	app.ClickTray("index:0", core.MouseButtonRight)
	for _, it := range app.PopupMenu {
		if it.Label == "Sync" && it.Disabled {
			t.Fatalf("expected tray menu Sync re-enabled after exiting Incognito Mode, got %+v", it)
		}
	}
	app.Key("escape")

	// Re-entering Incognito Mode starts completely empty again.
	panel.Press("id:more-menu-btn")
	panel.Press("id:menu-incognito")
	app.Advance(30 * time.Millisecond)
	if got := panel.Find("id:clip-count").Text; !strings.Contains(got, "0") {
		t.Fatalf("expected fresh empty Incognito Mode on re-entry, got %q", got)
	}
}

func TestIncognitoModeChineseCopyAndBoundary(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	app := nsgotest.StartApp(t, appWithDataDir(dataDir),
		nsgotest.Environment(core.Environment{
			OS:        core.OSWindows,
			Idiom:     core.IdiomDesktop,
			Locale:    "zh-Hans",
			Lifecycle: core.LifecycleActive,
		}),
	)
	app.Advance(50 * time.Millisecond)

	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")
	panel.Press("id:more-menu-btn")
	if !panel.Exists("id:menu-incognito") {
		t.Fatal("expected menu-incognito in zh-Hans More menu")
	}
	if !panel.Exists("text:无痕模式") {
		t.Fatalf("expected zh-Hans menu item '无痕模式', texts=%v", panel.Texts())
	}
	panel.Press("id:menu-incognito")
	app.Advance(30 * time.Millisecond)

	if !panel.Exists("id:incognito-active-btn") || !strings.Contains(panel.Find("id:incognito-active-btn").Props.Label, "无痕模式中") {
		t.Fatalf("expected active button '无痕模式中', exists=%v label=%q texts=%v", panel.Exists("id:incognito-active-btn"), panel.Find("id:incognito-active-btn").Props.Label, panel.Texts())
	}

	simulateCopy(app, "临时无痕内容")
	panel.Press("id:incognito-active-btn")
	app.Advance(30 * time.Millisecond)
	allText := strings.Join(panel.Texts(), " ")
	if !strings.Contains(allText, "无痕模式中的数据不落盘不同步，退出即清空") {
		t.Fatalf("expected simplified zh-Hans exit dialog copy, texts=%v", panel.Texts())
	}
}
