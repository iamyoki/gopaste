package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func makeTestPNG(t *testing.T, r, g, b uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func pathToFileURL(p string) string {
	slash := filepath.ToSlash(p)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	return (&url.URL{Scheme: "file", Path: slash}).String()
}

func simulateImageCopy(app *nsgotest.App, pngData []byte, items ...core.ClipboardItem) {
	app.Clipboard = ""
	app.ClipboardFiles = nil
	app.ClipboardImage = pngData
	if len(items) > 0 {
		app.ClipboardItems = items
	} else {
		app.ClipboardItems = nil
	}
	app.ClipboardChangeCount++
	app.Advance(300 * time.Millisecond)
}

func simulateFilesCopy(app *nsgotest.App, paths []string, items ...core.ClipboardItem) {
	app.Clipboard = ""
	app.ClipboardImage = nil
	uris := make([]string, 0, len(paths))
	for _, p := range paths {
		uris = append(uris, pathToFileURL(p))
	}
	app.ClipboardFiles = uris
	if len(items) > 0 {
		app.ClipboardItems = items
	} else {
		app.ClipboardItems = nil
	}
	app.ClipboardChangeCount++
	app.Advance(300 * time.Millisecond)
}

func listMediaFiles(t *testing.T, dataDir string) []string {
	t.Helper()
	dir := filepath.Join(dataDir, "media")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatalf("ReadDir(%s): %v", dir, err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names
}

func TestImageCaptureDedupThumbnailWriteBackAndGC(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	// Use nil OCR so this test verifies image dedup/thumbnail/write-back/GC deterministically
	// without racing against asynchronous OS WinRT OCR on a 2×2 synthetic PNG.
	app := nsgotest.StartApp(t, appWithOCR(dataDir, nil), desktopEnv(core.OSWindows))

	imgA := makeTestPNG(t, 255, 0, 0)
	imgB := makeTestPNG(t, 0, 0, 255)

	simulateImageCopy(app, imgA)
	app.Advance(time.Second)
	simulateImageCopy(app, imgB)
	app.Advance(time.Second)
	// Duplicate imgA should promote without creating a third media file.
	simulateImageCopy(app, imgA)

	mediaFiles := listMediaFiles(t, dataDir)
	if len(mediaFiles) != 2 {
		t.Fatalf("expected 2 deduplicated media files, got %d: %v", len(mediaFiles), mediaFiles)
	}

	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")
	if !panel.Exists("id:clip-row-0") || !panel.Exists("id:clip-row-1") {
		t.Fatal("expected two image rows in main panel")
	}
	if panel.Exists("id:clip-row-2") {
		t.Fatal("expected no duplicate clip-row-2")
	}
	if !panel.Exists("id:clip-thumb-0") {
		t.Fatal("expected thumbnail rendered for image row 0")
	}
	if !panel.Exists("id:detail-media") {
		t.Fatal("expected media preview rendered in detail pane for selected image")
	}
	if got := panel.Find("id:detail-kind-icon").Props.Label; got != "Image" {
		t.Fatalf("expected detail-kind-icon Image for row 0, got %q", got)
	}

	// Select older image (row 1 = imgB), then Copy -> writes PNG bytes back and hides panel.
	panel.Press("id:clip-row-1")
	panel.Press("id:copy-btn")
	if !bytes.Equal(app.ClipboardImage, imgB) {
		t.Fatalf("expected clipboard image bytes to match imgB after copy")
	}
	reqs := panel.Window()
	if len(reqs) == 0 || reqs[len(reqs)-1].Action != nsgotest.WindowHide {
		t.Fatalf("expected panel hide after copy, got %+v", reqs)
	}

	// Self-write echo suppression: imgA must remain row 0 after polling again.
	app.Advance(500 * time.Millisecond)
	app.HotKey("alt+v")
	panel = app.Surface("id:main-panel")
	panel.Press("id:clip-row-0")
	panel.Press("id:copy-btn")
	if !bytes.Equal(app.ClipboardImage, imgA) {
		t.Fatalf("expected imgA to stay at clip-row-0 (no self-write echo)")
	}

	// Clear all via Settings danger dialog removes both orphan media files.
	app.ClickTray("index:0", core.MouseButtonRight)
	app.ChoosePopup("Settings")
	settingsWin := app.Surface("id:settings-window")
	settingsWin.Press("id:settings-clear-history-btn")
	settingsWin.Press("id:clear-confirm-btn")
	app.Advance(100 * time.Millisecond)
	if remaining := listMediaFiles(t, dataDir); len(remaining) != 0 {
		t.Fatalf("expected orphan media files GC'd after clear, got %v", remaining)
	}
}

func TestVideoAudioFileCaptureWriteBackAndOpenReveal(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	srcDir := t.TempDir()
	videoPath := filepath.Join(srcDir, "demo.mp4")
	audioPath := filepath.Join(srcDir, "voice.mp3")
	filePath := filepath.Join(srcDir, "report.pdf")
	for _, tc := range []struct {
		path string
		body []byte
	}{
		{videoPath, []byte("fake-video-bytes")},
		{audioPath, []byte("fake-audio")},
		{filePath, []byte("fake-pdf-contents")},
	} {
		if err := os.WriteFile(tc.path, tc.body, 0o600); err != nil {
			t.Fatalf("write %s: %v", tc.path, err)
		}
	}

	app := nsgotest.StartApp(t, appWithDataDir(dataDir), desktopEnv(core.OSWindows))

	simulateFilesCopy(app, []string{videoPath})
	app.Advance(time.Second)
	simulateFilesCopy(app, []string{audioPath})
	app.Advance(time.Second)
	simulateFilesCopy(app, []string{filePath})

	// Ref-only: no files should be copied into media/.
	if mediaFiles := listMediaFiles(t, dataDir); len(mediaFiles) != 0 {
		t.Fatalf("expected ref-only storage for file/video/audio, got media files %v", mediaFiles)
	}

	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")

	if got := panel.Find("id:detail-kind-icon").Props.Label; got != "File" {
		t.Fatalf("expected detail-kind-icon File for row 0, got %q", got)
	}
	if !panel.Exists("id:clip-row-0 >> text:report.pdf") {
		t.Fatal("expected report.pdf at clip-row-0")
	}
	if !panel.Exists("id:action-open-file") || !panel.Exists("id:action-reveal-file") {
		t.Fatal("expected open and reveal controls in detail pane for file clip")
	}
	panel.Press("id:clip-row-1")
	if got := panel.Find("id:detail-kind-icon").Props.Label; got != "Audio" {
		t.Fatalf("expected detail-kind-icon Audio for row 1, got %q", got)
	}
	if !panel.Exists("id:clip-row-1 >> text:voice.mp3") {
		t.Fatal("expected voice.mp3 at clip-row-1")
	}
	panel.Press("id:clip-row-2")
	if got := panel.Find("id:detail-kind-icon").Props.Label; got != "Video" {
		t.Fatalf("expected detail-kind-icon Video for row 2, got %q", got)
	}
	if !panel.Exists("id:clip-row-2 >> text:demo.mp4") {
		t.Fatal("expected demo.mp4 at clip-row-2")
	}
	panel.Press("id:clip-row-0")

	// Exercise Open and Reveal actions from the main detail pane for report.pdf.
	panel.Press("id:action-open-file")
	if len(app.OpenedFiles) != 1 || app.OpenedFiles[0].Path != filePath || app.OpenedFiles[0].Name != "report.pdf" {
		t.Fatalf("unexpected OpenedFiles: %+v", app.OpenedFiles)
	}
	panel.Press("id:action-reveal-file")
	if len(app.RevealedFiles) != 1 || app.RevealedFiles[0] != filePath {
		t.Fatalf("unexpected RevealedFiles: %+v", app.RevealedFiles)
	}

	// Open preview panel to confirm Open action stays available without metadata clutter.
	panel.Key("space")
	preview := app.Surface("id:preview-panel")
	if !preview.Exists("id:action-open-file") {
		t.Fatal("expected open control in preview panel for file clip")
	}
	if preview.Exists("id:preview-meta-card") {
		t.Fatal("expected metadata card removed from preview panel")
	}

	// Write-back via Shift+Enter writes report.pdf back to ClipboardFiles.
	app.ClipboardFiles = nil
	panel.Key("shift+enter")
	if len(app.ClipboardFiles) != 1 {
		t.Fatalf("expected 1 clipboard file URL after shift+enter, got %v", app.ClipboardFiles)
	}
	gotFile, err := core.FileFromURL(app.ClipboardFiles[0])
	if err != nil {
		t.Fatalf("FileFromURL(%q): %v", app.ClipboardFiles[0], err)
	}
	if gotFile.Path != filePath {
		t.Fatalf("write-back file path = %q, want %q", gotFile.Path, filePath)
	}

	// Select audio row and copy to verify Audio write-back and no echo suppression issue.
	app.HotKey("alt+v")
	panel = app.Surface("id:main-panel")
	panel.Press("id:clip-row-1")
	panel.Press("id:copy-btn")
	if len(app.ClipboardFiles) != 1 {
		t.Fatalf("expected 1 clipboard file URL after copying audio row, got %v", app.ClipboardFiles)
	}
	gotAudio, err := core.FileFromURL(app.ClipboardFiles[0])
	if err != nil || gotAudio.Path != audioPath {
		t.Fatalf("audio write-back got %+v err=%v, want %q", gotAudio, err, audioPath)
	}

	// Self-write echo suppression: report.pdf stays at row 0.
	app.Advance(500 * time.Millisecond)
	app.HotKey("alt+v")
	panel = app.Surface("id:main-panel")
	if !panel.Exists("id:clip-row-0 >> text:report.pdf") {
		t.Fatal("expected report.pdf to stay at clip-row-0 (no self-write echo)")
	}
}

func TestSensitiveImageAndFileClipsSkipped(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	srcDir := t.TempDir()
	secretPath := filepath.Join(srcDir, "secret.pdf")
	if err := os.WriteFile(secretPath, []byte("top-secret"), 0o600); err != nil {
		t.Fatalf("write secret.pdf: %v", err)
	}
	img := makeTestPNG(t, 12, 34, 56)

	app := nsgotest.StartApp(t, appWithDataDir(dataDir), desktopEnv(core.OSWindows))

	simulateImageCopy(app, img, core.ClipboardItem{
		Representations: []core.ClipboardRepresentation{
			{Type: "public.png", Data: img},
			{Type: "org.nspasteboard.ConcealedType"},
		},
	})
	simulateFilesCopy(app, []string{secretPath}, core.ClipboardItem{
		Representations: []core.ClipboardRepresentation{
			{Type: "public.file-url", Data: []byte(pathToFileURL(secretPath))},
			{Type: "ExcludeClipboardContentFromMonitorProcessing"},
		},
	})

	if mediaFiles := listMediaFiles(t, dataDir); len(mediaFiles) != 0 {
		t.Fatalf("expected no media saved for sensitive image, got %v", mediaFiles)
	}

	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")
	if panel.Exists("id:clip-row-0") {
		t.Fatal("expected sensitive image and file clips to be skipped")
	}
}
