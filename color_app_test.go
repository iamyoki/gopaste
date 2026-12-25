package main

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestColorClipCaptureFilterDedupAndMultiFormatCopy(t *testing.T) {
	skipIfUnsupportedTarget(t)

	app := nsgotest.StartApp(t, appWithDataDir(t.TempDir()), desktopEnv(core.OSWindows))

	// Capture an opaque red hex color and a green color.
	simulateCopy(app, "#ff0000")
	app.Advance(time.Second)
	simulateCopy(app, "#00ff00")

	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")

	// Palette filter button should appear for Color clips.
	if !panel.Exists("id:filter-color") {
		t.Fatal("expected filter-color button in toolbar")
	}

	// List should show compact swatch beside raw color string.
	if !panel.Exists("id:clip-swatch-0") {
		t.Fatal("expected clip-swatch-0 for newest color clip")
	}
	if !panel.Exists("id:clip-swatch-1") {
		t.Fatal("expected clip-swatch-1 for second color clip")
	}

	// Filter to Color only and verify English/Chinese keyword search.
	panel.Press("id:filter-color")
	if got := panel.Find("id:clip-count").Text; got != "2 clips" {
		t.Fatalf("after filter-color clip-count = %q, want 2 clips", got)
	}

	for _, kw := range []string{"color", "颜色", "色值"} {
		panel.Clear("id:search-input")
		panel.Type("id:search-input", kw)
		if got := panel.Find("id:clip-count").Text; got != "2 clips" {
			t.Fatalf("search %q clip-count = %q, want 2 clips", kw, got)
		}
	}
	panel.Clear("id:search-input")

	// Pin the older red clip (#ff0000), then copy it again in rgb() format.
	panel.Press("id:pin-btn-1")
	if !panel.Exists("text:#ff0000") {
		t.Fatal("expected #ff0000 row present before cross-format dedup")
	}

	app.Advance(time.Second)
	simulateCopy(app, "rgb(255, 0, 0)")

	// Cross-format dedup: old #ff0000 is replaced with rgb(255, 0, 0), promoted to top,
	// count remains 2 (no duplicate), and Pinned state is preserved.
	if got := panel.Find("id:clip-count").Text; got != "2 clips" {
		t.Fatalf("after cross-format dedup clip-count = %q, want 2 clips", got)
	}
	if !panel.Exists("id:clip-row-0 >> text:rgb(255, 0, 0)") {
		t.Fatal("expected rgb(255, 0, 0) promoted to row 0")
	}
	if panel.Exists("id:clip-row-1 >> text:#ff0000") {
		t.Fatal("expected old #ff0000 format to be replaced, not duplicated")
	}
	if got := panel.Find("id:pin-btn-0").Props.Label; got != "Unpin" {
		t.Fatalf("expected deduped row 0 to stay pinned (label=Unpin), got %q", got)
	}

	// Detail pane shows large swatch and HEX / RGB / HSL format rows.
	if !panel.Exists("id:color-swatch-preview") {
		t.Fatal("expected color-swatch-preview in detail pane")
	}
	if got := panel.Find("id:color-value-hex").Text; got != "#ff0000" {
		t.Fatalf("detail color-value-hex = %q, want #ff0000", got)
	}
	if got := panel.Find("id:color-value-rgb").Text; got != "rgb(255, 0, 0)" {
		t.Fatalf("detail color-value-rgb = %q, want rgb(255, 0, 0)", got)
	}
	if got := panel.Find("id:color-value-hsl").Text; got != "hsl(0, 100%, 50%)" {
		t.Fatalf("detail color-value-hsl = %q, want hsl(0, 100%%, 50%%)", got)
	}

	// One-click copy converted HEX from detail pane suppresses self-write echo.
	app.Clipboard = "sentinel"
	panel.Press("id:color-copy-hex")
	app.Advance(500 * time.Millisecond)
	if app.Clipboard != "#ff0000" {
		t.Fatalf("after color-copy-hex clipboard = %q, want #ff0000", app.Clipboard)
	}
	if got := panel.Find("id:clip-count").Text; got != "2 clips" {
		t.Fatalf("self-write echo should not add clip, count = %q", got)
	}
	if !panel.Exists("id:clip-row-0 >> text:rgb(255, 0, 0)") {
		t.Fatal("self-write echo should not replace row 0 format")
	}

	// Copy a semi-transparent color; row 0 is still pinned rgb(255, 0, 0), so the
	// new unpinned rgba(255, 0, 0, 0.5) appears at row 1. Select it and open Preview Panel.
	app.Advance(time.Second)
	simulateCopy(app, "rgba(255, 0, 0, 0.5)")
	panel.Key("down")
	panel.Key("space")

	preview := app.Surface("id:preview-panel")
	if !preview.Exists("id:color-swatch-preview") {
		t.Fatal("expected color-swatch-preview in preview panel")
	}
	if !preview.Exists("text:HEXA") || !preview.Exists("text:RGBA") || !preview.Exists("text:HSLA") {
		t.Fatal("expected HEXA, RGBA, HSLA labels for semi-transparent color")
	}
	if got := preview.Find("id:color-value-hex").Text; got != "#ff000080" {
		t.Fatalf("preview color-value-hex = %q, want #ff000080", got)
	}
	if got := preview.Find("id:color-value-rgb").Text; got != "rgba(255, 0, 0, 0.5)" {
		t.Fatalf("preview color-value-rgb = %q, want rgba(255, 0, 0, 0.5)", got)
	}
	if got := preview.Find("id:color-value-hsl").Text; got != "hsla(0, 100%, 50%, 0.5)" {
		t.Fatalf("preview color-value-hsl = %q, want hsla(0, 100%%, 50%%, 0.5)", got)
	}

	// One-click copy converted HSL from Preview Panel suppresses self-write echo.
	app.Clipboard = "sentinel"
	preview.Press("id:color-copy-hsl")
	app.Advance(500 * time.Millisecond)
	if app.Clipboard != "hsla(0, 100%, 50%, 0.5)" {
		t.Fatalf("after preview color-copy-hsl clipboard = %q, want hsla(0, 100%%, 50%%, 0.5)", app.Clipboard)
	}
	if !panel.Exists("id:clip-row-1 >> text:rgba(255, 0, 0, 0.5)") {
		t.Fatal("preview self-write echo should not replace row 1 format")
	}
}
