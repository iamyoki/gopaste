package main

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"gopaste/internal/domain/clip"
	"gopaste/internal/platform"
	"gopaste/internal/storage/bbolt"
	"gopaste/internal/storage/memory"
	"gopaste/internal/ui"
)

func seedMinimalClips(now time.Time) []clip.Clip {
	return []clip.Clip{
		{
			ID:        "m1",
			Kind:      clip.KindLink,
			Hash:      clip.ComputeHash(clip.KindLink, []byte("https://github.com/iamyoki/gopaste")),
			Text:      "https://github.com/iamyoki/gopaste",
			CreatedAt: now.Add(-1 * time.Minute),
			UpdatedAt: now.Add(-1 * time.Minute),
		},
		{
			ID:        "m2",
			Kind:      clip.KindText,
			Hash:      clip.ComputeHash(clip.KindText, []byte("alpha note")),
			Text:      "alpha note",
			CreatedAt: now.Add(-2 * time.Minute),
			UpdatedAt: now.Add(-2 * time.Minute),
		},
		{
			ID:        "m3",
			Kind:      clip.KindText,
			Hash:      clip.ComputeHash(clip.KindText, []byte("beta note")),
			Text:      "beta note",
			CreatedAt: now.Add(-3 * time.Minute),
			UpdatedAt: now.Add(-3 * time.Minute),
		},
	}
}

func startMinimalTestApp(t *testing.T, dataDir string, seeds []clip.Clip, opts ...ui.AppOption) (*nsgotest.App, *bbolt.Store) {
	t.Helper()
	store, err := bbolt.Open(dataDir)
	if err != nil {
		t.Fatalf("bbolt.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()
	for _, c := range seeds {
		if err := store.Save(ctx, c); err != nil {
			t.Fatalf("Save(%s): %v", c.ID, err)
		}
	}
	root := func(cx *core.Scope) {
		cb := ui.NewClipboard(cx)
		svc := clip.NewService(clip.ServiceOptions{
			Store:     store,
			Files:     platform.NewFileAccess(),
			Clipboard: cb,
			OCR:       platform.NewOCR(),
			Paster:    platform.NewPaster(),
			Now:       cx.WallTime,
		})
		allOpts := append([]ui.AppOption{
			ui.WithDataDir(dataDir),
			ui.WithClipboard(cb),
			ui.WithFileAccess(platform.NewFileAccess()),
			ui.WithIncognitoStoreFactory(func() clip.Store { return memory.NewStore() }),
			ui.WithDragExportDir(filepath.Join(dataDir, "drag-export")),
			ui.WithSettingsStore(store),
		}, opts...)
		ui.NewApp(svc, allOpts...).Mount(cx)
	}
	env := nsgotest.Environment(core.Environment{
		OS:        core.OSWindows,
		Idiom:     core.IdiomDesktop,
		Locale:    "en-US",
		Lifecycle: core.LifecycleActive,
		Displays: []core.DisplayInfo{{
			ID:           "main",
			Frame:        core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 1440, Height: 900}},
			VisibleFrame: core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 1440, Height: 860}},
		}},
	})
	app := nsgotest.StartApp(t, root, env)
	app.Advance(100 * time.Millisecond)
	return app, store
}

func TestMinimalModeSwitchAndPersistence(t *testing.T) {
	skipIfUnsupportedTarget(t)
	now := time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
	dataDir := t.TempDir()
	app, store := startMinimalTestApp(t, dataDir, seedMinimalClips(now))

	// Default starts in Standard Mode.
	app.HotKey("alt+v")
	stdPanel := app.Surface("id:main-panel")
	if !stdPanel.Exists("id:clip-row-0") {
		t.Fatal("expected Standard Mode clip-row-0")
	}

	// Switch to Minimal Mode from Standard Mode More menu.
	stdPanel.Press("id:more-menu-btn")
	if !stdPanel.Exists("id:menu-minimal-mode") {
		t.Fatal("expected menu-minimal-mode inside More menu")
	}
	stdPanel.Press("id:menu-minimal-mode")
	app.Advance(150 * time.Millisecond)

	if act := lastWindowAction(stdPanel.Window()); act != nsgotest.WindowHide {
		t.Fatalf("expected Standard Mode panel hidden after switching, got %v", act)
	}

	minPanel := app.Surface("id:minimal-panel")
	if !minPanel.Exists("id:minimal-clip-list") {
		t.Fatal("expected minimal-clip-list in Minimal Mode")
	}
	if !minPanel.Exists("id:minimal-row-0") {
		t.Fatal("expected minimal-row-0 in Minimal Mode")
	}
	searchBox := minPanel.Find("id:minimal-search-bar").Bounds()
	row0Box := minPanel.Find("id:minimal-row-0").Bounds()
	if math.Abs(float64(searchBox.Size.Width-row0Box.Size.Width)) > 1 || math.Abs(float64(searchBox.Origin.X-row0Box.Origin.X)) > 1 {
		t.Fatalf("expected search bar same width & X as row 0: search=%+v row0=%+v", searchBox, row0Box)
	}

	// Confirm Minimal Mode uses upper-third center (same as Standard Mode default)
	// independently on the 1440x900 display.
	showReq, hasShow := lastWindowRequestOf(minPanel.Window(), nsgotest.WindowShow)
	if !hasShow {
		t.Fatal("expected Minimal Mode WindowShow request")
	}
	wantX := core.Points((1440 - ui.MinimalPanelWindowWidth) / 2)
	wantY := core.Points(900/3 - ui.MinimalPanelWindowHeight/2)
	if showReq.Frame.Move {
		if math.Abs(float64(showReq.Frame.X-wantX)) > 2 || math.Abs(float64(showReq.Frame.Y-wantY)) > 2 {
			t.Fatalf("expected Minimal Mode upper-third centered at (%v,%v), got (%v,%v)", wantX, wantY, showReq.Frame.X, showReq.Frame.Y)
		}
	}

	// Confirm persisted preference.
	prefs, ok, err := store.LoadSettings(context.Background())
	if err != nil || !ok || !prefs.MinimalMode {
		t.Fatalf("expected MinimalMode=true persisted, got prefs=%+v ok=%v err=%v", prefs, ok, err)
	}

	// Right-click menu (CompactOff desktop popup) switches back to Standard Mode.
	minPanel.RightClick("id:minimal-row-0")
	app.Advance(50 * time.Millisecond)
	if !minPanel.Exists("id:minimal-ctx-standard-mode") {
		t.Fatal("expected minimal-ctx-standard-mode in context menu")
	}
	minPanel.Press("id:minimal-ctx-standard-mode")
	app.Advance(150 * time.Millisecond)

	if act := lastWindowAction(minPanel.Window()); act != nsgotest.WindowHide {
		t.Fatalf("expected Minimal Mode panel hidden after switching back, got %v", act)
	}
	prefs, ok, err = store.LoadSettings(context.Background())
	if err != nil || !ok || prefs.MinimalMode {
		t.Fatalf("expected MinimalMode=false persisted, got prefs=%+v ok=%v err=%v", prefs, ok, err)
	}
}

func TestMinimalModeNavigationSearchKindPreviewAndBlankDismiss(t *testing.T) {
	skipIfUnsupportedTarget(t)
	now := time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
	dataDir := t.TempDir()
	store, err := bbolt.Open(dataDir)
	if err != nil {
		t.Fatalf("bbolt.Open: %v", err)
	}
	prefs := clip.DefaultSettings("alt+v")
	prefs.MinimalMode = true
	if err := store.SaveSettings(context.Background(), prefs); err != nil {
		_ = store.Close()
		t.Fatalf("SaveSettings: %v", err)
	}
	_ = store.Close()

	seeds := append(seedMinimalClips(now), clip.Clip{
		ID:        "img1",
		Kind:      clip.KindImage,
		Hash:      clip.ComputeHash(clip.KindImage, []byte("img-bytes")),
		OCRText:   "SECRET_OCR_MUST_BE_HIDDEN",
		CreatedAt: now,
		UpdatedAt: now,
	})
	app, _ := startMinimalTestApp(t, dataDir, seeds)
	app.HotKey("alt+v")
	app.Advance(100 * time.Millisecond)

	minPanel := app.Surface("id:minimal-panel")
	if !minPanel.Exists("id:minimal-row-0") {
		t.Fatal("expected Minimal Mode opened directly when MinimalMode=true")
	}

	// Image clip in Minimal Mode must NOT display OCR text.
	imgRow := minPanel.Find("id:minimal-row-0")
	if strings.Contains(imgRow.Props.Label, "SECRET_OCR_MUST_BE_HIDDEN") {
		t.Fatalf("expected Image OCR text hidden in Minimal Mode row label, got %q", imgRow.Props.Label)
	}
	if strings.Contains(imgRow.Text, "SECRET_OCR_MUST_BE_HIDDEN") {
		t.Fatalf("expected Image OCR text hidden in Minimal Mode row text, got %q", imgRow.Text)
	}

	// Clicking a Clip row must NOT hide Minimal Mode.
	minPanel.Press("id:minimal-row-1")
	app.Advance(50 * time.Millisecond)
	if act := lastWindowAction(minPanel.Window()); act == nsgotest.WindowHide {
		t.Fatal("expected clicking a Clip row NOT to hide Minimal Mode")
	}
	if !minPanel.Find("id:minimal-row-1").Props.Selected {
		t.Fatal("expected minimal-row-1 selected after click")
	}

	// Down arrow advances selection.
	minPanel.Key("down")
	app.Advance(50 * time.Millisecond)
	if !minPanel.Find("id:minimal-row-2").Props.Selected {
		t.Fatal("expected minimal-row-2 selected after down arrow")
	}

	// Left/Right cycles Clip Kind and reveals reused Standard Mode kind toolbar.
	if minPanel.Exists("id:minimal-kind-bar") {
		t.Fatal("expected minimal-kind-bar hidden on All")
	}
	minPanel.Key("right")
	app.Advance(50 * time.Millisecond)
	if !minPanel.Exists("id:minimal-kind-bar") || !minPanel.Exists("id:kind-toolbar-scroll") {
		t.Fatal("expected minimal-kind-bar with reused kind-toolbar-scroll visible when filtered")
	}
	// Kind toolbar must remain visible above-right even when the search bar has text.
	minPanel.Type("id:minimal-search-input", "a")
	app.Advance(80 * time.Millisecond)
	if !minPanel.Exists("id:minimal-kind-bar") {
		t.Fatal("expected minimal-kind-bar to stay visible while search has text")
	}
	kindBounds := minPanel.Find("id:minimal-kind-bar").Bounds()
	searchBounds := minPanel.Find("id:minimal-search-bar").Bounds()
	if kindBounds.Origin.Y+kindBounds.Size.Height > searchBounds.Origin.Y+2 {
		t.Fatalf("expected minimal-kind-bar above search bar: kind=%+v search=%+v", kindBounds, searchBounds)
	}
	if kindBounds.Origin.X+kindBounds.Size.Width < searchBounds.Origin.X+searchBounds.Size.Width-2 {
		t.Fatalf("expected minimal-kind-bar right-aligned above search bar: kind=%+v search=%+v", kindBounds, searchBounds)
	}
	minPanel.Key("escape")
	app.Advance(80 * time.Millisecond)
	minPanel.Press("id:filter-all")
	app.Advance(100 * time.Millisecond)
	if !minPanel.Exists("id:minimal-kind-bar") {
		t.Fatal("expected minimal-kind-bar to linger briefly after selecting filter-all")
	}
	app.Advance(1600 * time.Millisecond)
	if minPanel.Exists("id:minimal-kind-bar") {
		t.Fatal("expected minimal-kind-bar hidden after delayed auto-hide on filter-all")
	}

	// Typing filters Clips and reveals search bar; Escape clears before hiding panel.
	minPanel.Type("id:minimal-search-input", "beta")
	app.Advance(80 * time.Millisecond)
	if !minPanel.Exists("id:minimal-row-0") || !strings.Contains(minPanel.Find("id:minimal-row-0").Props.Label, "beta note") {
		t.Fatalf("expected beta note filtered to row 0")
	}
	minPanel.Key("escape")
	app.Advance(80 * time.Millisecond)
	if act := lastWindowAction(minPanel.Window()); act == nsgotest.WindowHide {
		t.Fatal("expected first Escape to clear search instead of hiding panel")
	}

	// Space toggles Preview Panel while keeping Minimal Mode open.
	minPanel.Key("space")
	app.Advance(80 * time.Millisecond)
	preview := app.Surface("id:preview-panel")
	if act := lastWindowAction(preview.Window()); act != nsgotest.WindowShow && act != nsgotest.WindowOrderFront {
		t.Fatalf("expected Preview Panel shown on Space, got %v", act)
	}
	minPanel.Key("space")
	app.Advance(80 * time.Millisecond)
	if act := lastWindowAction(preview.Window()); act != nsgotest.WindowHide {
		t.Fatalf("expected Preview Panel hidden on second Space, got %v", act)
	}

	// Right-click Pin updates clip state.
	minPanel.RightClick("id:minimal-row-0")
	app.Advance(50 * time.Millisecond)
	minPanel.Press("id:minimal-ctx-pin")
	app.Advance(80 * time.Millisecond)
	if !minPanel.Exists("id:minimal-pin-badge-0") {
		t.Fatal("expected minimal-pin-badge-0 after pinning via context menu")
	}

	// Clicking blank backdrop dismisses Minimal Mode.
	minPanel.Press("id:minimal-backdrop-dismiss")
	app.Advance(80 * time.Millisecond)
	if act := lastWindowAction(minPanel.Window()); act != nsgotest.WindowHide {
		t.Fatalf("expected clicking blank backdrop to hide Minimal Mode, got %v", act)
	}
}

func TestMinimalModeSettingsSwitchAndCaretCentering(t *testing.T) {
	skipIfUnsupportedTarget(t)
	now := time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
	dataDir := t.TempDir()
	fakeCaret := &fakeCaretLocator{
		ok:   true,
		rect: clip.CaretRect{X: 200, Y: 390, Width: 2, Height: 20},
	}
	app, store := startMinimalTestApp(t, dataDir, seedMinimalClips(now), ui.WithCaretLocator(fakeCaret))

	// Open Settings and toggle Minimal Mode on.
	app.HotKey("alt+v")
	stdPanel := app.Surface("id:main-panel")
	stdPanel.Press("id:more-menu-btn")
	stdPanel.Press("id:menu-settings")
	app.Advance(80 * time.Millisecond)
	settingsWin := app.Surface("id:settings-window")
	settingsWin.Press("id:settings-minimal-mode")
	app.Advance(150 * time.Millisecond)

	prefs, ok, err := store.LoadSettings(context.Background())
	if err != nil || !ok || !prefs.MinimalMode {
		t.Fatalf("expected MinimalMode=true via Settings switch, got prefs=%+v ok=%v err=%v", prefs, ok, err)
	}

	// Enable ShowAtCaret and reopen Minimal Mode via hotkey.
	settingsWin.Press("id:settings-show-at-caret")
	app.Advance(80 * time.Millisecond)
	app.HotKey("alt+v")
	app.Advance(50 * time.Millisecond)
	app.HotKey("alt+v")
	app.Advance(100 * time.Millisecond)

	minPanel := app.Surface("id:minimal-panel")
	showReq, hasShow := lastWindowRequestOf(minPanel.Window(), nsgotest.WindowShow)
	if !hasShow {
		t.Fatal("expected minimalPanel WindowShow request")
	}
	if showReq.Frame.Move {
		selectedCenterY := showReq.Frame.Y + 224
		if math.Abs(float64(selectedCenterY-400)) > 2 {
			t.Fatalf("expected Minimal Mode centered selected row aligned to caret midY=400, got %v (frame=%+v)", selectedCenterY, showReq.Frame)
		}
	}
}

func TestNewCaptureSelectsNewClipAcrossModeSwitches(t *testing.T) {
	skipIfUnsupportedTarget(t)
	now := time.Date(2024, 1, 1, 8, 0, 0, 0, time.UTC)
	app, _ := startMinimalTestApp(t, t.TempDir(), seedMinimalClips(now))

	// Open Standard Mode, switch to Minimal Mode, scroll down to row 2 (m3),
	// then switch back to Standard Mode so minimalPanel stays mounted & hidden
	// at its scrolled offset.
	app.HotKey("alt+v")
	stdPanel := app.Surface("id:main-panel")
	stdPanel.Press("id:more-menu-btn")
	stdPanel.Press("id:menu-minimal-mode")
	app.Advance(150 * time.Millisecond)

	minPanel := app.Surface("id:minimal-panel")
	minPanel.Key("down")
	minPanel.Key("down")
	app.Advance(220 * time.Millisecond)
	if !minPanel.Find("id:minimal-row-2").Props.Selected {
		t.Fatal("expected minimal-row-2 selected before switching back")
	}

	minPanel.RightClick("id:minimal-row-2")
	app.Advance(50 * time.Millisecond)
	minPanel.Press("id:minimal-ctx-standard-mode")
	app.Advance(150 * time.Millisecond)

	// Hide Standard Mode, capture a new Clip, reopen Standard Mode -> row 0 must be selected.
	app.HotKey("alt+v")
	app.Advance(50 * time.Millisecond)
	simulateCopy(app, "fresh clip")
	app.Advance(250 * time.Millisecond)
	app.HotKey("alt+v")
	app.Advance(100 * time.Millisecond)

	row0 := stdPanel.Find("id:clip-row-0")
	if !row0.Props.Selected || !strings.Contains(row0.Props.Label, "fresh clip") {
		t.Fatalf("expected Standard Mode row 0 ('fresh clip') selected after new capture, got selected=%v label=%q", row0.Props.Selected, row0.Props.Label)
	}

	// Switch back to Minimal Mode, navigate to row 2, hide, capture a new Clip -> row 0 selected.
	stdPanel.Press("id:more-menu-btn")
	stdPanel.Press("id:menu-minimal-mode")
	app.Advance(150 * time.Millisecond)
	minPanel.Key("down")
	minPanel.Key("down")
	app.Advance(220 * time.Millisecond)
	app.HotKey("alt+v")
	app.Advance(50 * time.Millisecond)
	simulateCopy(app, "fresh minimal clip")
	app.Advance(250 * time.Millisecond)
	app.HotKey("alt+v")
	app.Advance(100 * time.Millisecond)

	minRow0 := minPanel.Find("id:minimal-row-0")
	if !minRow0.Props.Selected || !strings.Contains(minRow0.Props.Label, "fresh minimal clip") {
		t.Fatalf("expected Minimal Mode row 0 ('fresh minimal clip') selected after new capture, got selected=%v label=%q", minRow0.Props.Selected, minRow0.Props.Label)
	}

	// Reopening Minimal Mode without a new capture keeps the user's selected row.
	minPanel.Key("down")
	app.Advance(220 * time.Millisecond)
	if !minPanel.Find("id:minimal-row-1").Props.Selected {
		t.Fatal("expected minimal-row-1 selected before hide")
	}
	app.HotKey("alt+v")
	app.Advance(50 * time.Millisecond)
	app.HotKey("alt+v")
	app.Advance(100 * time.Millisecond)
	if !minPanel.Find("id:minimal-row-1").Props.Selected {
		t.Fatal("expected minimal-row-1 to stay selected when reopening without a new capture")
	}
}

func TestScrollToTopOnNewCaptureAndRevealOnModeSwitch(t *testing.T) {
	skipIfUnsupportedTarget(t)
	now := time.Date(2024, 1, 1, 8, 0, 0, 0, time.UTC)
	seeds := make([]clip.Clip, 0, 25)
	for i := range 25 {
		txt := fmt.Sprintf("clip-%02d", i)
		seeds = append(seeds, clip.Clip{
			ID:        txt,
			Kind:      clip.KindText,
			Hash:      clip.ComputeHash(clip.KindText, []byte(txt)),
			Text:      txt,
			CreatedAt: now.Add(-time.Duration(i) * time.Minute),
			UpdatedAt: now.Add(-time.Duration(i) * time.Minute),
		})
	}
	app, _ := startMinimalTestApp(t, t.TempDir(), seeds)

	// Open Standard Mode and navigate down to row 20 (overflowing the viewport).
	app.HotKey("alt+v")
	stdPanel := app.Surface("id:main-panel")
	for range 20 {
		stdPanel.Key("down")
	}
	app.Advance(100 * time.Millisecond)
	if !stdPanel.Find("id:clip-row-20").Props.Selected {
		t.Fatal("expected clip-row-20 selected")
	}

	// Hide and reopen without capturing anything new -> selection and scroll stay at row 20.
	app.HotKey("alt+v")
	app.Advance(50 * time.Millisecond)
	app.HotKey("alt+v")
	app.Advance(100 * time.Millisecond)
	if !stdPanel.Exists("id:clip-row-20") || !stdPanel.Find("id:clip-row-20").Props.Selected {
		t.Fatal("expected clip-row-20 to remain selected and visible when reopening without new capture")
	}

	// Hide, capture a brand-new Clip, reopen Standard Mode -> row 0 selected and scrolled to top.
	app.HotKey("alt+v")
	app.Advance(50 * time.Millisecond)
	simulateCopy(app, "brand-new-top")
	app.Advance(100 * time.Millisecond)
	app.HotKey("alt+v")
	app.Advance(100 * time.Millisecond)
	row0 := stdPanel.Find("id:clip-row-0")
	if !row0.Props.Selected || !strings.Contains(row0.Props.Label, "brand-new-top") {
		t.Fatalf("expected row 0 ('brand-new-top') selected and visible at top, got selected=%v label=%q", row0.Props.Selected, row0.Props.Label)
	}

	// Select row 20 in Standard Mode, then switch to Minimal Mode -> minimal-row-20 selected & revealed.
	for range 20 {
		stdPanel.Key("down")
	}
	app.Advance(100 * time.Millisecond)
	stdPanel.Press("id:more-menu-btn")
	stdPanel.Press("id:menu-minimal-mode")
	app.Advance(250 * time.Millisecond)

	minPanel := app.Surface("id:minimal-panel")
	if !minPanel.Exists("id:minimal-row-20") || !minPanel.Find("id:minimal-row-20").Props.Selected {
		t.Fatal("expected minimal-row-20 selected and revealed after switching to Minimal Mode")
	}

	// Select row 18 in Minimal Mode, then switch back to Standard Mode -> clip-row-18 selected & revealed.
	minPanel.Key("up")
	minPanel.Key("up")
	app.Advance(220 * time.Millisecond)
	minPanel.RightClick("id:minimal-row-18")
	app.Advance(50 * time.Millisecond)
	minPanel.Press("id:minimal-ctx-standard-mode")
	app.Advance(250 * time.Millisecond)

	if !stdPanel.Exists("id:clip-row-18") || !stdPanel.Find("id:clip-row-18").Props.Selected {
		t.Fatal("expected clip-row-18 selected and revealed after switching back to Standard Mode")
	}
}

func TestColdStartStandardToMinimalModeStaysVisible(t *testing.T) {
	skipIfUnsupportedTarget(t)
	now := time.Date(2024, 1, 1, 8, 0, 0, 0, time.UTC)
	app, _ := startMinimalTestApp(t, t.TempDir(), seedMinimalClips(now))

	displays := []core.DisplayInfo{{
		ID:           "main",
		Frame:        core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 1440, Height: 900}},
		VisibleFrame: core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 1440, Height: 860}},
	}}
	env := func(lc core.Lifecycle) core.Environment {
		return core.Environment{
			OS:        core.OSWindows,
			Idiom:     core.IdiomDesktop,
			Locale:    "en-US",
			Lifecycle: lc,
			Displays:  displays,
		}
	}

	// Cold start in Standard Mode (minimalPanel is nil), open Standard Mode, switch to Minimal Mode.
	app.HotKey("alt+v")
	stdPanel := app.Surface("id:main-panel")
	stdPanel.Press("id:more-menu-btn")
	stdPanel.Press("id:menu-minimal-mode")

	// Immediately simulate the hidden native HWND's initial LifecycleBackground report
	// or transient deactivation while switching panels; Minimal Mode must stay visible.
	app.SetEnvironment(env(core.LifecycleBackground))
	minPanel := app.Surface("id:minimal-panel")
	reqs := minPanel.Window()
	var lastVisAction nsgotest.WindowAction
	for i := len(reqs) - 1; i >= 0; i-- {
		switch reqs[i].Action {
		case nsgotest.WindowShow, nsgotest.WindowOrderFront, nsgotest.WindowHide:
			lastVisAction = reqs[i].Action
		}
		if lastVisAction != "" {
			break
		}
	}
	if lastVisAction != nsgotest.WindowShow && lastVisAction != nsgotest.WindowOrderFront {
		t.Fatalf("expected minimalPanel to remain visible during cold-start mode switch, got last visibility action %q (all=%+v)", lastVisAction, reqs)
	}

	// Once Minimal Mode activates, the mode-switch guard clears immediately so
	// subsequent blur-hide still works even within the guard timeout window.
	app.SetEnvironment(env(core.LifecycleActive))
	app.Advance(20 * time.Millisecond)
	app.SetEnvironment(env(core.LifecycleInactive))
	if act := lastWindowAction(minPanel.Window()); act != nsgotest.WindowHide {
		t.Fatalf("expected minimalPanel to blur-hide after activation, got last action %v", act)
	}
}
