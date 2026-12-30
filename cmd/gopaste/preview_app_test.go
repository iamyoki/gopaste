package main

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"gopaste/internal/domain/clip"
	"gopaste/internal/storage/bbolt"
	"gopaste/internal/sync/github"
	"gopaste/internal/ui"
)

func openPreviewForLatestClip(t *testing.T, app *nsgotest.App) (*nsgotest.Surface, *nsgotest.Surface) {
	t.Helper()
	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")
	// V3 shell auto-focuses search-input on show; navigating moves focus to the panel
	// so Space toggles Preview Panel instead of typing into the search field.
	panel.Key("down")
	panel.Key("up")
	panel.Key("space")
	preview := app.Surface("id:preview-panel")
	if !preview.Exists("id:preview-panel") {
		t.Fatal("expected preview panel surface after pressing space")
	}
	if got := lastWindowAction(preview.Window()); got != nsgotest.WindowShow && got != nsgotest.WindowOrderFront {
		t.Fatalf("expected preview panel shown after space, got %q", got)
	}
	return panel, preview
}

func TestPreviewPanelSpaceAndEscapePreserveSelectionAndMainPanel(t *testing.T) {
	skipIfUnsupportedTarget(t)

	app := nsgotest.StartApp(t, appWithDataDir(t.TempDir()), desktopEnv(core.OSWindows))

	simulateCopy(app, "first note")
	app.Advance(time.Second)
	simulateCopy(app, "second note")

	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")

	// Typing a space in search-input must NOT toggle the Preview Panel.
	panel.Type("id:search-input", "second ")
	if got := panel.Find("id:search-input").Text; got != "second " {
		t.Fatalf("search-input text = %q, want %q", got, "second ")
	}
	for _, s := range app.Surfaces() {
		if s.Exists("id:preview-panel") {
			for _, req := range s.Window() {
				if req.Action == nsgotest.WindowShow || req.Action == nsgotest.WindowOrderFront {
					t.Fatalf("typing space inside search-input should not open preview panel, got %+v", s.Window())
				}
			}
		}
	}

	// Re-open the panel in a fresh state (search-input not focused) so Space toggles preview.
	app2 := nsgotest.StartApp(t, appWithDataDir(t.TempDir()), desktopEnv(core.OSWindows))
	simulateCopy(app2, "first note")
	app2.Advance(time.Second)
	simulateCopy(app2, "second note")

	app2.HotKey("alt+v")
	panel = app2.Surface("id:main-panel")
	panel.Key("down")
	panel.Key("up")

	// Space opens Preview Panel.
	panel.Key("space")
	preview := app2.Surface("id:preview-panel")
	if got := lastWindowAction(preview.Window()); got != nsgotest.WindowShow && got != nsgotest.WindowOrderFront {
		t.Fatalf("expected preview panel shown after space, got %q", got)
	}
	if !preview.Exists("text:second note") {
		t.Fatal("expected preview panel to show selected clip 'second note'")
	}

	// App blur hides both panels when alwaysOnTop is off; keep preview focused and verify
	// Space inside Preview Panel closes only Preview Panel, keeping mainPanel visible.
	preview.Key("space")
	if got := lastWindowAction(preview.Window()); got != nsgotest.WindowHide {
		t.Fatalf("expected preview panel hidden after second space, got %q", got)
	}
	if got := lastWindowAction(panel.Window()); got == nsgotest.WindowHide {
		t.Fatal("closing preview panel with space must not hide main panel")
	}

	// Re-open and close with Escape.
	panel.Key("space")
	preview = app2.Surface("id:preview-panel")
	if got := lastWindowAction(preview.Window()); got != nsgotest.WindowShow && got != nsgotest.WindowOrderFront {
		t.Fatalf("expected preview panel shown again after space, got %q", got)
	}
	preview.Key("escape")
	if got := lastWindowAction(preview.Window()); got != nsgotest.WindowHide {
		t.Fatalf("expected preview panel hidden after escape, got %q", got)
	}
	if got := lastWindowAction(panel.Window()); got == nsgotest.WindowHide {
		t.Fatal("closing preview panel with escape must not hide main panel")
	}

	// Confirm the originally selected clip ('second note') is still selected.
	app2.Clipboard = "sentinel"
	panel.Key("shift+enter")
	if app2.Clipboard != "second note" {
		t.Fatalf("after closing preview panel, selected clip clipboard = %q, want %q", app2.Clipboard, "second note")
	}
}

func TestPreviewPanelTextAndLinkActions(t *testing.T) {
	skipIfUnsupportedTarget(t)

	t.Run("text renders full scrollable content and copy button", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithDataDir(t.TempDir()), desktopEnv(core.OSWindows))
		longText := "Line 1: hello preview\nLine 2: full scrollable text reading experience.\nLine 3: end of clip."
		simulateCopy(app, longText)

		_, preview := openPreviewForLatestClip(t, app)
		if !preview.Exists("id:preview-text") {
			t.Fatal("expected scrollable preview-text element")
		}
		if got := preview.Find("id:preview-text").Text; got != longText {
			t.Fatalf("preview-text = %q, want %q", got, longText)
		}
		if preview.Exists("id:preview-copy-text") {
			t.Fatal("expected no redundant preview-copy-text button; use Shift+Enter shortcut")
		}

		// Overwrite clipboard with sensitive text so Shift+Enter copy-back is observable.
		simulateCopy(app, "secret-overwrite", core.ClipboardItem{
			Representations: []core.ClipboardRepresentation{
				{Type: "text/plain", Data: []byte("secret-overwrite")},
				{Type: "ExcludeClipboardContentFromMonitorProcessing"},
			},
		})
		preview.Key("shift+enter")
		if app.Clipboard != longText {
			t.Fatalf("after shift+enter in preview clipboard = %q, want %q", app.Clipboard, longText)
		}
	})

	t.Run("link renders clickable ui.Link, open link, and copy link", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithDataDir(t.TempDir()), desktopEnv(core.OSWindows))
		const targetURL = "https://nsgo.dev/docs/getting-started"
		simulateCopy(app, targetURL)

		_, preview := openPreviewForLatestClip(t, app)
		if !preview.Exists("id:preview-link") {
			t.Fatal("expected clickable ui.Link with id preview-link")
		}
		preview.Press("id:preview-link")
		if len(app.OpenedURLs) != 1 || app.OpenedURLs[0] != targetURL {
			t.Fatalf("after pressing preview-link OpenedURLs = %v, want [%s]", app.OpenedURLs, targetURL)
		}

		preview.Press("id:preview-open-link")
		if len(app.OpenedURLs) != 2 || app.OpenedURLs[1] != targetURL {
			t.Fatalf("after pressing preview-open-link OpenedURLs = %v, want 2nd=%s", app.OpenedURLs, targetURL)
		}

		simulateCopy(app, "secret-overwrite", core.ClipboardItem{
			Representations: []core.ClipboardRepresentation{
				{Type: "text/plain", Data: []byte("secret-overwrite")},
				{Type: "ExcludeClipboardContentFromMonitorProcessing"},
			},
		})
		if preview.Exists("id:preview-copy-link") {
			t.Fatal("expected no redundant preview-copy-link button; use Shift+Enter shortcut")
		}
		preview.Key("shift+enter")
		if app.Clipboard != targetURL {
			t.Fatalf("after shift+enter on link preview clipboard = %q, want %q", app.Clipboard, targetURL)
		}
	})
}

func TestPreviewPanelImageZoomAndOCRCard(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	app := nsgotest.StartApp(t, appWithDataDir(dataDir), desktopEnv(core.OSWindows))

	img := makeTestPNG(t, 40, 120, 200)
	simulateImageCopy(app, img)

	_, preview := openPreviewForLatestClip(t, app)
	if !preview.Exists("id:preview-image") {
		t.Fatal("expected preview-image element for image clip")
	}
	if got := preview.Find("id:preview-zoom-level").Text; got != "100%" {
		t.Fatalf("initial preview-zoom-level = %q, want 100%%", got)
	}

	preview.Press("id:preview-zoom-in")
	if got := preview.Find("id:preview-zoom-level").Text; got != "150%" {
		t.Fatalf("after zoom-in preview-zoom-level = %q, want 150%%", got)
	}
	preview.Press("id:preview-zoom-in")
	if got := preview.Find("id:preview-zoom-level").Text; got != "200%" {
		t.Fatalf("after 2nd zoom-in preview-zoom-level = %q, want 200%%", got)
	}

	preview.Press("id:preview-zoom-out")
	if got := preview.Find("id:preview-zoom-level").Text; got != "150%" {
		t.Fatalf("after zoom-out preview-zoom-level = %q, want 150%%", got)
	}

	preview.Press("id:preview-zoom-reset")
	if got := preview.Find("id:preview-zoom-level").Text; got != "100%" {
		t.Fatalf("after zoom-reset preview-zoom-level = %q, want 100%%", got)
	}

	// Zoom out below 100%.
	preview.Press("id:preview-zoom-out")
	if got := preview.Find("id:preview-zoom-level").Text; got != "75%" {
		t.Fatalf("after zoom-out from 100%% preview-zoom-level = %q, want 75%%", got)
	}

	// For Image Clips, the OCR card renders with re-recognize control even before text is recognized.
	if !preview.Exists("id:preview-ocr-card") {
		t.Fatal("expected preview-ocr-card rendered for image clip")
	}
	if !preview.Exists("id:preview-ocr-rerecognize") {
		t.Fatal("expected preview-ocr-rerecognize button for image clip")
	}

	// Verify OCR card seam renders and copies text when OCRText is populated.
	ocrDataDir := t.TempDir()
	store, err := bbolt.Open(ocrDataDir)
	if err != nil {
		t.Fatalf("bbolt.Open: %v", err)
	}
	ocrImg := makeTestPNG(t, 10, 20, 30)
	ocrHash := clip.ComputeHash(clip.KindImage, ocrImg)
	mediaPath, err := store.SaveMedia(ocrHash, ocrImg)
	if err != nil {
		_ = store.Close()
		t.Fatalf("SaveMedia: %v", err)
	}
	now := time.Now()
	if err := store.Save(context.Background(), clip.Clip{
		ID:        "img-ocr-1",
		Kind:      clip.KindImage,
		Hash:      ocrHash,
		MediaPath: mediaPath,
		OCRText:   "Invoice #2026-042",
		CreatedAt: now,
		UpdatedAt: now,
	}); err != nil {
		_ = store.Close()
		t.Fatalf("store.Save: %v", err)
	}
	_ = store.Close()

	ocrApp := nsgotest.StartApp(t, appWithDataDir(ocrDataDir), desktopEnv(core.OSWindows))
	_, ocrPreview := openPreviewForLatestClip(t, ocrApp)
	if !ocrPreview.Exists("id:preview-ocr-card") {
		t.Fatal("expected preview-ocr-card when OCRText is populated")
	}
	if ocrPreview.Exists("id:preview-ocr-text") {
		t.Fatal("expected preview-ocr-text collapsed by default")
	}
	ocrPreview.Press("id:preview-ocr-card-toggle")
	if got := ocrPreview.Find("id:preview-ocr-text").Text; got != "Invoice #2026-042" {
		t.Fatalf("preview-ocr-text = %q, want %q", got, "Invoice #2026-042")
	}
	ocrApp.Clipboard = "before"
	ocrPreview.Press("id:preview-ocr-copy")
	if ocrApp.Clipboard != "Invoice #2026-042" {
		t.Fatalf("after preview-ocr-copy clipboard = %q, want %q", ocrApp.Clipboard, "Invoice #2026-042")
	}
}

func TestPreviewPanelVideoAndAudioPlayback(t *testing.T) {
	skipIfUnsupportedTarget(t)

	srcDir := t.TempDir()
	videoPath := filepath.Join(srcDir, "clip.mp4")
	audioPath := filepath.Join(srcDir, "memo.mp3")
	if err := os.WriteFile(videoPath, make([]byte, 2048), 0o600); err != nil {
		t.Fatalf("write video: %v", err)
	}
	if err := os.WriteFile(audioPath, make([]byte, 1536), 0o600); err != nil {
		t.Fatalf("write audio: %v", err)
	}

	t.Run("video renders native core.Video with controls and open action (no metadata card)", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithDataDir(t.TempDir()), desktopEnv(core.OSWindows))
		simulateFilesCopy(app, []string{videoPath})

		panel, preview := openPreviewForLatestClip(t, app)
		if !preview.Exists("id:preview-video") {
			t.Fatal("expected preview-video element for video clip")
		}
		if preview.Exists("id:preview-meta-card") {
			t.Fatal("expected no metadata card in preview panel")
		}
		if got := panel.Find("id:preview-file-name").Text; got != "clip.mp4" {
			t.Fatalf("detail preview-file-name = %q, want clip.mp4", got)
		}
		if got := panel.Find("id:preview-file-size").Text; got != "2.0 KB" {
			t.Fatalf("detail preview-file-size = %q, want 2.0 KB", got)
		}
		if got := panel.Find("id:preview-file-path").Text; got != videoPath {
			t.Fatalf("detail preview-file-path = %q, want %q", got, videoPath)
		}
		if !panel.Exists("id:action-open-file") || !panel.Exists("id:action-reveal-file") {
			t.Fatal("expected open and reveal buttons in detail pane for video clip")
		}
	})

	t.Run("audio renders play/pause, time, and closes player on hide", func(t *testing.T) {
		audioEnv := nsgotest.Environment(core.Environment{
			OS:     core.OSWindows,
			Idiom:  core.IdiomDesktop,
			Locale: "en-US",
			Audio:  true,
		})
		app := nsgotest.StartApp(t, appWithDataDir(t.TempDir()), audioEnv)
		app.AudioDurations = map[string]time.Duration{
			audioPath: 95 * time.Second, // 1:35
		}
		simulateFilesCopy(app, []string{audioPath})

		panel, preview := openPreviewForLatestClip(t, app)
		if !preview.Exists("id:preview-audio-toggle") {
			t.Fatal("expected preview-audio-toggle button for audio clip")
		}
		if !preview.Exists("id:preview-audio-time") {
			t.Fatal("expected preview-audio-time readout for audio clip")
		}
		if got := panel.Find("id:preview-file-name").Text; got != "memo.mp3" {
			t.Fatalf("detail preview-file-name = %q, want memo.mp3", got)
		}
		if got := panel.Find("id:preview-file-size").Text; got != "1.5 KB" {
			t.Fatalf("detail preview-file-size = %q, want 1.5 KB", got)
		}
		if !panel.Exists("id:action-open-file") || !panel.Exists("id:action-reveal-file") {
			t.Fatal("expected open and reveal buttons in detail pane for audio clip")
		}

		// Start playback -> player created and playing.
		preview.Press("id:preview-audio-toggle")
		app.Settle()
		if len(app.Players) != 1 {
			t.Fatalf("expected 1 audio player, got %d", len(app.Players))
		}
		if !app.Players[0].Playing {
			errMsg := ""
			if preview.Exists("id:preview-audio-error") {
				errMsg = preview.Find("id:preview-audio-error").Text
			}
			t.Fatalf("expected audio player to be playing after pressing toggle (src=%q cmds=%v err=%q)", app.Players[0].Source.URI, app.Players[0].Commands, errMsg)
		}
		app.Advance(300 * time.Millisecond)
		if got := preview.Find("id:preview-audio-time").Text; got != "0:00 / 1:35" {
			// Accept small progress tick from Advance as long as total duration is 1:35.
			if len(got) < len("/ 1:35") || got[len(got)-6:] != "/ 1:35" {
				t.Fatalf("preview-audio-time = %q, want suffix '/ 1:35'", got)
			}
		}

		// Pause playback.
		preview.Press("id:preview-audio-toggle")
		app.Settle()
		if app.Players[0].Playing {
			t.Fatal("expected audio player paused after second toggle")
		}

		// Closing preview panel disposes the scoped audio player cleanly.
		preview.Key("escape")
		app.Settle()
		if !app.Players[0].Closed {
			t.Fatal("expected audio player Closed=true after closing preview panel")
		}
	})

	t.Run("audio shows fallback error when platform cannot play audio", func(t *testing.T) {
		noAudioEnv := nsgotest.Environment(core.Environment{
			OS:     core.OSWindows,
			Idiom:  core.IdiomDesktop,
			Locale: "en-US",
			Audio:  false,
		})
		app := nsgotest.StartApp(t, appWithDataDir(t.TempDir()), noAudioEnv)
		simulateFilesCopy(app, []string{audioPath})

		_, preview := openPreviewForLatestClip(t, app)
		if !preview.Exists("id:preview-audio-error") {
			t.Fatal("expected preview-audio-error fallback when CanPlayAudio is false")
		}
	})
}

func TestPreviewPanelFileMetadataOpenRevealAndQuickLook(t *testing.T) {
	skipIfUnsupportedTarget(t)

	srcDir := t.TempDir()
	filePath := filepath.Join(srcDir, "architecture.pdf")
	if err := os.WriteFile(filePath, make([]byte, 3072), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}

	t.Run("hides quick look button when unavailable", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithDataDir(t.TempDir()), desktopEnv(core.OSWindows))
		simulateFilesCopy(app, []string{filePath})

		panel, preview := openPreviewForLatestClip(t, app)
		if got := preview.Find("id:preview-file-name").Text; got != "architecture.pdf" {
			t.Fatalf("preview-file-name = %q, want architecture.pdf", got)
		}
		if preview.Exists("id:preview-meta-card") {
			t.Fatal("expected no metadata card in preview panel")
		}
		if got := panel.Find("id:preview-file-size").Text; got != "3.0 KB" {
			t.Fatalf("detail preview-file-size = %q, want 3.0 KB", got)
		}
		if got := panel.Find("id:preview-file-path").Text; got != filePath {
			t.Fatalf("detail preview-file-path = %q, want %q", got, filePath)
		}
		if !panel.Exists("id:action-open-file") || !panel.Exists("id:action-reveal-file") {
			t.Fatal("expected open and reveal controls in detail pane for file clip")
		}
		if preview.Exists("id:action-quick-look") {
			t.Fatal("expected action-quick-look hidden when CanQuickLook is false")
		}
	})

	t.Run("shows and invokes quick look, open, and reveal when supported", func(t *testing.T) {
		var quickLookPaths []string
		dataDir := t.TempDir()
		startApp := func(cx *core.Scope) {
			store, err := bbolt.Open(dataDir)
			if err != nil {
				panic(err)
			}
			cx.Cleanup(func() { _ = store.Close() })
			cb := ui.NewClipboard(cx)
			svc := clip.NewService(clip.ServiceOptions{
				Store:     store,
				Clipboard: cb,
				Syncer:    github.NewSyncer(nil),
				Policy:    clip.DefaultRetentionPolicy(),
				Now:       cx.WallTime,
			})
			ui.NewApp(
				svc,
				ui.WithClipboard(cb),
				ui.WithDragExportDir(filepath.Join(dataDir, "drag-export")),
				ui.WithSettingsStore(store),
				ui.WithQuickLookFunc(func(_ *core.Scope, path string) bool {
					quickLookPaths = append(quickLookPaths, path)
					return true
				}),
			).Mount(cx)
		}

		app := nsgotest.StartApp(t, startApp, desktopEnv(core.OSMacOS))
		simulateFilesCopy(app, []string{filePath})

		app.HotKey("ctrl+v")
		panel := app.Surface("id:main-panel")
		panel.Key("down")
		panel.Key("up")
		panel.Key("space")
		preview := app.Surface("id:preview-panel")
		if got := lastWindowAction(preview.Window()); got != nsgotest.WindowShow && got != nsgotest.WindowOrderFront {
			t.Fatalf("expected preview panel shown after space, got %q", got)
		}

		if !preview.Exists("id:action-quick-look") {
			t.Fatal("expected action-quick-look button when Quick Look is supported")
		}
		preview.Press("id:action-quick-look")
		if len(quickLookPaths) != 1 || quickLookPaths[0] != filePath {
			t.Fatalf("quickLookPaths = %v, want [%s]", quickLookPaths, filePath)
		}
		preview.Press("id:action-open-file")
		if len(app.OpenedFiles) != 1 || app.OpenedFiles[0].Path != filePath {
			t.Fatalf("OpenedFiles = %+v, want path %s", app.OpenedFiles, filePath)
		}
		panel.Press("id:action-reveal-file")
		if len(app.RevealedFiles) != 1 || app.RevealedFiles[0] != filePath {
			t.Fatalf("RevealedFiles = %+v, want [%s]", app.RevealedFiles, filePath)
		}
	})
}

func TestMainPanelEscapeClosesPreviewFirstAndLongOCRBounded(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	store, err := bbolt.Open(dataDir)
	if err != nil {
		t.Fatalf("bbolt.Open: %v", err)
	}
	img := makeTestPNG(t, 12, 34, 56)
	hash := clip.ComputeHash(clip.KindImage, img)
	mediaPath, err := store.SaveMedia(hash, img)
	if err != nil {
		_ = store.Close()
		t.Fatalf("SaveMedia: %v", err)
	}
	now := time.Now().UTC()
	longOCR := strings.Repeat("Long OCR line with searchable invoice token.\n", 80)
	if err := store.Save(context.Background(), clip.Clip{
		ID:        "img-long-ocr",
		Kind:      clip.KindImage,
		Hash:      hash,
		MediaPath: mediaPath,
		OCRText:   longOCR,
		CreatedAt: now,
		UpdatedAt: now,
	}); err != nil {
		_ = store.Close()
		t.Fatalf("store.Save: %v", err)
	}
	_ = store.Close()

	app := nsgotest.StartApp(t, appWithDataDir(dataDir), desktopEnv(core.OSWindows))
	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")

	panel.Type("id:search-input", "invoice")
	panel.Key("down")
	panel.Key("space")
	preview := app.Surface("id:preview-panel")
	if !preview.Exists("id:preview-image") || !preview.Exists("id:preview-ocr-card") {
		t.Fatal("expected preview-image and preview-ocr-card rendered for long OCR image")
	}

	// Escape on main-panel while Preview Panel is open MUST close Preview Panel FIRST,
	// preserving both the non-empty search query and the visible main panel.
	panel.Key("escape")
	if got := lastWindowAction(preview.Window()); got != nsgotest.WindowHide {
		t.Fatalf("expected preview panel hidden on main-panel escape, got %q", got)
	}
	if got := panel.Find("id:search-input").Text; got != "invoice" {
		t.Fatalf("expected search query preserved when closing preview, got %q", got)
	}
	if got := lastWindowAction(panel.Window()); got == nsgotest.WindowHide {
		t.Fatal("expected main panel to stay visible when closing preview")
	}
}

func TestImageRowAndOCRCardNormalization(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	store, err := bbolt.Open(dataDir)
	if err != nil {
		t.Fatalf("bbolt.Open: %v", err)
	}
	imgNoOCR := makeTestPNG(t, 10, 10, 200)
	imgWithOCR := makeTestPNG(t, 200, 10, 10)
	hashNoOCR := clip.ComputeHash(clip.KindImage, imgNoOCR)
	hashWithOCR := clip.ComputeHash(clip.KindImage, imgWithOCR)
	pathNoOCR, err := store.SaveMedia(hashNoOCR, imgNoOCR)
	if err != nil {
		_ = store.Close()
		t.Fatalf("SaveMedia noOCR: %v", err)
	}
	pathWithOCR, err := store.SaveMedia(hashWithOCR, imgWithOCR)
	if err != nil {
		_ = store.Close()
		t.Fatalf("SaveMedia withOCR: %v", err)
	}
	now := time.Now().UTC()
	if err := store.Save(context.Background(), clip.Clip{
		ID:        "img-no-ocr",
		Kind:      clip.KindImage,
		Hash:      hashNoOCR,
		MediaPath: pathNoOCR,
		CreatedAt: now,
		UpdatedAt: now,
	}); err != nil {
		_ = store.Close()
		t.Fatalf("store.Save noOCR: %v", err)
	}
	const rawOCR = "Link 4 弓 中 前 。 Goog le"
	const wantOCR = "Link 4 弓中前。Goog le"
	if err := store.Save(context.Background(), clip.Clip{
		ID:        "img-cjk-ocr",
		Kind:      clip.KindImage,
		Hash:      hashWithOCR,
		MediaPath: pathWithOCR,
		OCRText:   rawOCR,
		CreatedAt: now.Add(-time.Minute),
		UpdatedAt: now.Add(-time.Minute),
	}); err != nil {
		_ = store.Close()
		t.Fatalf("store.Save withOCR: %v", err)
	}
	_ = store.Close()

	app := nsgotest.StartApp(t, appWithDataDir(dataDir), desktopEnv(core.OSWindows))
	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")

	// Row 0 has no OCR: thumbnail only, must NOT render "image" text.
	if !panel.Exists("id:clip-thumb-0") {
		t.Fatal("expected thumbnail rendered for image row without OCR")
	}
	if panel.Exists("id:clip-row-0 >> text:image") {
		t.Fatalf("expected image row without OCR to omit 'image' placeholder text, got %+v", panel.Find("id:clip-row-0"))
	}

	// Row 1 has pre-existing uncleaned CJK OCR text: row, detail card, and preview card all show normalized text.
	if !panel.Exists("id:clip-row-1 >> text:" + wantOCR) {
		t.Fatalf("expected clip-row-1 to display normalized OCR %q, texts=%v", wantOCR, panel.Texts())
	}
	panel.Press("id:clip-row-1")
	if panel.Exists("id:detail-ocr-text") {
		t.Fatal("expected detail-ocr-text collapsed by default")
	}
	panel.Press("id:detail-ocr-toggle")
	if got := panel.Find("id:detail-ocr-text").Text; got != wantOCR {
		t.Fatalf("detail-ocr-text = %q, want %q", got, wantOCR)
	}
	// Copy OCR copies normalized text too.
	app.Clipboard = "sentinel"
	panel.Press("id:copy-ocr-btn")
	if app.Clipboard != wantOCR {
		t.Fatalf("after copy-ocr-btn clipboard = %q, want %q", app.Clipboard, wantOCR)
	}

	panel.Key("space")
	preview := app.Surface("id:preview-panel")
	if preview.Exists("id:preview-ocr-text") {
		t.Fatal("expected preview-ocr-text collapsed by default")
	}
	preview.Press("id:preview-ocr-card-toggle")
	if got := preview.Find("id:preview-ocr-text").Text; got != wantOCR {
		t.Fatalf("preview-ocr-text = %q, want %q", got, wantOCR)
	}
}

func TestPreviewWindowChromeReuseAndDetailClick(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()

	// Verify default config (880x620, TitleBarHidden, WindowMaterialPopover, min 520x400).
	defaultApp := nsgotest.StartApp(t, appWithDataDir(t.TempDir()), desktopEnv(core.OSWindows))
	defaultPreview := defaultApp.Surface("id:preview-panel")
	cfg := defaultPreview.Config()
	if cfg.Kind != nsgotest.SurfaceWindow {
		t.Fatalf("expected preview surface kind window, got %q", cfg.Kind)
	}
	if cfg.Width != ui.DefaultPreviewWidth || cfg.Height != ui.DefaultPreviewHeight {
		t.Fatalf("default preview size = %vx%v, want %dx%d", cfg.Width, cfg.Height, ui.DefaultPreviewWidth, ui.DefaultPreviewHeight)
	}
	if cfg.TitleBar != core.TitleBarHidden {
		t.Fatalf("expected TitleBarHidden, got %v", cfg.TitleBar)
	}
	if cfg.Material != core.WindowMaterialPopover {
		t.Fatalf("expected WindowMaterialPopover, got %v", cfg.Material)
	}
	if !cfg.Hidden {
		t.Fatal("expected preview window initially hidden")
	}
	if cfg.Constraints.MinWidth != ui.MinPreviewWidth || cfg.Constraints.MinHeight != ui.MinPreviewHeight {
		t.Fatalf("preview min constraints = %vx%v, want %dx%d",
			cfg.Constraints.MinWidth, cfg.Constraints.MinHeight, ui.MinPreviewWidth, ui.MinPreviewHeight)
	}

	// Preview Panel size is remembered in memory only; a fresh launch uses defaults.
	app := nsgotest.StartApp(t, appWithDataDir(dataDir), desktopEnv(core.OSWindows))
	preview := app.Surface("id:preview-panel")
	rcfg := preview.Config()
	if rcfg.Width != ui.DefaultPreviewWidth || rcfg.Height != ui.DefaultPreviewHeight {
		t.Fatalf("fresh-launch preview size = %vx%v, want %dx%d", rcfg.Width, rcfg.Height, ui.DefaultPreviewWidth, ui.DefaultPreviewHeight)
	}

	// Seed an image clip and click detail-media-open-preview to open Preview Panel.
	img := makeTestPNG(t, 40, 120, 200)
	simulateImageCopy(app, img)
	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")
	if !panel.Exists("id:detail-media-open-preview") {
		t.Fatal("expected clickable detail-media-open-preview container for image clip")
	}
	panel.Press("id:detail-media-open-preview")
	if got := lastWindowAction(preview.Window()); got != nsgotest.WindowShow && got != nsgotest.WindowOrderFront {
		t.Fatalf("expected preview window shown after clicking detail media, got %q", got)
	}

	// Custom header has minimize, maximize, close controls; native WindowDragOn handles
	// dragging and double-click maximize/restore without an OnPress handler stealing hit-testing.
	if !preview.Exists("id:preview-header") ||
		!preview.Exists("id:preview-minimize") ||
		!preview.Exists("id:preview-maximize") ||
		!preview.Exists("id:preview-close") {
		t.Fatal("expected custom preview header with minimize, maximize, and close buttons")
	}
	if got := preview.Find("id:preview-header").Props.WindowDrag; got != core.WindowDragOn {
		t.Fatalf("expected preview-header WindowDrag=WindowDragOn, got %v", got)
	}
	if got := preview.Find("id:preview-minimize").Props.WindowDrag; got != core.WindowDragOff && got != core.WindowDragInherit {
		t.Fatalf("expected preview-minimize inside WindowDragOff region, got %v", got)
	}
	if got := preview.Find("id:preview-maximize").Props.WindowDrag; got != core.WindowDragOff && got != core.WindowDragInherit {
		t.Fatalf("expected preview-maximize inside WindowDragOff region, got %v", got)
	}
	if got := preview.Find("id:preview-close").Props.WindowDrag; got != core.WindowDragOff && got != core.WindowDragInherit {
		t.Fatalf("expected preview-close inside WindowDragOff region, got %v", got)
	}

	// Explicit maximize button toggles maximize.
	beforeMax := len(preview.Window())
	preview.Press("id:preview-maximize")
	reqs := preview.Window()[beforeMax:]
	foundToggle := false
	for _, r := range reqs {
		if r.Action == nsgotest.WindowToggleMaximize {
			foundToggle = true
			break
		}
	}
	if !foundToggle {
		t.Fatalf("expected preview-maximize to toggle maximize, got %+v", reqs)
	}

	// Minimize button sends minimize request.
	beforeMin := len(preview.Window())
	preview.Press("id:preview-minimize")
	minReqs := preview.Window()[beforeMin:]
	foundMin := false
	for _, r := range minReqs {
		if r.Action == nsgotest.WindowMinimize {
			foundMin = true
			break
		}
	}
	if !foundMin {
		t.Fatalf("expected preview-minimize to minimize window, got %+v", minReqs)
	}

	// Native window close cancels destruction and hides instead (single-instance reuse).
	if closed := preview.Close(); closed {
		t.Fatal("expected OnClosing to cancel destruction and hide preview window")
	}
	if got := lastWindowAction(preview.Window()); got != nsgotest.WindowHide {
		t.Fatalf("expected preview window hidden after canceled close, got %q", got)
	}
	// Re-open via Space confirms the same window instance is reused.
	panel.Key("down")
	panel.Key("space")
	if got := lastWindowAction(preview.Window()); got != nsgotest.WindowShow && got != nsgotest.WindowOrderFront {
		t.Fatalf("expected preview window reused and shown again, got %q", got)
	}
}

func TestPreviewImageWheelZoomPanAndReset(t *testing.T) {
	skipIfUnsupportedTarget(t)

	app := nsgotest.StartApp(t, appWithDataDir(t.TempDir()), desktopEnv(core.OSWindows))
	simulateImageCopy(app, makeTestPNG(t, 40, 120, 200))
	_, preview := openPreviewForLatestClip(t, app)

	if !preview.Exists("id:preview-image-viewport") {
		t.Fatal("expected preview-image-viewport for wheel zoom and drag pan")
	}
	// Wheel up (positive Delta.Y) zooms in; wheel down (negative Delta.Y) zooms out; clamped to 50%..400%.
	preview.Wheel("id:preview-image-viewport", core.Point{Y: 33}, core.Modifiers{})
	zoomedIn := preview.Find("id:preview-zoom-level").Text
	if zoomedIn == "100%" || zoomedIn == "50%" {
		t.Fatalf("expected wheel up to zoom in above 100%%, got %q", zoomedIn)
	}
	for range 30 {
		preview.Wheel("id:preview-image-viewport", core.Point{Y: 33}, core.Modifiers{})
	}
	if got := preview.Find("id:preview-zoom-level").Text; got != "400%" {
		t.Fatalf("expected zoom clamped at 400%%, got %q", got)
	}
	for range 40 {
		preview.Wheel("id:preview-image-viewport", core.Point{Y: -33}, core.Modifiers{})
	}
	if got := preview.Find("id:preview-zoom-level").Text; got != "50%" {
		t.Fatalf("expected zoom clamped at 50%%, got %q", got)
	}

	// At 100% fitted zoom, panning stays clamped to (0, 0) instead of drifting into empty space.
	preview.Press("id:preview-zoom-reset")
	preview.Pan("id:preview-image-viewport", core.Point{X: 25, Y: 15}, core.Point{X: 60, Y: 40})
	imgView := preview.Find("id:preview-image")
	if imgView.Style.Transform.TranslateX != 0 || imgView.Style.Transform.TranslateY != 0 {
		t.Fatalf("expected 100%% fitted preview-image pan clamped to (0, 0), got (%v, %v)",
			imgView.Style.Transform.TranslateX, imgView.Style.Transform.TranslateY)
	}

	// Zoom in and pan image; only overflowing axes translate and clamp cleanly past the zoomed edge.
	preview.Press("id:preview-zoom-in") // 150%
	preview.Pan("id:preview-image-viewport", core.Point{X: 25, Y: 15}, core.Point{X: 60, Y: 40})
	imgView = preview.Find("id:preview-image")
	if imgView.Style.Transform.TranslateY != 40 {
		t.Fatalf("expected preview-image TranslateY=40 at 150%% zoom, got (%v, %v)",
			imgView.Style.Transform.TranslateX, imgView.Style.Transform.TranslateY)
	}
	preview.Press("id:preview-zoom-in") // 200%
	preview.Press("id:preview-zoom-in") // 300%
	preview.Pan("id:preview-image-viewport", core.Point{X: 0, Y: 0}, core.Point{X: 5000, Y: 5000})
	imgView = preview.Find("id:preview-image")
	if imgView.Style.Transform.TranslateX <= 0 || imgView.Style.Transform.TranslateX >= 5000 ||
		imgView.Style.Transform.TranslateY <= 0 || imgView.Style.Transform.TranslateY >= 5000 {
		t.Fatalf("expected pan clamped strictly within zoomed bounds on both axes, got (%v, %v)",
			imgView.Style.Transform.TranslateX, imgView.Style.Transform.TranslateY)
	}

	// Reset button resets both zoom level (100%) and pan offset (0, 0).
	preview.Press("id:preview-zoom-reset")
	if got := preview.Find("id:preview-zoom-level").Text; got != "100%" {
		t.Fatalf("after reset zoom = %q, want 100%%", got)
	}
	imgView = preview.Find("id:preview-image")
	if imgView.Style.Transform.TranslateX != 0 || imgView.Style.Transform.TranslateY != 0 {
		t.Fatalf("after reset expected translation (0, 0), got (%v, %v)",
			imgView.Style.Transform.TranslateX, imgView.Style.Transform.TranslateY)
	}
}

func TestPreviewEnrichedMetadataSaveFileRevealAndDragFiles(t *testing.T) {
	skipIfUnsupportedTarget(t)

	srcDir := t.TempDir()
	videoPath := filepath.Join(srcDir, "demo.mp4")
	audioPath := filepath.Join(srcDir, "podcast.mp3")
	filePath := filepath.Join(srcDir, "spec.pdf")
	for _, tc := range []struct {
		path string
		size int
	}{
		{videoPath, 2048},
		{audioPath, 1536},
		{filePath, 4096},
	} {
		if err := os.WriteFile(tc.path, make([]byte, tc.size), 0o600); err != nil {
			t.Fatalf("write %s: %v", tc.path, err)
		}
	}

	t.Run("image shows format with WxH, size with save-as, path with reveal, and drags out", func(t *testing.T) {
		dataDir := t.TempDir()
		app := nsgotest.StartApp(t, appWithDataDir(dataDir), desktopEnv(core.OSWindows))
		destPath := filepath.Join(t.TempDir(), "exported.png")
		app.SaveFile = func(r nsgotest.FileSave) string {
			return destPath
		}

		img := makeTestPNG(t, 10, 200, 30)
		simulateImageCopy(app, img)
		panel, preview := openPreviewForLatestClip(t, app)
		if preview.Exists("id:preview-meta-card") {
			t.Fatal("expected metadata card removed from preview panel")
		}

		waitForSurfaceCondition(t, app, "detail image format includes PNG and 2×2", func() bool {
			return panel.Exists("id:preview-file-format") &&
				strings.Contains(panel.Find("id:preview-file-format").Text, "PNG") &&
				strings.Contains(panel.Find("id:preview-file-format").Text, "2×2")
		})
		waitForSurfaceCondition(t, app, "detail image size populated", func() bool {
			return panel.Exists("id:preview-file-size") && panel.Find("id:preview-file-size").Text != ""
		})
		if !panel.Exists("id:preview-file-path") || !panel.Exists("id:action-reveal-file") || !panel.Exists("id:action-save-file") {
			t.Fatal("expected path, reveal button, and save-as button in detail pane for image")
		}
		imgPath := panel.Find("id:preview-file-path").Text

		// Save As invokes cx.SaveFile with source Path and suggested Name.
		panel.Press("id:action-save-file")
		app.Settle()
		if len(app.Saves) != 1 || app.Saves[0].Path != imgPath {
			t.Fatalf("Saves = %+v, want Path=%q", app.Saves, imgPath)
		}

		// Reveal invokes desktop.RevealFile.
		panel.Press("id:action-reveal-file")
		if len(app.RevealedFiles) != 1 || app.RevealedFiles[0] != imgPath {
			t.Fatalf("RevealedFiles = %+v, want [%q]", app.RevealedFiles, imgPath)
		}

		// DragFilesOut on main detail image carries MediaPath.
		dragged := panel.DragFilesOut("id:detail-media-open-preview", core.DragCopied)
		if len(dragged) != 1 || dragged[0] != imgPath {
			t.Fatalf("DragFilesOut(detail-media-open-preview) = %v, want [%q]", dragged, imgPath)
		}
	})

	t.Run("audio shows format, duration, save-as, reveal, drag-out, and opens from detail click", func(t *testing.T) {
		audioEnv := nsgotest.Environment(core.Environment{
			OS:     core.OSWindows,
			Idiom:  core.IdiomDesktop,
			Locale: "en-US",
			Audio:  true,
		})
		app := nsgotest.StartApp(t, appWithDataDir(t.TempDir()), audioEnv)
		app.AudioDurations = map[string]time.Duration{
			audioPath: 95 * time.Second,
		}
		app.SaveFile = func(r nsgotest.FileSave) string {
			return filepath.Join(t.TempDir(), r.Name)
		}
		simulateFilesCopy(app, []string{audioPath})

		app.HotKey("alt+v")
		panel := app.Surface("id:main-panel")
		if !panel.Exists("id:detail-media-open-preview") {
			t.Fatal("expected clickable detail-media-open-preview for audio clip")
		}
		panel.Press("id:detail-media-open-preview")
		preview := app.Surface("id:preview-panel")
		if got := lastWindowAction(preview.Window()); got != nsgotest.WindowShow && got != nsgotest.WindowOrderFront {
			t.Fatalf("expected preview opened from audio detail click, got %q", got)
		}

		if got := panel.Find("id:preview-file-format").Text; got != "MP3" {
			t.Fatalf("audio format = %q, want MP3", got)
		}
		// Duration metadata preloads automatically before pressing Play.
		waitForSurfaceCondition(t, app, "audio duration metadata 1:35 preloaded before Play", func() bool {
			return preview.Exists("id:preview-audio-time") && strings.HasSuffix(preview.Find("id:preview-audio-time").Text, "/ 1:35")
		})
		panel.Press("id:action-save-file")
		app.Settle()
		if len(app.Saves) != 1 || app.Saves[0].Path != audioPath || app.Saves[0].Name != "podcast.mp3" {
			t.Fatalf("audio Saves = %+v, want Path=%q Name=podcast.mp3", app.Saves, audioPath)
		}
		dragged := preview.DragFilesOut("id:preview-audio-card", core.DragCopied)
		if len(dragged) != 1 || dragged[0] != audioPath {
			t.Fatalf("DragFilesOut(preview-audio-card) = %v, want [%q]", dragged, audioPath)
		}
	})

	t.Run("video and file show format, save-as, reveal, drag-out, and video opens from detail click", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithDataDir(t.TempDir()), desktopEnv(core.OSWindows))
		app.SaveFile = func(r nsgotest.FileSave) string {
			return filepath.Join(t.TempDir(), r.Name)
		}
		simulateFilesCopy(app, []string{videoPath})
		app.HotKey("alt+v")
		panel := app.Surface("id:main-panel")
		if !panel.Exists("id:detail-media-open-preview") {
			t.Fatal("expected clickable detail-media-open-preview for video clip")
		}
		panel.Press("id:detail-media-open-preview")
		preview := app.Surface("id:preview-panel")
		if got := panel.Find("id:preview-file-format").Text; got != "MP4" {
			t.Fatalf("video format = %q, want MP4", got)
		}
		draggedVid := panel.DragFilesOut("id:detail-media-open-preview", core.DragCopied)
		if len(draggedVid) != 1 || draggedVid[0] != videoPath {
			t.Fatalf("DragFilesOut(detail-media-open-preview) = %v, want [%q]", draggedVid, videoPath)
		}
		// Video preview stage keeps DragFiles off so pointer events reach native controls.
		if len(preview.Find("id:preview-video").Props.DragFileList()) != 0 {
			t.Fatalf("expected preview-video not to carry DragFiles over native controls")
		}

		// Close, copy file, open preview.
		preview.Key("escape")
		simulateFilesCopy(app, []string{filePath})
		panel.Key("space")
		if got := panel.Find("id:preview-file-format").Text; got != "PDF" {
			t.Fatalf("file format = %q, want PDF", got)
		}
		panel.Press("id:action-save-file")
		app.Settle()
		if len(app.Saves) != 1 || app.Saves[0].Path != filePath || app.Saves[0].Name != "spec.pdf" {
			t.Fatalf("file Saves = %+v, want Path=%q Name=spec.pdf", app.Saves, filePath)
		}
		draggedFile := preview.DragFilesOut("id:preview-file-card", core.DragCopied)
		if len(draggedFile) != 1 || draggedFile[0] != filePath {
			t.Fatalf("DragFilesOut(preview-file-card) = %v, want [%q]", draggedFile, filePath)
		}
	})

	t.Run("zero-byte file still shows size row and Save As button", func(t *testing.T) {
		emptyPath := filepath.Join(srcDir, "empty.txt")
		if err := os.WriteFile(emptyPath, nil, 0o600); err != nil {
			t.Fatalf("write empty.txt: %v", err)
		}
		app := nsgotest.StartApp(t, appWithDataDir(t.TempDir()), desktopEnv(core.OSWindows))
		simulateFilesCopy(app, []string{emptyPath})
		panel, _ := openPreviewForLatestClip(t, app)
		waitForSurfaceCondition(t, app, "empty file size 0 B and save button", func() bool {
			return panel.Exists("id:preview-file-size") &&
				panel.Find("id:preview-file-size").Text == "0 B" &&
				panel.Exists("id:action-save-file")
		})
	})
}

type fakeStructuredOCRAdapter struct {
	res clip.OCRResult
}

func (f *fakeStructuredOCRAdapter) Recognize(_ context.Context, _ []byte) (string, error) {
	return f.res.Text, nil
}

func (f *fakeStructuredOCRAdapter) RecognizeStructured(_ context.Context, _ []byte) (clip.OCRResult, error) {
	return f.res, nil
}

func makeSizedPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, color.RGBA{R: 240, G: 240, B: 240, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestPreviewLiveTextOverlayAlignsZoomPanPersistsAndCopiesSelection(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	ocr := &fakeStructuredOCRAdapter{
		res: clip.OCRResult{
			Text: "Hello Live\n世界",
			Blocks: []clip.OCRBlock{
				{Text: "Hello Live", X: 0.1, Y: 0.2, Width: 0.3, Height: 0.1},
				{Text: "世界", X: 0.5, Y: 0.6, Width: 0.2, Height: 0.1},
			},
		},
	}

	makeApp := func(adapter clip.OCR) func(*core.Scope) {
		return func(cx *core.Scope) {
			store, err := bbolt.Open(dataDir)
			if err != nil {
				panic(err)
			}
			cx.Cleanup(func() { _ = store.Close() })
			cb := ui.NewClipboard(cx)
			svc := clip.NewService(clip.ServiceOptions{
				Store:     store,
				Media:     store,
				Clipboard: cb,
				OCR:       adapter,
				Now:       cx.WallTime,
			})
			ui.NewApp(svc, ui.WithClipboard(cb), ui.WithDragExportDir(filepath.Join(dataDir, "drag-export")), ui.WithSettingsStore(store), ui.WithOCR(adapter)).Mount(cx)
		}
	}

	// 1. Capture image, wait for structured OCR completion; overlay stays OFF by default until toggled ON.
	t.Run("capture and recognize structured OCR", func(t *testing.T) {
		app := nsgotest.StartApp(t, makeApp(ocr), desktopEnv(core.OSWindows))
		simulateImageCopy(app, makeSizedPNG(t, 200, 100))
		_, preview := openPreviewForLatestClip(t, app)
		waitForSurfaceCondition(t, app, "live text toggle button appears", func() bool {
			return preview.Exists("id:preview-live-text-toggle")
		})
		if preview.Exists("id:preview-ocr-overlay") {
			t.Fatal("expected preview-ocr-overlay hidden by default when opening Preview Panel")
		}
		preview.Press("id:preview-live-text-toggle")
		app.Settle()
		waitForSurfaceCondition(t, app, "live text overlay appears after toggle", func() bool {
			return preview.Exists("id:preview-ocr-overlay") &&
				preview.Exists("id:preview-ocr-box-0") &&
				preview.Exists("id:preview-ocr-block-0") &&
				preview.Exists("id:preview-ocr-block-1")
		})
	})

	// 2. Restart app on same dataDir with nil OCR adapter -> persisted OCRBlocks render once toggled ON.
	t.Run("persists across restart, scales with zoom/pan, copies selection, toggles", func(t *testing.T) {
		app2 := nsgotest.StartApp(t, makeApp(nil), desktopEnv(core.OSWindows))
		panel2, preview2 := openPreviewForLatestClip(t, app2)
		if !preview2.Exists("id:preview-live-text-toggle") {
			t.Fatal("expected preview-live-text-toggle visible for persisted OCRBlocks")
		}
		if preview2.Exists("id:preview-ocr-overlay") {
			t.Fatal("expected preview-ocr-overlay OFF by default after restart")
		}

		preview2.Press("id:preview-live-text-toggle")
		app2.Settle()
		if !preview2.Exists("id:preview-ocr-overlay") || !preview2.Exists("id:preview-ocr-box-0") || !preview2.Exists("id:preview-ocr-block-0") || !preview2.Exists("id:preview-ocr-block-1") {
			t.Fatal("expected persisted Live Text overlay blocks after toggling ON")
		}

		// Translucent backdrop and crisp foreground color must be set.
		boxView := preview2.Find("id:preview-ocr-box-0")
		if boxView.Style.Background == 0 {
			t.Fatal("expected preview-ocr-box-0 to have a non-zero translucent Background")
		}
		blockView := preview2.Find("id:preview-ocr-block-0")
		if blockView.TextStyle.Color == 0 {
			t.Fatal("expected preview-ocr-block-0 to have a non-zero readable foreground Color")
		}

		// 3. Box bounds scale proportionally with zoom (100% -> 200%) and overlay pan matches image pan.
		b0Before := boxView.Frame
		preview2.Press("id:preview-zoom-in")
		preview2.Press("id:preview-zoom-in")
		app2.Settle()
		b0After := preview2.Find("id:preview-ocr-box-0").Frame
		if b0After.Size.Width <= b0Before.Size.Width*1.8 || b0After.Origin.X <= b0Before.Origin.X*1.8 {
			t.Fatalf("expected box-0 to scale ~2x on 100%%->200%% zoom: before=%+v after=%+v", b0Before, b0After)
		}

		preview2.Pan("id:preview-image-viewport", core.Point{X: 10, Y: 10}, core.Point{X: 45, Y: 30})
		app2.Settle()
		imgT := preview2.Find("id:preview-image").Style.Transform
		ovFrame := preview2.Find("id:preview-ocr-overlay").Frame
		if ovFrame.Origin.X != imgT.TranslateX || ovFrame.Origin.Y != imgT.TranslateY {
			t.Fatalf("overlay frame origin (%v, %v) != image transform (%v, %v)",
				ovFrame.Origin.X, ovFrame.Origin.Y, imgT.TranslateX, imgT.TranslateY)
		}

		// 4. Drag-select a substring through unified preview-ocr-overlay -> copy button appears and copies without self-echo.
		overlayView := preview2.Find("id:preview-ocr-overlay")
		if overlayView.Props.PointerEvents != core.PointerEventsBoxNone {
			t.Fatalf("expected preview-ocr-overlay PointerEventsBoxNone so blank areas still pan image, got %v", overlayView.Props.PointerEvents)
		}
		if got := preview2.Find("id:preview-ocr-box-0").Props.PointerEvents; got != core.PointerEventsOn {
			t.Fatalf("expected preview-ocr-box-0 PointerEventsOn so text drags select, got %v", got)
		}
		preview2.SelectTextRange("id:preview-ocr-overlay", "id:preview-ocr-block-0", 0, "id:preview-ocr-block-0", 5)
		app2.Settle()
		if !preview2.Exists("id:preview-ocr-copy-selection") {
			t.Fatal("expected preview-ocr-copy-selection button after selecting overlay text")
		}
		app2.Clipboard = "before-copy"
		preview2.Press("id:preview-ocr-copy-selection")
		if app2.Clipboard != "Hello" {
			t.Fatalf("clipboard after Copy Selection = %q, want %q", app2.Clipboard, "Hello")
		}
		app2.Clipboard = "before-mod-c"
		preview2.Key("ctrl+c")
		if app2.Clipboard != "Hello" {
			t.Fatalf("clipboard after mod+c = %q, want %q", app2.Clipboard, "Hello")
		}
		app2.Advance(500 * time.Millisecond)
		if panel2.Exists("id:clip-row-1") {
			t.Fatal("expected Live Text copy suppressed from Clip History (only 1 image clip should exist)")
		}

		// 4b. Cross-line selection across block-0 and block-1 joins lines with '\n' and preserves pan.
		preview2.SelectTextRange("id:preview-ocr-overlay", "id:preview-ocr-block-0", 6, "id:preview-ocr-block-1", 2)
		app2.Settle()
		app2.Clipboard = "before-multiline"
		preview2.Press("id:preview-ocr-copy-selection")
		if app2.Clipboard != "Live\n世界" {
			t.Fatalf("clipboard after cross-line Copy Selection = %q, want %q", app2.Clipboard, "Live\n世界")
		}

		// 5. Toggle hides and restores the Live Text overlay.
		preview2.Press("id:preview-live-text-toggle")
		app2.Settle()
		if preview2.Exists("id:preview-ocr-overlay") {
			t.Fatal("expected preview-ocr-overlay hidden after toggling Live Text off")
		}
		preview2.Press("id:preview-live-text-toggle")
		app2.Settle()
		if !preview2.Exists("id:preview-ocr-overlay") {
			t.Fatal("expected preview-ocr-overlay restored after toggling Live Text on")
		}

		// 6. Closing and reopening Preview Panel resets Live Text back to OFF.
		preview2.Key("escape")
		app2.Settle()
		panel2.Key("space")
		app2.Settle()
		preview2 = app2.Surface("id:preview-panel")
		if preview2.Exists("id:preview-ocr-overlay") {
			t.Fatal("expected closing and reopening Preview Panel to reset Live Text OFF")
		}
	})

	// 3. Legacy image clip with OCRText but no OCRBlocks shows toggle immediately and auto-backfills coordinates.
	t.Run("legacy image clip auto-backfills OCRBlocks on preview open", func(t *testing.T) {
		legacyDir := t.TempDir()
		store, err := bbolt.Open(legacyDir)
		if err != nil {
			t.Fatalf("open legacy store: %v", err)
		}
		legacySvc := clip.NewService(clip.ServiceOptions{Store: store, Media: store, Now: time.Now})
		c, _, err := legacySvc.Capture(context.Background(), clip.CaptureInput{
			Kind:      clip.KindImage,
			ImageData: makeSizedPNG(t, 200, 100),
		})
		if err != nil {
			_ = store.Close()
			t.Fatalf("capture legacy image: %v", err)
		}
		if _, err := legacySvc.UpdateOCR(context.Background(), c.ID, "Legacy OCR Text"); err != nil {
			_ = store.Close()
			t.Fatalf("update legacy ocr text: %v", err)
		}
		_ = store.Close()

		app3 := nsgotest.StartApp(t, func(cx *core.Scope) {
			s, err := bbolt.Open(legacyDir)
			if err != nil {
				panic(err)
			}
			cx.Cleanup(func() { _ = s.Close() })
			cb := ui.NewClipboard(cx)
			svc := clip.NewService(clip.ServiceOptions{
				Store:     s,
				Media:     s,
				Clipboard: cb,
				OCR:       ocr,
				Now:       cx.WallTime,
			})
			ui.NewApp(svc, ui.WithClipboard(cb), ui.WithDragExportDir(filepath.Join(legacyDir, "drag-export")), ui.WithSettingsStore(s), ui.WithOCR(ocr)).Mount(cx)
		}, desktopEnv(core.OSWindows))

		_, preview3 := openPreviewForLatestClip(t, app3)
		if !preview3.Exists("id:preview-live-text-toggle") {
			t.Fatal("expected preview-live-text-toggle visible immediately for legacy image clip")
		}
		preview3.Press("id:preview-live-text-toggle")
		waitForSurfaceCondition(t, app3, "legacy image auto-backfills OCRBlocks", func() bool {
			return preview3.Exists("id:preview-ocr-overlay") &&
				preview3.Exists("id:preview-ocr-box-0") &&
				preview3.Exists("id:preview-ocr-block-0")
		})
	})
}

func TestDetailMetadataTruncationTooltipAndSelection(t *testing.T) {
	skipIfUnsupportedTarget(t)

	srcDir := t.TempDir()
	longName := "very-long-quarterly-engineering-architecture-review-document-final-v2.pdf"
	longPath := filepath.Join(srcDir, "deeply", "nested", "folder", "structure", "for", "metadata", longName)
	if err := os.MkdirAll(filepath.Dir(longPath), 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(longPath, make([]byte, 2048), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	dataDir := t.TempDir()
	store, err := bbolt.Open(dataDir)
	if err != nil {
		t.Fatalf("bbolt.Open: %v", err)
	}
	now := time.Now().UTC().Add(-2 * time.Minute)
	if err := store.Save(context.Background(), clip.Clip{
		ID:        "file-long-meta",
		Kind:      clip.KindFile,
		Hash:      clip.ComputeHash(clip.KindFile, []byte(longPath)),
		FilePath:  longPath,
		FileName:  longName,
		FileSize:  2048,
		Source:    "Visual Studio Code",
		CreatedAt: now,
		UpdatedAt: now,
	}); err != nil {
		_ = store.Close()
		t.Fatalf("store.Save: %v", err)
	}
	_ = store.Close()

	app := nsgotest.StartApp(t, appWithDataDir(dataDir), desktopEnv(core.OSWindows))
	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")

	// Name and Path rows in preview-meta-card constrain to a single line with tail ellipsis
	// and disable window drag on selectable text.
	nameView := panel.Find("id:preview-file-name")
	if nameView.MaxLines != 1 {
		t.Fatalf("preview-file-name MaxLines = %d, want 1", nameView.MaxLines)
	}
	if nameView.Ellipsize != core.EllipsizeTail {
		t.Fatalf("preview-file-name Ellipsize = %v, want %v", nameView.Ellipsize, core.EllipsizeTail)
	}
	if nameView.Props.Selectable != core.SelectableOn {
		t.Fatalf("preview-file-name Selectable = %v, want SelectableOn", nameView.Props.Selectable)
	}
	assertAncestorWindowDragOff(t, nameView, "preview-file-name")

	pathView := panel.Find("id:preview-file-path")
	if pathView.MaxLines != 1 {
		t.Fatalf("preview-file-path MaxLines = %d, want 1", pathView.MaxLines)
	}
	if pathView.Ellipsize != core.EllipsizeTail {
		t.Fatalf("preview-file-path Ellipsize = %v, want %v", pathView.Ellipsize, core.EllipsizeTail)
	}
	if pathView.Props.Selectable != core.SelectableOn {
		t.Fatalf("preview-file-path Selectable = %v, want SelectableOn", pathView.Props.Selectable)
	}
	assertAncestorWindowDragOff(t, pathView, "preview-file-path")

	// Hovering preview-file-name shows a tooltip with the full untruncated name.
	nameQuery := `text:"` + longName + `"`
	nameMatchesBefore := len(panel.Query(nameQuery))
	panel.Hover("id:preview-file-name")
	app.Advance(600 * time.Millisecond)
	waitForCondition(t, app, time.Second, func() bool {
		return len(panel.Query(nameQuery)) > nameMatchesBefore
	}, "tooltip displaying full preview-file-name")
	panel.HoverOut()
	app.Advance(100 * time.Millisecond)

	// Hovering preview-file-path shows a tooltip with the full untruncated path.
	// Quote the selector so POSIX paths starting with '/' are matched literally
	// instead of parsed as /pattern/flags regular expressions.
	pathQuery := `text:"` + longPath + `"`
	pathMatchesBefore := len(panel.Query(pathQuery))
	panel.Hover("id:preview-file-path")
	app.Advance(600 * time.Millisecond)
	waitForCondition(t, app, time.Second, func() bool {
		return len(panel.Query(pathQuery)) > pathMatchesBefore
	}, "tooltip displaying full preview-file-path")
	panel.HoverOut()

	// The top detail filename is a plain clickable ui.Link under WindowDragOff.
	if !panel.Exists("id:action-open-file") {
		t.Fatal("expected clickable action-open-file link in detail pane")
	}
	assertAncestorWindowDragOff(t, panel.Find("id:action-open-file"), "detail-top-filename-link")

	// Standard metadata rows (Kind / Source / Time) and file metadata rows (Size / Format)
	// disable window drag and allow selection consistently.
	for _, tc := range []struct {
		name string
		val  string
	}{
		{"Kind", "File"},
		{"Source", "Visual Studio Code"},
		{"Time", "Just now"},
		{"Size", "2.0 KB"},
		{"Format", "PDF"},
	} {
		v := panel.Find("id:detail-scroll-content >> text:" + tc.val)
		if v.Props.Selectable != core.SelectableOn {
			t.Fatalf("metadata %s (%q) Selectable = %v, want SelectableOn", tc.name, tc.val, v.Props.Selectable)
		}
		assertAncestorWindowDragOff(t, v, "meta-"+tc.name)
	}

	t.Run("connected sync metadata row disables window drag and is selectable", func(t *testing.T) {
		gh := newTestGitHubServer(t, "alice", "gopaste-sync")
		syncDataDir := t.TempDir()
		syncApp := nsgotest.StartApp(
			t,
			makeSyncTestApp(syncDataDir, gh, nil, ui.WithSyncSchedule(1*time.Second, 5*time.Second, 2*time.Second)),
			desktopEnv(core.OSWindows),
			nsgotest.Secrets(map[string]string{github.SecretTokenKey: "gho_preseeded"}),
		)
		simulateCopy(syncApp, "sync metadata selection check")
		syncApp.HotKey("alt+v")
		syncPanel := syncApp.Surface("id:main-panel")
		waitForCondition(t, syncApp, 2*time.Second, func() bool {
			return syncPanel.Exists("id:detail-meta-sync-value")
		}, "connected detail-meta-sync-value")
		syncVal := syncPanel.Find("id:detail-meta-sync-value")
		if syncVal.Props.Selectable != core.SelectableOn {
			t.Fatalf("detail-meta-sync-value Selectable = %v, want SelectableOn", syncVal.Props.Selectable)
		}
		assertAncestorWindowDragOff(t, syncVal, "detail-meta-sync-value")
	})
}

func TestPreviewVideoMissingAndErrorFallback(t *testing.T) {
	skipIfUnsupportedTarget(t)

	t.Run("missing video shows compact placeholder instead of video view", func(t *testing.T) {
		dataDir := t.TempDir()
		srcDir := t.TempDir()
		missingPath := filepath.Join(srcDir, "deleted.mp4")
		now := time.Now().UTC()
		seed := clip.Clip{
			ID:        "vid-missing",
			Kind:      clip.KindVideo,
			Hash:      clip.ComputeHash(clip.KindVideo, []byte(missingPath)),
			FilePath:  missingPath,
			FileName:  "deleted.mp4",
			CreatedAt: now,
			UpdatedAt: now,
		}
		app := nsgotest.StartApp(t, appWithSeededStore(t, dataDir, []clip.Clip{seed}), desktopEnv(core.OSWindows))
		app.HotKey("alt+v")
		panel := app.Surface("id:main-panel")
		waitForSurfaceCondition(t, app, "missing video placeholders in main panel", func() bool {
			return panel.Exists("id:clip-thumb-missing-0") && panel.Exists("id:detail-media-missing")
		})
		panel.Key("down")
		panel.Key("up")
		panel.Key("space")
		preview := app.Surface("id:preview-panel")
		waitForSurfaceCondition(t, app, "missing video placeholder in preview", func() bool {
			return preview.Exists("id:preview-video-missing")
		})
		if preview.Exists("id:preview-video") {
			t.Fatal("expected core.Video not mounted when video file is missing")
		}
	})

	t.Run("video playback error shows fallback message and external open button", func(t *testing.T) {
		srcDir := t.TempDir()
		videoPath := filepath.Join(srcDir, "broken.mp4")
		if err := os.WriteFile(videoPath, []byte("not-a-valid-mp4"), 0o600); err != nil {
			t.Fatalf("write broken.mp4: %v", err)
		}
		app := nsgotest.StartApp(t, appWithDataDir(t.TempDir()), desktopEnv(core.OSWindows))
		simulateFilesCopy(app, []string{videoPath})

		_, preview := openPreviewForLatestClip(t, app)
		if !preview.Exists("id:preview-video") {
			t.Fatal("expected preview-video mounted before playback error")
		}
		preview.VideoError("id:preview-video", "The video cannot be decoded. (0xC00D36C4)", core.MediaErrorOther)
		app.Settle()

		if !preview.Exists("id:preview-video-error") {
			t.Fatal("expected preview-video-error fallback message after OnError")
		}
		if !preview.Exists("id:preview-video-open-external") {
			t.Fatal("expected preview-video-open-external button after OnError")
		}
		preview.Press("id:preview-video-open-external")
		if len(app.OpenedFiles) != 1 || app.OpenedFiles[0].Path != videoPath {
			t.Fatalf("OpenedFiles = %+v, want [%s]", app.OpenedFiles, videoPath)
		}
	})
}
