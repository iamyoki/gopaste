package main

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"gopaste/internal/domain/clip"
)

func zhDesktopEnv(os core.OS) nsgotest.Option {
	return nsgotest.Environment(core.Environment{
		OS:        os,
		Idiom:     core.IdiomDesktop,
		Locale:    "zh-Hans",
		Lifecycle: core.LifecycleActive,
	})
}

func TestMainPanelPolishToolbarDragDeleteAndSelectable(t *testing.T) {
	skipIfUnsupportedTarget(t)

	now := time.Now().UTC()
	seeds := []clip.Clip{
		{ID: "c1", Kind: clip.KindText, Hash: "h-c1", Text: "hello selectable body", CreatedAt: now, UpdatedAt: now},
		{ID: "c2", Kind: clip.KindLink, Hash: "h-c2", Text: "https://nsgo.dev/docs", URL: "https://nsgo.dev/docs", CreatedAt: now.Add(-time.Minute), UpdatedAt: now.Add(-time.Minute)},
	}

	t.Run("en-US", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithSeededStore(t, t.TempDir(), seeds), desktopEnv(core.OSWindows))
		app.HotKey("alt+v")
		app.Advance(0)
		panel := app.Surface("id:main-panel")

		// Shortened placeholder.
		if got := panel.Find("id:search-input").Input.Placeholder; got != "Search clips or kinds..." {
			t.Fatalf("en placeholder = %q, want %q", got, "Search clips or kinds...")
		}

		// Top Clip Kind icon toolbar is right-aligned within its scroll viewport.
		scroll := panel.Find("id:kind-toolbar-scroll")
		row := panel.Find("id:kind-toolbar-row")
		lastBtn := panel.Find("id:filter-link")
		scrollRight := scroll.Bounds().Origin.X + scroll.Bounds().Size.Width
		lastBtnRight := lastBtn.Bounds().Origin.X + lastBtn.Bounds().Size.Width
		if row.Bounds().Size.Width+1 < scroll.Bounds().Size.Width {
			t.Fatalf("kind-toolbar-row width (%v) should fill scroll width (%v) for flex-end alignment", row.Bounds().Size.Width, scroll.Bounds().Size.Width)
		}
		if diff := scrollRight - lastBtnRight; diff > 6 {
			t.Fatalf("expected kind filter icons right-aligned in toolbar: scrollRight=%v lastBtnRight=%v (diff=%v)", scrollRight, lastBtnRight, diff)
		}

		// Scrollable list and detail content keep WindowDragOn on background while leaving
		// at least 12pt uncovered on the right edge for NSGo's scrollbar grab strip.
		listScroll := panel.Find("id:clip-list")
		listContent := panel.Find("id:clip-list-content")
		if listContent.Props.WindowDrag != core.WindowDragOn {
			t.Fatalf("clip-list-content WindowDrag = %v, want WindowDragOn", listContent.Props.WindowDrag)
		}
		if listContent.Events != 0 {
			t.Fatalf("clip-list-content must not attach press/focus events (blocks WindowDragOn on empty space), got mask=%v", listContent.Events)
		}
		listGap := (listScroll.Bounds().Origin.X + listScroll.Bounds().Size.Width) -
			(listContent.Bounds().Origin.X + listContent.Bounds().Size.Width)
		if listGap < 12 {
			t.Fatalf("clip-list-content right margin gap = %v, want >= 12pt to keep scrollbar draggable", listGap)
		}

		detailScroll := panel.Find("id:detail-scroll")
		detailContent := panel.Find("id:detail-scroll-content")
		if detailContent.Props.WindowDrag != core.WindowDragOn {
			t.Fatalf("detail-scroll-content WindowDrag = %v, want WindowDragOn", detailContent.Props.WindowDrag)
		}
		detailGap := (detailScroll.Bounds().Origin.X + detailScroll.Bounds().Size.Width) -
			(detailContent.Bounds().Origin.X + detailContent.Bounds().Size.Width)
		if detailGap < 12 {
			t.Fatalf("detail-scroll-content right margin gap = %v, want >= 12pt to keep scrollbar draggable", detailGap)
		}
		if row.Props.WindowDrag != core.WindowDragOn {
			t.Fatalf("kind-toolbar-row WindowDrag = %v, want WindowDragOn", row.Props.WindowDrag)
		}
		if !panel.Exists("id:clip-row-0") {
			t.Fatal("expected clip-row-0 present")
		}

		// Always-on-top button exists.
		if !panel.Exists("id:always-on-top-btn") {
			t.Fatal("expected always-on-top-btn present")
		}

		// Detail header uses icon + tooltip/label instead of English badge text.
		if panel.Exists("id:detail-kind-badge") {
			t.Fatal("detail-kind-badge should be replaced by detail-kind-icon")
		}
		kindIcon := panel.Find("id:detail-kind-icon")
		if kindIcon.Props.Label != "Text" {
			t.Fatalf("detail-kind-icon Label = %q, want %q", kindIcon.Props.Label, "Text")
		}

		// Detail body text is natively selectable.
		body := panel.Find("id:detail-body-text")
		if body.Props.Selectable != core.SelectableOn {
			t.Fatalf("detail-body-text Selectable = %v, want SelectableOn", body.Props.Selectable)
		}

		// Metadata kind value in English.
		if !panel.Exists("text:Text") {
			t.Fatalf("expected localized metadata kind 'Text', texts=%v", panel.Texts())
		}

		// Delete button shows red ghost background on hover.
		beforeHover := panel.Find("id:delete-btn").Style.Background
		panel.Hover("id:delete-btn")
		afterHover := panel.Find("id:delete-btn").Style.Background
		if afterHover == beforeHover {
			t.Fatalf("expected delete-btn background to change on hover, stayed %v", afterHover)
		}
		r, g, b, a := afterHover.Components()
		if a == 0 || r <= g || r <= b {
			t.Fatalf("expected red-tinted ghost hover background on delete-btn, got rgba(%v,%v,%v,%v)", r, g, b, a)
		}
	})

	t.Run("zh-Hans", func(t *testing.T) {
		app := nsgotest.StartApp(t, appWithSeededStore(t, t.TempDir(), seeds), zhDesktopEnv(core.OSWindows))
		app.HotKey("alt+v")
		app.Advance(0)
		panel := app.Surface("id:main-panel")

		if got := panel.Find("id:search-input").Input.Placeholder; got != "搜索内容或类别" {
			t.Fatalf("zh placeholder = %q, want %q", got, "搜索内容或类别")
		}
		if got := panel.Find("id:detail-kind-icon").Props.Label; got != "文本" {
			t.Fatalf("zh detail-kind-icon Label = %q, want %q", got, "文本")
		}
		if !panel.Exists("text:文本") {
			t.Fatalf("expected localized zh metadata kind '文本', texts=%v", panel.Texts())
		}
		panel.Press("id:clip-row-1")
		if got := panel.Find("id:detail-kind-icon").Props.Label; got != "链接" {
			t.Fatalf("zh detail-kind-icon Label for link = %q, want %q", got, "链接")
		}
		if !panel.Exists("text:链接") {
			t.Fatalf("expected localized zh metadata kind '链接', texts=%v", panel.Texts())
		}
	})
}

func TestIMESearchIdleSpacePreviewAndComposition(t *testing.T) {
	skipIfUnsupportedTarget(t)

	now := time.Now().UTC()
	seeds := []clip.Clip{
		{ID: "c1", Kind: clip.KindText, Hash: "h-c1", Text: "alpha note", CreatedAt: now, UpdatedAt: now},
		{ID: "c2", Kind: clip.KindText, Hash: "h-c2", Text: "beta note", CreatedAt: now.Add(-time.Minute), UpdatedAt: now.Add(-time.Minute)},
	}

	assertIdle := func(t *testing.T, panel *nsgotest.Surface, idleBorder core.Color, step string) {
		t.Helper()
		inp := panel.Find("id:search-input")
		bar := panel.Find("id:search-bar")
		if inp.Text != "" {
			t.Fatalf("%s: expected empty search-input, got %q", step, inp.Text)
		}
		if bar.Style.BorderColor != idleBorder {
			t.Fatalf("%s: expected idle border %+v, got %+v", step, idleBorder, bar.Style.BorderColor)
		}
		_, _, _, ca := inp.Input.CaretColor.Components()
		if inp.Input.CaretColor == 0 || ca != 0 {
			t.Fatalf("%s: expected hidden transparent non-zero CaretColor, got %#x (alpha=%v)", step, inp.Input.CaretColor, ca)
		}
	}

	assertActive := func(t *testing.T, panel *nsgotest.Surface, idleBorder core.Color, step string) {
		t.Helper()
		inp := panel.Find("id:search-input")
		bar := panel.Find("id:search-bar")
		if bar.Style.BorderColor == idleBorder {
			t.Fatalf("%s: expected active border different from idle %#x", step, idleBorder)
		}
		_, _, _, ca := inp.Input.CaretColor.Components()
		if inp.Input.CaretColor != 0 && ca == 0 {
			t.Fatalf("%s: expected visible caret while active, got %#x", step, inp.Input.CaretColor)
		}
	}

	app := nsgotest.StartApp(t, appWithSeededStore(t, t.TempDir(), seeds), desktopEnv(core.OSWindows))
	app.HotKey("alt+v")
	app.Advance(0)
	panel := app.Surface("id:main-panel")
	preview := app.Surface("id:preview-panel")

	// Capture idle border on open while search-input retains OS focus for IME readiness.
	idleInput := panel.Find("id:search-input")
	if !idleInput.Focused {
		t.Fatal("expected search-input to remain OS-focused on panel open for IME readiness")
	}
	idleBorder := panel.Find("id:search-bar").Style.BorderColor
	assertIdle(t, panel, idleBorder, "on open")

	// Space in idle empty state immediately opens Preview Panel instead of inserting a space.
	panel.Key("space")
	if act := lastWindowAction(preview.Window()); act != nsgotest.WindowShow && act != nsgotest.WindowOrderFront {
		t.Fatalf("expected Space in idle search to open preview panel, got %q", act)
	}
	if got := panel.Find("id:search-input").Text; got != "" {
		t.Fatalf("expected Space in idle search NOT to insert space, got %q", got)
	}
	preview.Key("space")
	if act := lastWindowAction(preview.Window()); act != nsgotest.WindowHide {
		t.Fatalf("expected second Space to close preview panel, got %q", act)
	}

	// Entering IME composition on empty search switches to active visual state and releases Space.
	panel.Compose("id:search-input", "ni")
	assertActive(t, panel, idleBorder, "during IME composition")

	// Canceling IME composition back to empty query returns to idle visual state and rebinds Space.
	panel.Compose("id:search-input", "")
	assertIdle(t, panel, idleBorder, "after canceled IME composition")
	panel.Key("space")
	if act := lastWindowAction(preview.Window()); act != nsgotest.WindowShow && act != nsgotest.WindowOrderFront {
		t.Fatalf("expected Space after canceling composition to open preview panel, got %q", act)
	}
	preview.Key("space")

	// Space pressed while IME is actively composing does NOT open Preview Panel.
	panel.Compose("id:search-input", "ni")
	assertActive(t, panel, idleBorder, "during second IME composition")
	panel.Key("space")
	if act := lastWindowAction(preview.Window()); act == nsgotest.WindowShow || act == nsgotest.WindowOrderFront {
		t.Fatalf("expected Space during IME composition NOT to open preview panel, got %q", act)
	}
	panel.Compose("id:search-input", "")
	if panel.Find("id:search-input").Text != "" {
		panel.Press("id:search-clear")
	}

	// Typing non-empty query shows active border and allows typing spaces.
	panel.Type("id:search-input", "alpha")
	assertActive(t, panel, idleBorder, "with non-empty query")
	panel.Key("space")
	if got := panel.Find("id:search-input").Text; got != "alpha " {
		t.Fatalf("expected space inserted while query non-empty, got %q", got)
	}
	if act := lastWindowAction(preview.Window()); act == nsgotest.WindowShow || act == nsgotest.WindowOrderFront {
		t.Fatalf("expected Space with non-empty query NOT to open preview panel, got %q", act)
	}

	// Deleting back to length 0 returns to idle visual state, keeps OS focus, and rebinds Space.
	for range len("alpha ") {
		panel.Key("backspace")
	}
	assertIdle(t, panel, idleBorder, "after deleting to empty")
	if !panel.Find("id:search-input").Focused {
		t.Fatal("expected search-input to remain OS-focused after deleting to empty")
	}

	// Clearing via search-clear button returns to idle visual state and rebinds Space.
	panel.Type("id:search-input", "beta")
	assertActive(t, panel, idleBorder, "before search-clear")
	panel.Press("id:search-clear")
	assertIdle(t, panel, idleBorder, "after search-clear")
	if !panel.Find("id:search-input").Focused {
		t.Fatal("expected search-input to remain OS-focused after search-clear")
	}
	panel.Key("space")
	if act := lastWindowAction(preview.Window()); act != nsgotest.WindowShow && act != nsgotest.WindowOrderFront {
		t.Fatalf("expected Space after search-clear to open preview panel, got %q", act)
	}
	preview.Key("space")

	// Clearing via Esc returns to idle visual state, keeps OS focus, and rebinds Space.
	panel.Type("id:search-input", "beta")
	panel.Key("escape")
	assertIdle(t, panel, idleBorder, "after Esc clear")
	if !panel.Find("id:search-input").Focused {
		t.Fatal("expected search-input to remain OS-focused after Esc clear")
	}
	panel.Key("space")
	if act := lastWindowAction(preview.Window()); act != nsgotest.WindowShow && act != nsgotest.WindowOrderFront {
		t.Fatalf("expected Space after Esc clear to open preview panel, got %q", act)
	}
	preview.Key("escape")

	// Second Esc with empty query hides main panel.
	panel.Key("escape")
	if act := lastWindowAction(panel.Window()); act != nsgotest.WindowHide {
		t.Fatalf("expected second Esc with empty query to hide main panel, got %v", act)
	}
}
