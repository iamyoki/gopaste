package main

import (
	"math"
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
		if barRight := panel.Find("id:search-bar").Bounds().Origin.X + panel.Find("id:search-bar").Bounds().Size.Width; math.Abs(float64(lastBtnRight-barRight)) > 0.5 {
			t.Fatalf("kind filter last button right edge (%v) does not align with search bar right edge (%v)", lastBtnRight, barRight)
		}

		// Scrollable list and detail content use NSGo's overlay scrollbar theme
		// (HideIndicator=true hides the classic OS scrollbar), keep WindowDragOn
		// on empty backgrounds, and leave the overlay scrollbar strip uncovered.
		listScroll := panel.Find("id:clip-list")
		if !listScroll.Scroll.HideIndicator {
			t.Fatal("clip-list should use NSGo overlay scrollbar theme (HideIndicator=true)")
		}
		listContent := panel.Find("id:clip-list-content")
		if listContent.Props.WindowDrag != core.WindowDragOn {
			t.Fatalf("clip-list-content WindowDrag = %v, want WindowDragOn", listContent.Props.WindowDrag)
		}
		if listContent.Events != 0 {
			t.Fatalf("clip-list-content must not attach press/focus events (blocks WindowDragOn on empty space), got mask=%v", listContent.Events)
		}
		// Left list row edges align horizontally with the search bar and keep an
		// 8pt inset (4pt compensated for SidebarShellInset's own margin).
		searchBar := panel.Find("id:search-bar")
		firstRow := panel.Find("id:clip-row-0")
		listGap := (listScroll.Bounds().Origin.X + listScroll.Bounds().Size.Width) -
			(firstRow.Bounds().Origin.X + firstRow.Bounds().Size.Width)
		if math.Abs(float64(listGap-8)) > 0.5 {
			t.Fatalf("clip-row-0 right inset gap = %v, want 8pt", listGap)
		}
		barLeft := searchBar.Bounds().Origin.X
		barRight := searchBar.Bounds().Origin.X + searchBar.Bounds().Size.Width
		rowLeft := firstRow.Bounds().Origin.X
		rowRight := firstRow.Bounds().Origin.X + firstRow.Bounds().Size.Width
		if math.Abs(float64(rowLeft-barLeft)) > 0.5 || math.Abs(float64(rowRight-barRight)) > 0.5 {
			t.Fatalf("clip-row-0 horizontal edges [%v, %v] do not align with search-bar [%v, %v]", rowLeft, rowRight, barLeft, barRight)
		}
		var toggle *nsgotest.View
		var findToggle func(*nsgotest.View)
		findToggle = func(v *nsgotest.View) {
			if v == nil || toggle != nil {
				return
			}
			if v.Props.Label == "Toggle sidebar" {
				toggle = v
				return
			}
			for _, ch := range v.Children {
				findToggle(ch)
			}
		}
		findToggle(panel.Find("id:main-panel"))
		if toggle == nil {
			t.Fatal("expected sidebar toggle button")
		}
		if diff := math.Abs(float64(toggle.Bounds().Origin.X - barLeft)); diff > 0.5 {
			t.Fatalf("sidebar toggle left edge (%v) does not align with search bar left edge (%v)", toggle.Bounds().Origin.X, barLeft)
		}
		// Right detail content starts level with the left search bar (no extra top inset).
		detailTop := panel.Find("id:detail-scroll-content").Frame.Origin.Y
		if math.Abs(float64(searchBar.Frame.Origin.Y-detailTop)) > 0.5 {
			t.Fatalf("detail content top (%v) does not align with search bar top (%v)", detailTop, searchBar.Frame.Origin.Y)
		}

		detailScroll := panel.Find("id:detail-scroll")
		if !detailScroll.Scroll.HideIndicator {
			t.Fatal("detail-scroll should use NSGo overlay scrollbar theme (HideIndicator=true)")
		}
		detailContent := panel.Find("id:detail-scroll-content")
		if detailContent.Props.WindowDrag != core.WindowDragOn {
			t.Fatalf("detail-scroll-content WindowDrag = %v, want WindowDragOn", detailContent.Props.WindowDrag)
		}
		detailInner := detailContent.Children[0]
		detailGap := (detailScroll.Bounds().Origin.X + detailScroll.Bounds().Size.Width) -
			(detailInner.Bounds().Origin.X + detailInner.Bounds().Size.Width)
		if math.Abs(float64(detailGap-12)) > 0.5 && detailGap < 10 {
			t.Fatalf("detail-scroll-content right inset gap = %v, want 12pt padding", detailGap)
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

		// Detail header omits Clip Kind icons and badges.
		if panel.Exists("id:detail-kind-badge") || panel.Exists("id:detail-kind-icon") {
			t.Fatal("detail-kind-badge and detail-kind-icon should be removed")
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
		if got := panel.Find("id:clip-count").Text; got != "2 条" {
			t.Fatalf("zh clip-count = %q, want %q", got, "2 条")
		}
		panel.Press("id:filter-text")
		app.Settle()
		if got := panel.Find("id:clip-count").Text; got != "1 条" {
			t.Fatalf("zh singular clip-count = %q, want %q", got, "1 条")
		}
		panel.Press("id:filter-all")
		app.Settle()
		if panel.Exists("id:detail-kind-icon") {
			t.Fatal("zh detail-kind-icon should be removed")
		}
		if !panel.Exists("text:文本") {
			t.Fatalf("expected localized zh metadata kind '文本', texts=%v", panel.Texts())
		}
		panel.Press("id:clip-row-1")
		if !panel.Exists("text:链接") {
			t.Fatalf("expected localized zh metadata kind '链接', texts=%v", panel.Texts())
		}
	})
}

func findFirstScroll(v *nsgotest.View) *nsgotest.View {
	if v == nil {
		return nil
	}
	if v.Kind == nsgotest.KindScroll {
		return v
	}
	for _, ch := range v.Children {
		if found := findFirstScroll(ch); found != nil {
			return found
		}
	}
	return nil
}

func TestOverlayScrollbarThemeAcrossWindows(t *testing.T) {
	skipIfUnsupportedTarget(t)

	now := time.Now().UTC()
	seeds := []clip.Clip{
		{ID: "c1", Kind: clip.KindText, Hash: "h-c1", Text: "hello overlay scrollbars\nline 2\nline 3", CreatedAt: now, UpdatedAt: now},
	}

	app := nsgotest.StartApp(t, appWithSeededStore(t, t.TempDir(), seeds), desktopEnv(core.OSWindows))
	app.HotKey("alt+v")
	app.Settle()

	panel := app.Surface("id:main-panel")
	for _, id := range []string{"clip-list", "detail-scroll"} {
		if !panel.Find("id:" + id).Scroll.HideIndicator {
			t.Fatalf("main-panel %s should use NSGo overlay scrollbar theme (HideIndicator=true)", id)
		}
	}

	panel.Key("down")
	panel.Key("up")
	panel.Key("space")
	app.Settle()
	preview := app.Surface("id:preview-panel")
	previewScroll := findFirstScroll(preview.Find("id:preview-panel"))
	if previewScroll == nil {
		t.Fatal("expected scroll view inside preview-panel")
	}
	if !previewScroll.Scroll.HideIndicator {
		t.Fatal("preview-panel scroll view should use NSGo overlay scrollbar theme (HideIndicator=true)")
	}

	settings := openSettingsFromTray(t, app)
	settingsScroll := findFirstScroll(settings.Find("id:settings-window"))
	if settingsScroll == nil {
		t.Fatal("expected scroll view inside settings-window")
	}
	if !settingsScroll.Scroll.HideIndicator {
		t.Fatal("settings-window scroll view should use NSGo overlay scrollbar theme (HideIndicator=true)")
	}
}

func TestIMESearchFocusSpaceAndComposition(t *testing.T) {
	skipIfUnsupportedTarget(t)

	now := time.Now().UTC()
	seeds := []clip.Clip{
		{ID: "c1", Kind: clip.KindText, Hash: "h-c1", Text: "alpha note", CreatedAt: now, UpdatedAt: now},
		{ID: "c2", Kind: clip.KindText, Hash: "h-c2", Text: "beta note", CreatedAt: now.Add(-time.Minute), UpdatedAt: now.Add(-time.Minute)},
	}

	assertFocused := func(t *testing.T, panel *nsgotest.Surface, idleBorder core.Color, step string) {
		t.Helper()
		inp := panel.Find("id:search-input")
		bar := panel.Find("id:search-bar")
		if !inp.Focused {
			t.Fatalf("%s: expected search-input OS-focused", step)
		}
		if bar.Style.BorderColor == idleBorder {
			t.Fatalf("%s: expected active border different from idle %#x", step, idleBorder)
		}
		_, _, _, ca := inp.Input.CaretColor.Components()
		if inp.Input.CaretColor != 0 && ca == 0 {
			t.Fatalf("%s: expected visible caret while focused, got %#x", step, inp.Input.CaretColor)
		}
	}

	assertUnfocused := func(t *testing.T, panel *nsgotest.Surface, idleBorder core.Color, step string) {
		t.Helper()
		inp := panel.Find("id:search-input")
		bar := panel.Find("id:search-bar")
		if inp.Focused {
			t.Fatalf("%s: expected search-input blurred", step)
		}
		if bar.Style.BorderColor != idleBorder {
			t.Fatalf("%s: expected idle border %+x, got %+x", step, idleBorder, bar.Style.BorderColor)
		}
		_, _, _, ca := inp.Input.CaretColor.Components()
		if inp.Input.CaretColor == 0 || ca != 0 {
			t.Fatalf("%s: expected hidden transparent non-zero CaretColor, got %#x (alpha=%v)", step, inp.Input.CaretColor, ca)
		}
	}

	expectNoPreview := func(t *testing.T, preview *nsgotest.Surface, step string) {
		t.Helper()
		if act := lastWindowAction(preview.Window()); act == nsgotest.WindowShow || act == nsgotest.WindowOrderFront {
			t.Fatalf("%s: expected Preview Panel NOT to open, got %q", step, act)
		}
	}

	app := nsgotest.StartApp(t, appWithSeededStore(t, t.TempDir(), seeds), desktopEnv(core.OSWindows))
	app.HotKey("alt+v")
	app.Advance(0)
	panel := app.Surface("id:main-panel")
	preview := app.Surface("id:preview-panel")

	// Panel opens with the selected Clip active (search-input idle), so Space
	// opens Preview Panel without typing into search.
	if panel.Find("id:search-input").Focused {
		t.Fatal("expected search-input to be unfocused on panel open")
	}
	idleBorder := panel.Find("id:search-bar").Style.BorderColor
	assertUnfocused(t, panel, idleBorder, "on panel open")

	// Space on the selected Clip opens Preview Panel immediately.
	panel.Key("space")
	if act := lastWindowAction(preview.Window()); act != nsgotest.WindowShow && act != nsgotest.WindowOrderFront {
		t.Fatalf("expected Space on selected Clip to open preview panel, got %q", act)
	}
	preview.Key("space")
	if act := lastWindowAction(preview.Window()); act != nsgotest.WindowHide {
		t.Fatalf("expected second Space to close preview panel, got %q", act)
	}

	// The first typed key moves focus to search-input and lands in it (IME
	// composes from that key on).
	panel.Key("a")
	if got := panel.Find("id:search-input").Text; got != "a" {
		t.Fatalf("search text after first typed key = %q, want %q", got, "a")
	}
	assertFocused(t, panel, idleBorder, "after first typed key")
	panel.Key("backspace")
	if got := panel.Find("id:search-input").Text; got != "" {
		t.Fatalf("search text after backspace = %q, want empty", got)
	}

	// Focusing the empty search field shows the active border and caret again.
	panel.Press("id:search-input")
	assertFocused(t, panel, idleBorder, "after focusing empty search")

	// Space inside the focused search field types a space instead of previewing.
	panel.Key("space")
	if got := panel.Find("id:search-input").Text; got != " " {
		t.Fatalf("expected Space in focused search to insert a space, got %q", got)
	}
	expectNoPreview(t, preview, "Space in focused empty search")
	panel.Key("backspace")
	if got := panel.Find("id:search-input").Text; got != "" {
		t.Fatalf("search text after Backspace = %q, want empty", got)
	}
	assertFocused(t, panel, idleBorder, "after deleting the space")

	// IME composition keeps the visual active state and never opens Preview on Space.
	panel.Compose("id:search-input", "ni")
	assertFocused(t, panel, idleBorder, "during IME composition")
	panel.Key("space")
	expectNoPreview(t, preview, "Space during IME composition")
	panel.Compose("id:search-input", "")
	if panel.Find("id:search-input").Text != "" {
		panel.Press("id:search-clear")
	}
	assertFocused(t, panel, idleBorder, "after canceled IME composition")

	// Typing non-empty query shows active border and allows typing spaces.
	panel.Type("id:search-input", "alpha")
	assertFocused(t, panel, idleBorder, "with non-empty query")
	panel.Key("space")
	if got := panel.Find("id:search-input").Text; got != "alpha " {
		t.Fatalf("expected space inserted while query non-empty, got %q", got)
	}
	expectNoPreview(t, preview, "Space with non-empty query")

	// Deleting back to length 0 keeps focus, active border, and visible caret.
	for range len("alpha ") {
		panel.Key("backspace")
	}
	assertFocused(t, panel, idleBorder, "after deleting to empty")

	// Clearing via search-clear keeps OS focus and the active state.
	panel.Type("id:search-input", "beta")
	panel.Press("id:search-clear")
	assertFocused(t, panel, idleBorder, "after search-clear")
	panel.Key("space")
	if got := panel.Find("id:search-input").Text; got != " " {
		t.Fatalf("expected Space after search-clear to insert a space, got %q", got)
	}
	expectNoPreview(t, preview, "Space after search-clear")
	panel.Key("backspace")

	// Clearing via Esc keeps focus; Left/Right edit the query instead of cycling Kind.
	panel.Type("id:search-input", "beta")
	panel.Key("escape")
	assertFocused(t, panel, idleBorder, "after Esc clear")
	panel.Type("id:search-input", "beta")
	panel.Key("right")
	if got := panel.Find("id:search-input").Text; got != "beta" {
		t.Fatalf("expected Right in non-empty search to keep query %q, got %q", "beta", got)
	}
	assertFocused(t, panel, idleBorder, "after Right in non-empty search")
	panel.Key("backspace")
	panel.Key("escape")

	// Blurring the empty field restores Space -> Preview Panel and Esc -> hide.
	panel.Key("down")
	panel.Key("up")
	panel.Key("space")
	if act := lastWindowAction(preview.Window()); act != nsgotest.WindowShow && act != nsgotest.WindowOrderFront {
		t.Fatalf("expected Space after blurring empty search to open preview panel, got %q", act)
	}
	preview.Key("escape")

	// Second Esc with empty query hides main panel.
	panel.Key("escape")
	if act := lastWindowAction(panel.Window()); act != nsgotest.WindowHide {
		t.Fatalf("expected second Esc with empty query to hide main panel, got %v", act)
	}
}
