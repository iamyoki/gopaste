package main

import (
	"context"
	"errors"
	"math"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type ocrCallResult struct {
	text string
	err  error
}

// gatedOCR is a controllable fake clip.OCR stub that blocks each Recognize call
// until released, proving GoPaste never blocks the NSGo UI goroutine on OCR.
type gatedOCR struct {
	mu      sync.Mutex
	calls   int
	started chan int
	release chan ocrCallResult
}

func newGatedOCR() *gatedOCR {
	return &gatedOCR{
		started: make(chan int, 16),
		release: make(chan ocrCallResult, 16),
	}
}

func (g *gatedOCR) Recognize(ctx context.Context, _ []byte) (string, error) {
	g.mu.Lock()
	g.calls++
	n := g.calls
	g.mu.Unlock()

	g.started <- n
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case res := <-g.release:
		return res.text, res.err
	}
}

func (g *gatedOCR) callCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.calls
}

func waitForOCRStart(t *testing.T, ch <-chan int, want int) {
	t.Helper()
	select {
	case got := <-ch:
		if got != want {
			t.Fatalf("OCR call #%d started, want #%d", got, want)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for OCR call #%d to start", want)
	}
}

func waitForSurfaceCondition(t *testing.T, app *nsgotest.App, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		app.Settle()
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for condition: %s", desc)
}

func TestAsyncOCRNonBlockingSearchDetailPreviewCopyRerecognizeAndPersist(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	const finalOCR = "Final Verified Text"

	t.Run("capture async ocr search detail preview copy rerecognize and error retry", func(t *testing.T) {
		fake := newGatedOCR()
		app := nsgotest.StartApp(t, appWithOCR(dataDir, fake), desktopEnv(core.OSWindows))

		// Seed a plain text clip first so search filtering discriminates cleanly.
		simulateCopy(app, "unrelated meeting notes")
		app.Advance(time.Second)

		// Capture an Image Clip while OCR is blocked on fake.release.
		img := makeTestPNG(t, 20, 80, 160)
		simulateImageCopy(app, img)
		waitForOCRStart(t, fake.started, 1)

		// Main panel must open and remain responsive while OCR is still blocked.
		app.HotKey("alt+v")
		panel := app.Surface("id:main-panel")
		if !panel.Exists("id:detail-ocr") {
			t.Fatal("expected detail-ocr card rendered immediately for image clip")
		}
		// OCR Text area starts collapsed by default.
		if panel.Exists("id:detail-ocr-status") {
			t.Fatal("expected detail-ocr body collapsed by default")
		}
		panel.Press("id:detail-ocr-toggle")
		waitForSurfaceCondition(t, app, "detail-ocr-status recognizing", func() bool {
			return panel.Exists("id:detail-ocr-status") && strings.Contains(panel.Find("id:detail-ocr-status").Text, "Recognizing")
		})

		// Typing in search still works while OCR is blocked.
		panel.Type("id:search-input", "unrelated")
		if !panel.Exists("text:unrelated meeting notes") {
			t.Fatal("expected search to respond immediately while OCR is blocked")
		}
		panel.Key("escape")
		if got := panel.Find("id:search-input").Text; got != "" {
			t.Fatalf("expected search cleared after escape, got %q", got)
		}

		// Re-select the image clip row and open Preview Panel while OCR is still running.
		panel.Press("id:clip-row-0")
		panel.Press("id:detail-ocr-toggle")
		panel.Key("space")
		preview := app.Surface("id:preview-panel")
		if !preview.Exists("id:preview-ocr-card") {
			t.Fatal("expected preview-ocr-card rendered for image clip")
		}
		if preview.Exists("id:preview-ocr-status") {
			t.Fatal("expected preview-ocr-card body collapsed by default")
		}
		preview.Press("id:preview-ocr-card-toggle")
		if !preview.Exists("id:preview-ocr-status") || !strings.Contains(preview.Find("id:preview-ocr-status").Text, "Recognizing") {
			t.Fatalf("expected preview recognizing status while OCR blocked")
		}

		// Release the first OCR job and verify both Detail & Preview update asynchronously.
		const firstOCR = "Invoice #2026-991\nTotal: $42.00"
		fake.release <- ocrCallResult{text: firstOCR}

		waitForSurfaceCondition(t, app, "detail and preview show first OCR text", func() bool {
			return panel.Exists("id:detail-ocr-text") &&
				panel.Find("id:detail-ocr-text").Text == firstOCR &&
				preview.Exists("id:preview-ocr-text") &&
				preview.Find("id:preview-ocr-text").Text == firstOCR
		})

		// Copy OCR Text from right-pane detail card -> clipboard updated, no self-write echo.
		app.Clipboard = "sentinel-before-detail-copy"
		panel.Press("id:copy-ocr-btn")
		app.Advance(300 * time.Millisecond)
		if app.Clipboard != firstOCR {
			t.Fatalf("after copy-ocr-btn clipboard = %q, want %q", app.Clipboard, firstOCR)
		}
		if got := panel.Find("id:clip-count").Text; got != "2 clips" {
			t.Fatalf("copy-ocr-btn echoed into history: clip-count = %q, want %q", got, "2 clips")
		}

		// Copy OCR Text from Preview Panel -> clipboard updated, no self-write echo.
		app.Clipboard = "sentinel-before-preview-copy"
		preview.Press("id:preview-ocr-copy")
		app.Advance(300 * time.Millisecond)
		if app.Clipboard != firstOCR {
			t.Fatalf("after preview-ocr-copy clipboard = %q, want %q", app.Clipboard, firstOCR)
		}
		if got := panel.Find("id:clip-count").Text; got != "2 clips" {
			t.Fatalf("preview-ocr-copy echoed into history: clip-count = %q, want %q", got, "2 clips")
		}

		// Duplicate image capture must NOT re-run OCR or overwrite existing OCRText.
		app.Advance(time.Second)
		simulateImageCopy(app, img)
		app.Settle()
		if got := fake.callCount(); got != 1 {
			t.Fatalf("duplicate image capture triggered OCR again: calls=%d, want 1", got)
		}
		if got := panel.Find("id:detail-ocr-text").Text; got != firstOCR {
			t.Fatalf("duplicate capture overwrote OCRText: got %q, want %q", got, firstOCR)
		}

		// Searching the main panel by OCR text hits the Image Clip and hides the unrelated text clip.
		panel.Type("id:search-input", "2026-991")
		if !panel.Exists("id:clip-row-0") || panel.Exists("id:clip-row-1") {
			t.Fatalf("expected exactly 1 clip matching OCR text '2026-991', clip-count=%q", panel.Find("id:clip-count").Text)
		}
		if !panel.Exists("text:Image") {
			t.Fatalf("expected Image metadata value for matched clip, texts=%v", panel.Texts())
		}
		panel.Press("id:search-clear")

		// Manual Re-recognize from Preview Panel re-runs OCR even though OCRText already exists.
		preview.Press("id:preview-ocr-rerecognize")
		waitForOCRStart(t, fake.started, 2)
		const secondOCR = "Updated Receipt #7788"
		fake.release <- ocrCallResult{text: secondOCR}
		waitForSurfaceCondition(t, app, "updated OCR text in detail and preview", func() bool {
			return panel.Exists("id:detail-ocr-text") &&
				panel.Find("id:detail-ocr-text").Text == secondOCR &&
				preview.Exists("id:preview-ocr-text") &&
				preview.Find("id:preview-ocr-text").Text == secondOCR
		})

		// Error path from manual Re-recognize in Detail pane shows error without losing prior OCRText, and retry succeeds.
		panel.Press("id:rerecognize-ocr-btn")
		waitForOCRStart(t, fake.started, 3)
		fake.release <- ocrCallResult{err: errors.New("vision engine busy")}
		waitForSurfaceCondition(t, app, "OCR error shown in detail and preview", func() bool {
			return panel.Exists("id:detail-ocr-status") &&
				strings.Contains(panel.Find("id:detail-ocr-status").Text, "vision engine busy") &&
				preview.Exists("id:preview-ocr-status") &&
				strings.Contains(preview.Find("id:preview-ocr-status").Text, "vision engine busy")
		})
		// Prior OCRText must remain visible on failure.
		if got := panel.Find("id:detail-ocr-text").Text; got != secondOCR {
			t.Fatalf("prior OCRText lost after failure: got %q, want %q", got, secondOCR)
		}

		// Retry via Re-recognize succeeds and clears error state.
		panel.Press("id:rerecognize-ocr-btn")
		waitForOCRStart(t, fake.started, 4)
		fake.release <- ocrCallResult{text: finalOCR}
		waitForSurfaceCondition(t, app, "retry clears error and updates OCR text", func() bool {
			return !panel.Exists("id:detail-ocr-status") &&
				panel.Exists("id:detail-ocr-text") &&
				panel.Find("id:detail-ocr-text").Text == finalOCR &&
				preview.Exists("id:preview-ocr-text") &&
				preview.Find("id:preview-ocr-text").Text == finalOCR
		})
	})

	// Restart app on the same dataDir (previous subtest closed bbolt) and confirm OCRText persisted and stays searchable.
	t.Run("persists across restart and stays searchable", func(t *testing.T) {
		restarted := nsgotest.StartApp(t, appWithOCR(dataDir, newGatedOCR()), desktopEnv(core.OSWindows))
		restarted.HotKey("alt+v")
		rPanel := restarted.Surface("id:main-panel")
		rPanel.Type("id:search-input", "Final Verified")
		if !rPanel.Exists("id:clip-row-0") || rPanel.Exists("id:clip-row-1") {
			t.Fatalf("expected persisted OCRText searchable after restart, clip-count=%q", rPanel.Find("id:clip-count").Text)
		}
		rPanel.Press("id:detail-ocr-toggle")
		if got := rPanel.Find("id:detail-ocr-text").Text; got != finalOCR {
			t.Fatalf("persisted detail-ocr-text = %q, want %q", got, finalOCR)
		}
	})
}

func assertIconMatchesSVG(t *testing.T, view *nsgotest.View, name string, wantSVG, notSVG *core.SVG, size core.Points) {
	t.Helper()
	wantApp := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.Icon{
			TestID: "probe-icon",
			SVG:    wantSVG,
			Style:  core.Style{Width: core.Pt(size), Height: core.Pt(size)},
		}
	}, desktopEnv(core.OSWindows))
	notApp := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.Icon{
			TestID: "probe-icon",
			SVG:    notSVG,
			Style:  core.Style{Width: core.Pt(size), Height: core.Pt(size)},
		}
	}, desktopEnv(core.OSWindows))
	wantView := wantApp.Find("id:probe-icon")
	notView := notApp.Find("id:probe-icon")
	if len(view.Ops) == 0 {
		t.Fatalf("%s has no drawing ops", name)
	}
	if len(view.Ops) != len(wantView.Ops) {
		t.Fatalf("%s ops count = %d, want %d (ScanText)", name, len(view.Ops), len(wantView.Ops))
	}
	if len(view.Ops) == len(notView.Ops) && reflect.DeepEqual(view.Ops, notView.Ops) {
		t.Fatalf("%s rendered Sparkles instead of ScanText", name)
	}
}

func TestListOCRPresentationAndUnifiedScanTextIcon(t *testing.T) {
	skipIfUnsupportedTarget(t)

	fake := newGatedOCR()
	app := nsgotest.StartApp(t, appWithOCR(t.TempDir(), fake), desktopEnv(core.OSWindows))

	// Plain text clip (row 2 after captures)
	simulateCopy(app, "plain clipboard entry")
	app.Advance(time.Second)

	// Image clip without OCR text (row 1 after captures)
	imgNoOCR := makeTestPNG(t, 10, 20, 30)
	simulateImageCopy(app, imgNoOCR)
	waitForOCRStart(t, fake.started, 1)
	fake.release <- ocrCallResult{text: ""}

	app.Advance(time.Second)

	// Image clip with OCR text (row 0)
	imgWithOCR := makeTestPNG(t, 40, 120, 200)
	simulateImageCopy(app, imgWithOCR)
	waitForOCRStart(t, fake.started, 2)
	const ocrSample = "Recognized receipt line one with extra words for horizontal fade"
	fake.release <- ocrCallResult{text: ocrSample}

	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")

	waitForSurfaceCondition(t, app, "list row 0 displays OCR text", func() bool {
		return panel.Exists("id:clip-ocr-text-0") && panel.Find("id:clip-ocr-text-0").Text == ocrSample
	})

	// Every row shows its Clip Kind icon at the far right edge (no ScanText in left list);
	// pin button sits immediately to its left.
	if !panel.Exists("id:clip-kind-icon-0") {
		t.Fatal("expected clip-kind-icon-0 at right edge of row 0")
	}
	if panel.Exists("id:clip-ocr-icon-0") {
		t.Fatal("did not expect clip-ocr-icon-0 in left list after switching to kind icons")
	}
	kindIcon0 := panel.Find("id:clip-kind-icon-0")
	ocrText := panel.Find("id:clip-ocr-text-0")
	pinBtn0 := panel.Find("id:pin-btn-0")
	if kindIcon0.Frame.Origin.X <= ocrText.Frame.Origin.X {
		t.Fatalf("expected clip-kind-icon-0 (x=%v) to the right of clip-ocr-text-0 (x=%v)", kindIcon0.Frame.Origin.X, ocrText.Frame.Origin.X)
	}
	if pinBtn0.Frame.Origin.X >= kindIcon0.Frame.Origin.X {
		t.Fatalf("expected pin-btn-0 (x=%v) to the left of clip-kind-icon-0 (x=%v)", pinBtn0.Frame.Origin.X, kindIcon0.Frame.Origin.X)
	}
	assertIconMatchesSVG(t, kindIcon0, "clip-kind-icon-0", lucide.Image(), lucide.ScanText(), 14)

	// OCR text uses MaxLines: 2, muted color (without stacked opacity reduction), and unified horizontal fade-out mask.
	if ocrText.MaxLines != 2 {
		t.Fatalf("clip-ocr-text-0 MaxLines = %d, want 2", ocrText.MaxLines)
	}
	if math.Abs(float64(ocrText.Style.Opacity)-1.0) > 0.02 {
		t.Fatalf("clip-ocr-text-0 Opacity = %v, want ~1.0 (contrast comes from muted color alone)", ocrText.Style.Opacity)
	}
	plainText := panel.Find("id:clip-row-2 >> text:plain clipboard entry")
	if ocrText.TextStyle.Color == plainText.TextStyle.Color {
		t.Fatalf("expected OCR text color (%v) to be muted and distinct from plain text color (%v)", ocrText.TextStyle.Color, plainText.TextStyle.Color)
	}
	if ocrText.Style.Effects == nil || ocrText.Style.Effects.Mask == nil {
		t.Fatal("expected clip-ocr-text-0 to have a horizontal fade gradient mask")
	}
	mask := ocrText.Style.Effects.Mask
	if mask.Kind != core.GradientLinear {
		t.Fatalf("OCR mask Kind = %v, want GradientLinear", mask.Kind)
	}
	if !(mask.X0 < mask.X1 && math.Abs(float64(mask.Y0-mask.Y1)) < 0.01) {
		t.Fatalf("expected left-to-right horizontal mask (Angle 90), got (%v,%v)->(%v,%v)", mask.X0, mask.Y0, mask.X1, mask.Y1)
	}
	if len(mask.Stops) < 3 {
		t.Fatalf("expected at least 3 mask stops (0%%, 65%%, 100%%), got %d: %+v", len(mask.Stops), mask.Stops)
	}
	firstStop := mask.Stops[0]
	midStop := mask.Stops[1]
	lastStop := mask.Stops[len(mask.Stops)-1]
	if firstStop.Offset != 0 || (firstStop.Color&0xff) != 255 {
		t.Fatalf("expected first mask stop opaque at 0, got %+v", firstStop)
	}
	if math.Abs(float64(midStop.Offset)-0.65) > 0.02 || (midStop.Color&0xff) != 255 {
		t.Fatalf("expected mid mask stop opaque at ~0.65, got %+v", midStop)
	}
	if math.Abs(float64(lastStop.Offset)-1.0) > 0.01 || (lastStop.Color&0xff) != 0 {
		t.Fatalf("expected last mask stop transparent at 1.0, got %+v", lastStop)
	}

	// Image clip without OCR text still shows its kind icon, with no OCR text.
	if !panel.Exists("id:clip-kind-icon-1") || panel.Exists("id:clip-ocr-text-1") {
		t.Fatal("expected clip-kind-icon-1 and no OCR text on image clip without OCR text")
	}
	// Plain text clip also shows its kind icon, with no OCR text.
	if !panel.Exists("id:clip-kind-icon-2") || panel.Exists("id:clip-ocr-text-2") {
		t.Fatal("expected clip-kind-icon-2 and no OCR text on plain text clip")
	}

	// Unified right-side OCR card header icon uses ScanText in both Main Panel and Preview Panel.
	if !panel.Exists("id:detail-ocr-icon") {
		t.Fatal("expected detail-ocr-icon in Main Panel OCR card header")
	}
	assertIconMatchesSVG(t, panel.Find("id:detail-ocr-icon"), "detail-ocr-icon", lucide.ScanText(), lucide.Sparkles(), 13)

	panel.Key("space")
	preview := app.Surface("id:preview-panel")
	if !preview.Exists("id:preview-ocr-card-icon") {
		t.Fatal("expected preview-ocr-card-icon in Preview Panel OCR card header")
	}
	assertIconMatchesSVG(t, preview.Find("id:preview-ocr-card-icon"), "preview-ocr-card-icon", lucide.ScanText(), lucide.Sparkles(), 13)
}
