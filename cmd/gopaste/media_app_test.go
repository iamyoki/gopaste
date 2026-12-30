package main

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"gopaste/internal/domain/clip"
	"gopaste/internal/ui"
)

func makeTestPNG(t *testing.T, r, g, b uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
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
	if panel.Exists("id:detail-kind-icon") {
		t.Fatal("expected detail-kind-icon removed for image row")
	}
	if !panel.Exists("text:Image") {
		t.Fatalf("expected Image metadata value for row 0, texts=%v", panel.Texts())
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
	settingsWin.Press("id:settings-delete-menu-btn")
	settingsWin.Press("id:delete-range-all")
	settingsWin.Press("id:delete-confirm-btn")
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

	if panel.Exists("id:detail-kind-icon") {
		t.Fatal("expected detail-kind-icon removed for file row")
	}
	if !panel.Exists("id:clip-row-0 >> text:report.pdf") {
		t.Fatal("expected report.pdf at clip-row-0")
	}
	if !panel.Exists("id:action-open-file") || !panel.Exists("id:action-reveal-file") {
		t.Fatal("expected open and reveal controls in detail pane for file clip")
	}
	panel.Press("id:clip-row-1")
	if !panel.Exists("text:Audio") {
		t.Fatalf("expected Audio metadata value for row 1, texts=%v", panel.Texts())
	}
	if !panel.Exists("id:clip-row-1 >> text:voice.mp3") {
		t.Fatal("expected voice.mp3 at clip-row-1")
	}
	panel.Press("id:clip-row-2")
	if !panel.Exists("text:Video") {
		t.Fatalf("expected Video metadata value for row 2, texts=%v", panel.Texts())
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

func TestClipListRowDragFilesAndPreservedInteractions(t *testing.T) {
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
		{audioPath, []byte("fake-audio-bytes")},
		{filePath, []byte("fake-pdf-bytes")},
	} {
		if err := os.WriteFile(tc.path, tc.body, 0o600); err != nil {
			t.Fatalf("write %s: %v", tc.path, err)
		}
	}

	paster := &fakePaster{}
	app := nsgotest.StartApp(t, appWithPaster(dataDir, paster), desktopEnv(core.OSWindows))

	// Capture newest-last order:
	// row 6: color, row 5: link, row 4: text, row 3: video, row 2: audio, row 1: file, row 0: image
	simulateCopy(app, "#ff5500")
	app.Advance(time.Second)
	simulateCopy(app, "https://example.com/item")
	app.Advance(time.Second)
	simulateCopy(app, "plain draggable test text")
	app.Advance(time.Second)
	simulateFilesCopy(app, []string{videoPath})
	app.Advance(time.Second)
	simulateFilesCopy(app, []string{audioPath})
	app.Advance(time.Second)
	simulateFilesCopy(app, []string{filePath})
	app.Advance(time.Second)
	simulateImageCopy(app, makeTestPNG(t, 12, 34, 56))

	mediaFiles := listMediaFiles(t, dataDir)
	if len(mediaFiles) != 1 {
		t.Fatalf("expected 1 image media file, got %v", mediaFiles)
	}
	imgPath := filepath.Join(dataDir, "media", mediaFiles[0])

	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")

	// File/media rows expose DragFiles with their resolved paths.
	dragCases := []struct {
		selector string
		wantPath string
		label    string
	}{
		{"id:clip-row-0", imgPath, "image"},
		{"id:clip-row-1", filePath, "file"},
		{"id:clip-row-2", audioPath, "audio"},
		{"id:clip-row-3", videoPath, "video"},
	}
	for _, tc := range dragCases {
		got := panel.DragFilesOut(tc.selector, core.DragCopied)
		if len(got) != 1 || got[0] != tc.wantPath {
			t.Fatalf("%s DragFilesOut(%s) = %v, want [%q]", tc.label, tc.selector, got, tc.wantPath)
		}
	}

	// Text, Link, and Color rows drag a generated cached file out: NSGo 0.8
	// drags files to external apps, while desktop.StartDrag only carries
	// application-defined value types.
	linkExt := ".url"
	if runtime.GOOS == "darwin" {
		linkExt = ".webloc"
	}
	for _, tc := range []struct {
		selector string
		label    string
		ext      string
		contains string
	}{
		{"id:clip-row-4", "text", ".txt", "plain draggable test text"},
		{"id:clip-row-5", "link", linkExt, "https://example.com/item"},
		{"id:clip-row-6", "color", ".txt", "#ff5500"},
	} {
		got := panel.DragFilesOut(tc.selector, core.DragCopied)
		if len(got) != 1 {
			t.Fatalf("%s DragFilesOut(%s) = %v, want one generated file", tc.label, tc.selector, got)
		}
		if ext := filepath.Ext(got[0]); ext != tc.ext {
			t.Fatalf("%s generated drag file ext = %q, want %q (path %q)", tc.label, ext, tc.ext, got[0])
		}
		data, err := os.ReadFile(got[0])
		if err != nil {
			t.Fatalf("%s drag file %q unreadable: %v", tc.label, got[0], err)
		}
		if !strings.Contains(string(data), tc.contains) {
			t.Fatalf("%s drag file content = %q, want substring %q", tc.label, string(data), tc.contains)
		}
	}

	// Detail link and color swatch also drag out the generated file.
	panel.Press("id:clip-row-5")
	if got := panel.DragFilesOut("id:detail-link", core.DragCopied); len(got) != 1 || filepath.Ext(got[0]) != linkExt {
		t.Fatalf("detail-link DragFilesOut = %v, want one %s file", got, linkExt)
	}
	panel.Press("id:clip-row-6")
	if got := panel.DragFilesOut("id:color-swatch-preview", core.DragCopied); len(got) != 1 || filepath.Ext(got[0]) != ".txt" {
		t.Fatalf("color-swatch-preview DragFilesOut = %v, want one .txt file", got)
	}

	// Short single click on a draggable file row selects it without hiding the panel.
	panel.Press("id:clip-row-1")
	if !panel.Find("id:clip-row-1").Props.Selected {
		t.Fatal("expected single click on clip-row-1 (file) to select it")
	}
	if !panel.Exists("id:preview-file-name") || panel.Find("id:preview-file-name").Text != "report.pdf" {
		t.Fatal("expected detail pane to show report.pdf after selecting clip-row-1")
	}
	if got := lastSurfaceWindowAction(panel); got == nsgotest.WindowHide {
		t.Fatal("expected panel to stay visible after single click on draggable row")
	}

	// Clicking pin button on a draggable row toggles pinning (promoting report.pdf to row 0) without hiding or triggering paste.
	if panel.Find("id:pin-btn-1").Props.Selected {
		t.Fatal("expected clip-row-1 unpinned initially")
	}
	panel.Press("id:pin-btn-1")
	if !panel.Exists("id:clip-row-0 >> text:report.pdf") || !panel.Find("id:pin-btn-0").Props.Selected {
		t.Fatal("expected pin-btn-1 to pin and promote report.pdf to clip-row-0")
	}
	if got := lastSurfaceWindowAction(panel); got == nsgotest.WindowHide {
		t.Fatal("expected panel to stay visible after clicking pin button on draggable row")
	}
	if paster.calls.Load() != 0 {
		t.Fatalf("pin click triggered paster %d times, want 0", paster.calls.Load())
	}

	// Double click on a draggable file row triggers Auto-Paste.
	app.ClipboardFiles = nil
	panel.DoublePress("id:clip-row-0")
	if len(app.ClipboardFiles) != 1 {
		t.Fatalf("after double-click on file row ClipboardFiles = %v, want 1 item", app.ClipboardFiles)
	}
	gotFile, err := core.FileFromURL(app.ClipboardFiles[0])
	if err != nil || gotFile.Path != filePath {
		t.Fatalf("after double-click ClipboardFiles[0] = %+v (err=%v), want %q", gotFile, err, filePath)
	}
	if got := lastSurfaceWindowAction(panel); got != nsgotest.WindowHide {
		t.Fatalf("after double-click window action = %q, want %q", got, nsgotest.WindowHide)
	}
	app.Advance(60 * time.Millisecond)
	app.WaitUntil(time.Second, func() bool { return paster.calls.Load() == 1 })
}

func TestClipListRowDragFilesMissingFileGuard(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	srcDir := t.TempDir()
	gonePath := filepath.Join(srcDir, "gone.pdf")
	if err := os.WriteFile(gonePath, []byte("temporary-pdf"), 0o600); err != nil {
		t.Fatalf("write %s: %v", gonePath, err)
	}

	t.Run("capture file", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithDataDir(dataDir), desktopEnv(core.OSWindows))
		simulateFilesCopy(app, []string{gonePath})
	})

	if err := os.Remove(gonePath); err != nil {
		t.Fatalf("remove %s: %v", gonePath, err)
	}

	t.Run("clears DragFiles after restart when file is missing", func(t *testing.T) {
		restarted := nsgotest.StartApp(t, appWithDataDir(dataDir), desktopEnv(core.OSWindows))
		restarted.HotKey("alt+v")
		panel := restarted.Surface("id:main-panel")
		waitForSurfaceCondition(t, restarted, "missing file row clears DragFiles", func() bool {
			return len(panel.Find("id:clip-row-0").Props.DragFileList()) == 0
		})
	})
}

func TestImageFileCaptureRefOnlyPreviewOCRWriteBackAndActions(t *testing.T) {
	skipIfUnsupportedTarget(t)

	srcDir := t.TempDir()
	imgPath := filepath.Join(srcDir, "photo.png")
	pngBytes := makeTestPNG(t, 20, 180, 90)
	if err := os.WriteFile(imgPath, pngBytes, 0o600); err != nil {
		t.Fatalf("write photo.png: %v", err)
	}

	// Oversized valid PNG (>10 MiB) by appending zero padding after IEND — still decodes as 2x2 PNG.
	bigImgPath := filepath.Join(srcDir, "wallpaper.PNG")
	bigBytes := make([]byte, (10<<20)+1024)
	copy(bigBytes, pngBytes)
	if err := os.WriteFile(bigImgPath, bigBytes, 0o600); err != nil {
		t.Fatalf("write wallpaper.PNG: %v", err)
	}

	t.Run("classifies local image files as Image ref-only with OCR preview actions and write-back", func(t *testing.T) {
		dataDir := t.TempDir()
		fakeOCR := newGatedOCR()
		app := nsgotest.StartApp(t, appWithOCR(dataDir, fakeOCR), desktopEnv(core.OSWindows))

		simulateFilesCopy(app, []string{imgPath})
		waitForOCRStart(t, fakeOCR.started, 1)
		fakeOCR.release <- ocrCallResult{text: "Photo Banner"}

		app.Advance(time.Second)
		simulateFilesCopy(app, []string{bigImgPath})
		waitForOCRStart(t, fakeOCR.started, 2)
		fakeOCR.release <- ocrCallResult{text: "Wallpaper 4K"}

		waitForSurfaceCondition(t, app, "OCR text populated", func() bool {
			app.HotKey("alt+v")
			p := app.Surface("id:main-panel")
			return p.Exists("id:clip-row-0 >> text:Wallpaper 4K") && p.Exists("id:clip-row-1 >> text:Photo Banner")
		})

		// Only photo.png (<= 10 MiB) is cached locally; wallpaper.PNG (> 10 MiB) skips caching.
		if mediaFiles := listMediaFiles(t, dataDir); len(mediaFiles) != 1 {
			t.Fatalf("expected 1 cached media file for <=10 MiB local image, got %v", mediaFiles)
		}

		panel := app.Surface("id:main-panel")
		if !panel.Exists("id:clip-thumb-0") || !panel.Exists("id:clip-thumb-1") {
			t.Fatal("expected thumbnails rendered for file-referenced image rows")
		}
		if !panel.Exists("id:detail-media") {
			t.Fatal("expected detail media preview for >10 MiB file-referenced image")
		}
		if !panel.Exists("text:Image") {
			t.Fatalf("expected Image metadata value for >10 MiB file-referenced image, texts=%v", panel.Texts())
		}
		if !panel.Exists("id:action-open-file") || !panel.Exists("id:action-reveal-file") || !panel.Exists("id:action-save-file") {
			t.Fatal("expected open, reveal, and save-as actions for file-referenced image clip")
		}
		if got := panel.Find("id:preview-file-name").Text; got != "wallpaper.PNG" {
			t.Fatalf("preview-file-name = %q, want wallpaper.PNG", got)
		}
		if got := panel.Find("id:preview-file-path").Text; got != bigImgPath {
			t.Fatalf("preview-file-path = %q, want %q", got, bigImgPath)
		}
		if !panel.Exists("id:preview-file-size") || !panel.Exists("id:preview-file-format") {
			t.Fatal("expected size and format metadata for file-referenced image clip")
		}

		// Exercise DragFilesOut on the >10 MiB file-referenced Image clip row.
		dragged := panel.DragFilesOut("id:clip-row-0", core.DragCopied)
		if len(dragged) != 1 || dragged[0] != bigImgPath {
			t.Fatalf("DragFilesOut(clip-row-0) = %v, want [%q]", dragged, bigImgPath)
		}

		// Exercise Open and Reveal actions.
		panel.Press("id:action-open-file")
		if len(app.OpenedFiles) != 1 || app.OpenedFiles[0].Path != bigImgPath {
			t.Fatalf("unexpected OpenedFiles: %+v", app.OpenedFiles)
		}
		panel.Press("id:action-reveal-file")
		if len(app.RevealedFiles) != 1 || app.RevealedFiles[0] != bigImgPath {
			t.Fatalf("unexpected RevealedFiles: %+v", app.RevealedFiles)
		}

		// Open Preview Panel and confirm image preview, OCR card, and Open action render without metadata card.
		panel.Key("down")
		panel.Key("up")
		panel.Key("space")
		preview := app.Surface("id:preview-panel")
		if !preview.Exists("id:preview-image") {
			t.Fatal("expected preview-image in Preview Panel for file-referenced image clip")
		}
		if !preview.Exists("id:preview-ocr-card") {
			t.Fatal("expected preview-ocr-card in Preview Panel for file-referenced image clip")
		}
		if !preview.Exists("id:action-open-file") {
			t.Fatal("expected action-open-file in Preview Panel for file-referenced image clip")
		}
		if preview.Exists("id:preview-meta-card") {
			t.Fatal("expected no preview-meta-card in Preview Panel")
		}

		// Copy writes original file path back to ClipboardFiles (not ClipboardImage).
		app.ClipboardFiles = nil
		app.ClipboardImage = nil
		panel.Press("id:clip-row-1")
		panel.Press("id:copy-btn")
		if len(app.ClipboardImage) != 0 {
			t.Fatalf("expected ClipboardImage empty when original file exists, got %d bytes", len(app.ClipboardImage))
		}
		if len(app.ClipboardFiles) != 1 {
			t.Fatalf("expected 1 clipboard file URL after copy, got %v", app.ClipboardFiles)
		}
		gotFile, err := core.FileFromURL(app.ClipboardFiles[0])
		if err != nil || gotFile.Path != imgPath {
			t.Fatalf("write-back got %+v err=%v, want %q", gotFile, err, imgPath)
		}
	})

	t.Run("historical File clip for image path stays untouched", func(t *testing.T) {
		dataDir := t.TempDir()
		now := time.Now().UTC()
		seed := clip.Clip{
			ID:        "legacy-file-img",
			Kind:      clip.KindFile,
			Hash:      clip.ComputeHash(clip.KindFile, []byte(imgPath)),
			FilePath:  imgPath,
			FileName:  "photo.png",
			FileSize:  int64(len(pngBytes)),
			CreatedAt: now,
			UpdatedAt: now,
		}
		app := nsgotest.StartApp(t, appWithSeededStore(t, dataDir, []clip.Clip{seed}), desktopEnv(core.OSWindows))
		app.HotKey("alt+v")
		panel := app.Surface("id:main-panel")
		if !panel.Exists("id:clip-row-0 >> text:photo.png") {
			t.Fatal("expected historical File clip photo.png listed")
		}
		if !panel.Exists("text:File") {
			t.Fatalf("expected historical File clip to remain KindFile, texts=%v", panel.Texts())
		}
	})
}

func TestMissingSourceFilePlaceholdersAndDisabledActions(t *testing.T) {
	skipIfUnsupportedTarget(t)

	t.Run("missing uncached image shows compact placeholders and disables file actions", func(t *testing.T) {
		dataDir := t.TempDir()
		srcDir := t.TempDir()
		imgPath := filepath.Join(srcDir, "gone.png")
		if err := os.WriteFile(imgPath, makeTestPNG(t, 10, 20, 30), 0o600); err != nil {
			t.Fatalf("write gone.png: %v", err)
		}
		now := time.Now().UTC()
		seed := clip.Clip{
			ID:        "img-missing-1",
			Kind:      clip.KindImage,
			Hash:      clip.ComputeHash(clip.KindImage, []byte(imgPath)),
			FilePath:  imgPath,
			FileName:  "gone.png",
			CreatedAt: now,
			UpdatedAt: now,
		}
		if err := os.Remove(imgPath); err != nil {
			t.Fatalf("remove gone.png: %v", err)
		}

		app := nsgotest.StartApp(t, appWithSeededStore(t, dataDir, []clip.Clip{seed}), desktopEnv(core.OSWindows))
		app.HotKey("alt+v")
		panel := app.Surface("id:main-panel")

		waitForSurfaceCondition(t, app, "missing image placeholders rendered", func() bool {
			return panel.Exists("id:clip-thumb-missing-0") && panel.Exists("id:detail-media-missing")
		})
		if !panel.Exists("id:detail-file-name-missing") {
			t.Fatal("expected muted non-clickable detail-file-name-missing")
		}
		if !panel.Find("id:action-save-file").Props.Disabled {
			t.Fatal("expected action-save-file disabled when source file is missing")
		}
		if !panel.Find("id:action-reveal-file").Props.Disabled {
			t.Fatal("expected action-reveal-file disabled when source file is missing")
		}

		panel.Key("down")
		panel.Key("up")
		panel.Key("space")
		preview := app.Surface("id:preview-panel")
		waitForSurfaceCondition(t, app, "preview missing image placeholder", func() bool {
			return preview.Exists("id:preview-image-missing")
		})
	})

	t.Run("cached file-backed image renders and stays saveable after source removal", func(t *testing.T) {
		dataDir := t.TempDir()
		srcDir := t.TempDir()
		imgPath := filepath.Join(srcDir, "temp-shot.png")
		if err := os.WriteFile(imgPath, makeTestPNG(t, 40, 180, 90), 0o600); err != nil {
			t.Fatalf("write temp-shot.png: %v", err)
		}

		t.Run("capture", func(t *testing.T) {
			app := nsgotest.StartApp(t, appWithOCR(dataDir, nil), desktopEnv(core.OSWindows))
			simulateFilesCopy(app, []string{imgPath})
			if mediaFiles := listMediaFiles(t, dataDir); len(mediaFiles) != 1 {
				t.Fatalf("expected temp-shot.png cached into media store, got %v", mediaFiles)
			}
		})

		if err := os.Remove(imgPath); err != nil {
			t.Fatalf("remove temp-shot.png: %v", err)
		}

		t.Run("restart", func(t *testing.T) {
			restarted := nsgotest.StartApp(t, appWithOCR(dataDir, nil), desktopEnv(core.OSWindows))
			restarted.HotKey("alt+v")
			panel := restarted.Surface("id:main-panel")
			waitForSurfaceCondition(t, restarted, "cached image remains visible and saveable", func() bool {
				return panel.Exists("id:clip-thumb-0") && panel.Exists("id:detail-media") && !panel.Find("id:action-save-file").Props.Disabled && panel.Find("id:action-reveal-file").Props.Disabled
			})
		})
	})
}

type fakeFileIconExtractor struct {
	png  []byte
	exts []string
}

func (f *fakeFileIconExtractor) ExtractFileIcon(_ context.Context, ext string) ([]byte, error) {
	f.exts = append(f.exts, ext)
	return f.png, nil
}

func TestMissingSourceFileUsesOSFileTypeIcon(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	missingPath := filepath.Join(t.TempDir(), "gone.mp4")
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	iconExtractor := &fakeFileIconExtractor{png: makeTestPNG(t, 12, 130, 240)}
	seed := clip.Clip{
		ID:        "vid-missing-icon",
		Kind:      clip.KindVideo,
		Hash:      clip.ComputeHash(clip.KindVideo, []byte(missingPath)),
		FilePath:  missingPath,
		FileName:  "gone.mp4",
		CreatedAt: now,
		UpdatedAt: now,
	}

	app := nsgotest.StartApp(t, appWithSeededStore(t, dataDir, []clip.Clip{seed}, ui.WithFileIcon(iconExtractor)), desktopEnv(core.OSWindows))
	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")
	waitForSurfaceCondition(t, app, "missing file OS icon rendered in list and detail", func() bool {
		return panel.Exists("id:clip-thumb-fileicon-0") && panel.Exists("id:detail-missing-file-icon")
	})

	panel.Key("down")
	panel.Key("up")
	panel.Key("space")
	preview := app.Surface("id:preview-panel")
	waitForSurfaceCondition(t, app, "missing file OS icon rendered in preview", func() bool {
		return preview.Exists("id:preview-video-missing") && preview.Exists("id:preview-video-missing-icon")
	})
}
