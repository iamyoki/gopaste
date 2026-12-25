// Package ui implements GoPaste's NSGo desktop shell: tray icon, V3
// SidebarShellInset floating main panel, dynamic Clip Kind filter toolbar,
// keyboard navigation, pin/delete/clear management, and built-in Preview Panel.
package ui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"gopaste/internal/domain/clip"
	"gopaste/internal/sync/github"
	"gopaste/internal/locales"
)

var allKindOrder = []clip.Kind{
	clip.KindText,
	clip.KindLink,
	clip.KindColor,
	clip.KindImage,
	clip.KindVideo,
	clip.KindAudio,
	clip.KindFile,
}

func hstack(style core.Style, children ...core.Node) core.Node {
	baseStyle := core.Style{Direction: core.Row, AlignItems: core.AlignCenter}
	return core.View{Style: baseStyle.Merge(style), Children: children}
}

func vstack(style core.Style, children ...core.Node) core.Node {
	baseStyle := core.Style{Direction: core.Column}
	return core.View{Style: baseStyle.Merge(style), Children: children}
}

// AppOption configures an App during construction.
type AppOption func(*App)

// WithClipboard attaches the ScopeClipboard used to suppress self-write echoes.
func WithClipboard(cb *ScopeClipboard) AppOption {
	return func(a *App) {
		a.clipboard = cb
	}
}

// WithOnSync registers the handler invoked when the user chooses Sync in the panel menu.
func WithOnSync(fn func()) AppOption {
	return func(a *App) {
		a.onSync = fn
	}
}

// WithOnSettings registers the handler invoked when the user chooses Settings in the panel menu.
func WithOnSettings(fn func()) AppOption {
	return func(a *App) {
		a.onSettings = fn
	}
}

// WithAppInfo overrides the app identity shown in the UI (defaults to core.App()).
func WithAppInfo(info core.AppInfo) AppOption {
	return func(a *App) {
		a.appInfo = info
	}
}

// App holds GoPaste's UI state and desktop surfaces.
type App struct {
	svc              *clip.Service
	appInfo          core.AppInfo
	clipboard        *ScopeClipboard
	paster           clip.Paster
	ocrAdapter       clip.OCR
	watcher          *clipboardWatcher
	settingsStore    clip.SettingsStore
	settingsWriter   *settingsWriter
	settingsSections []SettingsSection
	launchAtLoginFn  func(cx *core.Scope, on bool)
	settings         *settingsState
	syncer             *github.Syncer
	secrets            clip.Secrets
	syncDebounce       time.Duration
	syncMinInterval    time.Duration
	syncManualCooldown time.Duration
	syncScheduleSet    bool
	sync               *syncState
	media            *mediaThumbs
	ocr              *ocrState
	preview          *previewState
	quickLookFn      func(cx *core.Scope, path string) bool
	onSync           func()
	onSettings       func()

	root                *core.Scope
	allClips            *core.Signal[[]clip.Clip]
	clips               *core.Signal[[]clip.Clip]
	query               *core.Signal[string]
	composing           *core.Signal[bool]
	kind                *core.Signal[clip.Kind]
	selectedID          *core.Signal[string]
	sidebarOpen         *core.Signal[bool]
	alwaysOnTop         *core.Signal[bool]
	menuOpen            *core.Signal[bool]
	clearConfirmOpen    *core.Signal[bool]
	previewOpen         *core.Signal[bool]
	accessibilityDenied *core.Signal[bool]
	pasteError          *core.Signal[string]

	searchRef          core.Ref
	panelFocusRef      core.Ref
	panelWidth         *core.Signal[float32]
	panelHeight        *core.Signal[float32]
	panelMoved         *core.Signal[bool]
	panelDefaultPosSet bool
	panelDefaultX      float32
	panelDefaultY      float32
	panelLastPosSet    bool
	panelLastX         float32
	panelLastY         float32
	panelFramedByApp   bool
	panelRestoring     bool
	stopPanelRestore   func() bool

	mainPanel    *desktop.Window
	previewPanel *desktop.Window
	tray         *desktop.Tray
	hotKey       *desktop.HotKey
}

// NewApp constructs the UI shell bound to svc.
func NewApp(svc *clip.Service, opts ...AppOption) *App {
	a := &App{svc: svc, appInfo: core.App()}
	for _, opt := range opts {
		if opt != nil {
			opt(a)
		}
	}
	return a
}

// Mount attaches the tray icon, floating panels, and global shortcut to cx.
func (a *App) Mount(cx *core.Scope) {
	a.root = cx
	a.allClips = core.NewSignalFunc[[]clip.Clip](cx, nil, nil)
	a.clips = core.NewSignalFunc[[]clip.Clip](cx, nil, nil)
	a.query = core.NewSignal(cx, "")
	a.composing = core.NewSignal(cx, false)
	a.kind = core.NewSignal[clip.Kind](cx, "")
	a.selectedID = core.NewSignal(cx, "")
	a.sidebarOpen = core.NewSignal(cx, true)
	a.menuOpen = core.NewSignal(cx, false)
	a.clearConfirmOpen = core.NewSignal(cx, false)
	a.previewOpen = core.NewSignal(cx, false)
	a.alwaysOnTop = core.NewSignal(cx, false)
	a.accessibilityDenied = core.NewSignal(cx, false)
	a.pasteError = core.NewSignal(cx, "")
	a.media = newMediaThumbs(cx)
	a.ocr = newOCRState(a, cx)
	a.preview = newPreviewState(cx, a.quickLookFn)

	desktop.SetShutdownMode(cx, desktop.ShutdownOnExplicit)

	a.settingsWriter = newSettingsWriter(a.settingsStore)
	cx.Cleanup(func() {
		a.flushPreviewSize()
		a.settingsWriter.flush()
	})
	prefs, settingsFound := a.loadInitialSettings(cx)
	initW, initH := initialPanelSize(prefs.PanelWidth, prefs.PanelHeight)
	a.initPanelSize(cx, initW, initH, prefs)
	a.initSettingsWithPrefs(cx, prefs, settingsFound)
	a.initSync(cx)

	panelOpts := desktop.PanelOptions{
		Width:      core.Points(initW),
		Height:     core.Points(initH),
		HideOnBlur: false,
		Material:   core.WindowMaterialPopover,
		Key:        "gopaste-main",
	}
	if prefs.PanelMoved {
		panelOpts.Frame = core.WindowFrame{
			X:      core.Points(prefs.PanelX),
			Y:      core.Points(prefs.PanelY),
			Width:  core.Points(initW),
			Height: core.Points(initH),
			Move:   true,
		}
	}
	a.mainPanel = desktop.OpenPanel(cx, panelOpts, a.mainPanelView)

	previewW, previewH := clip.DefaultPreviewWidth, clip.DefaultPreviewHeight
	if a.settings != nil {
		previewW, previewH = a.settings.prefs.GetUntracked().PreviewSize()
	}

	a.previewPanel = desktop.OpenWindow(cx, desktop.WindowOptions{
		Title:    locales.PreviewTitle(cx),
		Width:    core.Points(previewW),
		Height:   core.Points(previewH),
		Hidden:   true,
		Material: core.WindowMaterialPopover,
		TitleBar: core.TitleBarHidden,
		Key:      "gopaste-preview",
		Constraints: core.WindowConstraints{
			MinWidth:  clip.MinPreviewWidth,
			MinHeight: clip.MinPreviewHeight,
		},
	}, a.previewPanelView)
	if a.previewPanel != nil {
		a.previewPanel.OnClosing(a.root, func(c *desktop.WindowClosing) {
			c.Cancel()
			a.closePreviewPanel()
		})
	}

	a.tray = desktop.NewTray(cx, desktop.TrayOptions{
		View: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
				Children: []core.Node{
					core.Icon{SVG: lucide.Clipboard(), Style: core.Style{Width: core.Pt(16), Height: core.Pt(16)}},
				},
			}
		},
		Tooltip: locales.TrayTooltip(cx),
		Panel:   a.mainPanel,
		Menu:    func() []desktop.MenuItem { return a.trayMenu(cx) },
	})

	a.watcher = newClipboardWatcher(cx, clipboardPollInterval, a.handleCaptured)
	if a.clipboard != nil {
		a.clipboard.setOnSelfWrite(a.watcher.markSelfWrite)
	}

	a.refresh(true)
	a.watcher.start()
}

// Refresh reloads Clip History from the backing service.
func (a *App) Refresh() {
	a.refresh(false)
}

// SelectedClip returns the currently selected Clip, if any.
func (a *App) SelectedClip() (clip.Clip, bool) {
	id := a.selectedID.GetUntracked()
	for _, it := range a.clips.GetUntracked() {
		if it.ID == id {
			return it, true
		}
	}
	return clip.Clip{}, false
}

func (a *App) toggleMainPanel() {
	if a.mainPanel == nil {
		return
	}
	if a.mainPanel.Visible() {
		a.hidePanels()
		return
	}
	a.showAndFocusSearch()
}

func (a *App) showAndFocusSearch() {
	if a.mainPanel == nil {
		return
	}
	moved := a.panelMoved != nil && a.panelMoved.GetUntracked()
	if moved && a.panelLastPosSet {
		a.mainPanel.SetFrame(core.WindowFrame{
			X:      core.Points(a.panelLastX),
			Y:      core.Points(a.panelLastY),
			Width:  core.Points(a.panelWidth.GetUntracked()),
			Height: core.Points(a.panelHeight.GetUntracked()),
			Move:   true,
		})
		a.panelFramedByApp = true
		a.mainPanel.Show()
	} else {
		a.mainPanel.Show()
		if a.panelFramedByApp && a.root != nil {
			desktop.CursorPoint(a.root, func(pt core.Point, available bool) {
				if !available || a.mainPanel == nil || a.root == nil || a.root.Disposed() {
					return
				}
				if !core.Untracked(a.root, a.mainPanel.Visible) {
					return
				}
				if a.panelMoved != nil && a.panelMoved.GetUntracked() {
					return
				}
				disp, ok := displayAtPoint(a.root, pt)
				if !ok {
					return
				}
				w := core.Points(a.panelWidth.GetUntracked())
				h := core.Points(a.panelHeight.GetUntracked())
				next := computeDefaultPanelFrame(disp, w, h)
				if !next.Move {
					return
				}
				cur := a.mainPanel.Frame()
				if !cur.Move || isPanelPosModified(float32(cur.X), float32(cur.Y), float32(next.X), float32(next.Y), true) || isPanelSizeModified(float32(cur.Width), float32(cur.Height)) {
					a.beginPanelRestoreGuard()
					a.panelDefaultX = float32(next.X)
					a.panelDefaultY = float32(next.Y)
					a.panelDefaultPosSet = true
					a.mainPanel.SetFrame(next)
				}
			})
		}
	}
	a.mainPanel.Focus()
	if a.root != nil {
		a.root.Run(func() {
			a.root.AfterFunc(0, func() { a.searchRef.Focus() })
		})
	}
}

func (a *App) hidePanels() {
	a.closePreviewPanelNoFocus()
	a.composing.Set(false)
	a.menuOpen.Set(false)
	a.clearConfirmOpen.Set(false)
	if a.mainPanel != nil {
		a.mainPanel.Hide()
	}
}

func (a *App) toggleAlwaysOnTop() {
	a.alwaysOnTop.Set(!a.alwaysOnTop.GetUntracked())
}

func filterVisibleKinds(all []clip.Clip) []clip.Kind {
	present := make(map[clip.Kind]bool)
	for _, c := range all {
		present[c.Kind] = true
	}
	out := make([]clip.Kind, 0, len(allKindOrder)+1)
	out = append(out, "")
	for _, k := range allKindOrder {
		if present[k] {
			out = append(out, k)
		}
	}
	return out
}

func (a *App) visibleKinds() []clip.Kind {
	return filterVisibleKinds(a.allClips.Get())
}

func (a *App) visibleKindsUntracked() []clip.Kind {
	return filterVisibleKinds(a.allClips.GetUntracked())
}

func (a *App) ensureValidKind(all []clip.Clip) {
	cur := a.kind.GetUntracked()
	if cur == "" {
		return
	}
	for _, c := range all {
		if c.Kind == cur {
			return
		}
	}
	a.kind.Set("")
}

func (a *App) refresh(selectFirst bool) {
	if a.svc == nil {
		return
	}
	all, err := a.svc.List(context.Background(), clip.Filter{})
	if err != nil {
		return
	}
	a.allClips.Set(all)
	a.ensureValidKind(all)
	a.ocr.pruneTo(all)

	kindVal := a.kind.GetUntracked()
	queryVal := a.query.GetUntracked()
	items := all
	if kindVal != "" || strings.TrimSpace(queryVal) != "" {
		items, err = a.svc.List(context.Background(), clip.Filter{
			Kind:  kindVal,
			Query: queryVal,
		})
		if err != nil {
			return
		}
	}
	a.clips.Set(items)
	if len(items) == 0 {
		a.selectedID.Set("")
		return
	}
	if selectFirst {
		a.selectedID.Set(items[0].ID)
		return
	}
	cur := a.selectedID.GetUntracked()
	for _, it := range items {
		if it.ID == cur {
			return
		}
	}
	a.selectedID.Set(items[0].ID)
}

func (a *App) handleCaptured(in clip.CaptureInput) {
	if a.svc == nil {
		return
	}
	c, stored, err := a.svc.Capture(context.Background(), in)
	if err == nil && stored {
		selectFirst := true
		if a.alwaysOnTop != nil && a.alwaysOnTop.GetUntracked() &&
			a.mainPanel != nil && a.root != nil && core.Untracked(a.root, a.mainPanel.Visible) &&
			a.selectedID.GetUntracked() != "" {
			selectFirst = false
		}
		a.refresh(selectFirst)
		a.scheduleSync()
		if c.Kind == clip.KindImage && c.OCRText == "" && a.hasOCR() {
			a.enqueueOCR(c.ID, false)
		}
	}
}

func (a *App) togglePin(id string) {
	if a.svc == nil || id == "" {
		return
	}
	if _, err := a.svc.TogglePin(context.Background(), id); err != nil {
		return
	}
	a.refresh(false)
	a.scheduleSync()
}

func (a *App) isPinned(id string) bool {
	for _, it := range a.clips.Get() {
		if it.ID == id {
			return it.Pinned
		}
	}
	return false
}

func (a *App) deleteClip(id string) {
	if a.svc == nil || id == "" {
		return
	}
	if err := a.svc.Delete(context.Background(), id); err != nil {
		return
	}
	a.refresh(false)
	a.scheduleSync()
}

func (a *App) clearAllClips() {
	if a.svc == nil {
		return
	}
	_, _ = a.svc.ClearAll(context.Background())
	a.refresh(false)
	a.scheduleSync()
}

func (a *App) cycleKind(delta int) {
	kinds := a.visibleKindsUntracked()
	if len(kinds) <= 1 {
		return
	}
	cur := a.kind.GetUntracked()
	idx := 0
	for i, k := range kinds {
		if k == cur {
			idx = i
			break
		}
	}
	next := kinds[(idx+delta+len(kinds))%len(kinds)]
	a.kind.Set(next)
	a.refresh(false)
	a.blurSearchToPanel()
}

func (a *App) moveSelection(delta int) {
	list := a.clips.GetUntracked()
	if len(list) == 0 {
		return
	}
	cur := a.selectedID.GetUntracked()
	idx := 0
	for i, c := range list {
		if c.ID == cur {
			idx = i
			break
		}
	}
	next := (idx + delta + len(list)) % len(list)
	a.selectedID.Set(list[next].ID)
	a.blurSearchToPanel()
}

func (a *App) isSearchIdle() bool {
	return a.query.Get() == "" && !a.composing.Get()
}

func (a *App) blurSearchToPanel() {
	a.searchRef.Blur()
	a.panelFocusRef.Focus()
}

func (a *App) handleTypeAnywhere(ev core.KeyEvent) bool {
	if a.clearConfirmOpen.GetUntracked() || a.menuOpen.GetUntracked() {
		return false
	}
	if ev.Modifiers.Control || ev.Modifiers.Alt || ev.Modifiers.Platform {
		return false
	}
	if ev.Key == "backspace" {
		q := a.query.GetUntracked()
		if q != "" {
			_, size := utf8.DecodeLastRuneInString(q)
			a.query.Set(q[:len(q)-size])
			a.refresh(false)
		}
		a.searchRef.Focus()
		return true
	}
	if utf8.RuneCountInString(ev.Key) == 1 {
		ch := ev.Key
		if ev.Modifiers.Shift {
			ch = strings.ToUpper(ch)
		}
		a.query.Set(a.query.GetUntracked() + ch)
		a.refresh(false)
		a.searchRef.Focus()
		return true
	}
	return false
}

func (a *App) trayMenu(cx *core.Scope) []desktop.MenuItem {
	return []desktop.MenuItem{
		{Label: locales.MenuShow(cx), OnSelect: a.toggleMainPanel},
		{Label: locales.MenuAlwaysOnTop(cx), Checkable: true, Checked: a.alwaysOnTop.Get(), OnSelect: a.toggleAlwaysOnTop},
		{Label: locales.MenuSync(cx), OnSelect: a.SyncNow},
		{Label: locales.MenuSettings(cx), OnSelect: a.OpenSettings},
		{Separator: true},
		{Label: locales.MenuQuit(cx), OnSelect: func() { cx.Quit() }},
	}
}

func (a *App) selectedClip() (clip.Clip, bool) {
	id := a.selectedID.Get()
	list := a.clips.Get()
	for _, it := range list {
		if it.ID == id {
			return it, true
		}
	}
	if len(list) > 0 {
		return list[0], true
	}
	return clip.Clip{}, false
}

func (a *App) mainPanelView(cx *core.Scope) core.Node {
	ui.SetAdapt(cx, ui.Adapt{Touch: ui.TouchAuto, Compact: ui.CompactAuto, System: ui.SystemAuto})
	colors := ui.ColorsOf(cx)

	cx.Effect(func() {
		if a.alwaysOnTop.Get() {
			desktop.SetWindowLevel(cx, desktop.WindowLevelFloating)
		} else {
			desktop.SetWindowLevel(cx, desktop.WindowLevelNormal)
		}
	})
	// Edge-guard blur-hide: read Visible untracked and only hide on Active -> inactive transitions.
	prevLC := core.Untracked(cx, cx.Env().Lifecycle)
	cx.Effect(func() {
		lc := cx.Env().Lifecycle()
		wasActive := prevLC == core.LifecycleActive
		prevLC = lc
		if wasActive && lc != core.LifecycleActive && !a.alwaysOnTop.GetUntracked() && !a.menuOpen.GetUntracked() {
			mainVis := a.mainPanel != nil && core.Untracked(cx, a.mainPanel.Visible)
			prevVis := a.previewPanel != nil && core.Untracked(cx, a.previewPanel.Visible)
			if mainVis || prevVis {
				a.hidePanels()
			}
		}
	})

	wasFrameVisible := false
	cx.Effect(func() {
		vis := a.mainPanel != nil && a.mainPanel.Visible()
		f := desktop.Frame(cx)
		if !vis {
			wasFrameVisible = false
			return
		}
		justShown := !wasFrameVisible
		wasFrameVisible = true
		if !f.Move || a.panelRestoring {
			return
		}
		fx, fy := float32(f.X), float32(f.Y)
		fw, fh := float32(f.Width), float32(f.Height)
		isMovedFlag := a.panelMoved != nil && a.panelMoved.GetUntracked()
		if justShown && !isMovedFlag {
			a.panelDefaultX = fx
			a.panelDefaultY = fy
			a.panelDefaultPosSet = true
			return
		}
		if !a.panelDefaultPosSet {
			if isMovedFlag {
				a.panelLastX = fx
				a.panelLastY = fy
				a.panelLastPosSet = true
				a.savePanelFrame(fw, fh, fx, fy, true)
				return
			}
			a.panelDefaultX = fx
			a.panelDefaultY = fy
			a.panelDefaultPosSet = true
			return
		}
		moved := isPanelPosModified(fx, fy, a.panelDefaultX, a.panelDefaultY, true)
		if a.panelMoved != nil && a.panelMoved.GetUntracked() != moved {
			a.panelMoved.Set(moved)
		}
		if moved {
			a.panelLastX = fx
			a.panelLastY = fy
			a.panelLastPosSet = true
		} else {
			a.panelLastPosSet = false
		}
		if moved || isPanelSizeModified(fw, fh) {
			a.savePanelFrame(fw, fh, fx, fy, moved)
		} else {
			a.savePanelFrame(0, 0, 0, 0, false)
		}
	})

	wasVisible := false
	cx.Effect(func() {
		vis := a.mainPanel.Visible()
		if vis && !wasVisible {
			cx.AfterFunc(0, func() { a.searchRef.Focus() })
		}
		wasVisible = vis
	})

	// Dynamically bind Space: when search is idle (empty and not IME composing),
	// capture Space even while the input keeps OS focus for IME readiness.
	// While typing or composing, yield Space to the focused input so typing and
	// candidate selection work normally (while keeping Space working when the
	// user arrows into the list).
	cx.Effect(func() {
		if a.clearConfirmOpen.Get() || a.menuOpen.Get() {
			return
		}
		when := core.KeyNotEditing
		if a.isSearchIdle() {
			when = core.KeyAlways
		}
		cx.OnKeyWith("space", core.KeyOptions{When: when}, func() {
			a.togglePreviewPanel()
		})
	})
	cx.OnKeyWith("left", core.KeyOptions{When: core.KeyAlways}, func() {
		if a.clearConfirmOpen.GetUntracked() || a.menuOpen.GetUntracked() {
			return
		}
		a.cycleKind(-1)
	})
	cx.OnKeyWith("right", core.KeyOptions{When: core.KeyAlways}, func() {
		if a.clearConfirmOpen.GetUntracked() || a.menuOpen.GetUntracked() {
			return
		}
		a.cycleKind(1)
	})
	cx.OnKeyWith("up", core.KeyOptions{When: core.KeyAlways}, func() {
		if a.clearConfirmOpen.GetUntracked() || a.menuOpen.GetUntracked() {
			return
		}
		a.moveSelection(-1)
	})
	cx.OnKeyWith("down", core.KeyOptions{When: core.KeyAlways}, func() {
		if a.clearConfirmOpen.GetUntracked() || a.menuOpen.GetUntracked() {
			return
		}
		a.moveSelection(1)
	})
	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, func() {
		if a.clearConfirmOpen.GetUntracked() {
			a.clearConfirmOpen.Set(false)
			return
		}
		if a.menuOpen.GetUntracked() {
			a.menuOpen.Set(false)
			return
		}
		if a.previewOpen.GetUntracked() {
			a.closePreviewPanel()
			return
		}
		if a.query.GetUntracked() != "" {
			a.query.Set("")
			a.refresh(false)
			a.searchRef.Focus()
			return
		}
		a.hidePanels()
	})
	cx.OnKeyWith("shift+enter", core.KeyOptions{When: core.KeyAlways}, func() {
		if a.clearConfirmOpen.GetUntracked() || a.menuOpen.GetUntracked() {
			return
		}
		a.copySelected()
	})
	cx.OnKeyWith("enter", core.KeyOptions{When: core.KeyAlways}, func() {
		if a.clearConfirmOpen.GetUntracked() || a.menuOpen.GetUntracked() {
			return
		}
		a.pasteSelected()
	})

	return core.View{
		TestID:    "main-panel",
		Ref:       &a.panelFocusRef,
		Focusable: func() bool { return true },
		OnKeyDown: a.handleTypeAnywhere,
		Desktop:   core.DesktopViewProps{WindowDrag: core.WindowDragOn},
		Style:     core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
		Children: []core.Node{
			vstack(core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				ui.SidebarShell{
					TestID:         "sidebar-shell",
					Variant:        ui.SidebarShellInset,
					DefaultWidth:   310,
					MinWidth:       260,
					MaxWidth:       420,
					Open:           a.sidebarOpen.Get,
					OnOpenChange:   func(open bool) { a.sidebarOpen.Set(open) },
					ToggleLabel:    locales.ToggleSidebar(cx),
					ResizeLabel:    locales.ResizeSidebar(cx),
					SidebarActions: []core.Node{a.kindIconToolbar(cx)},
					Sidebar: []core.Node{
						core.View{
							Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
							Style:   core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Gap: 8},
							Children: []core.Node{
								core.View{
									Style:    core.Style{Padding: core.Symmetric(0, 8), FlexShrink: core.NoShrink},
									Children: []core.Node{a.searchBar(cx)},
								},
								core.View{
									Style:    ui.FillRest,
									Children: []core.Node{a.flatClipList(cx)},
								},
							},
						},
					},
					SidebarFooter: []core.Node{
						core.View{
							Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
							Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexGrow: 1, Gap: 2},
							Children: []core.Node{
								core.Text{
									TestID: "clip-count",
									ContentFunc: func() string {
										n := len(a.clips.Get())
										if n == 1 {
											return locales.ClipCountOne(cx)
										}
										return locales.ClipCount(cx, strconv.Itoa(n))
									},
									Style:     ui.TypeCaption,
									StyleFunc: ui.Colored(colors.Muted),
								},
								a.footerSyncStatusNode(cx),
								ui.Spacer{},
								a.restoreSizeButton(cx),
								a.footerSyncButtonNode(cx),
								ui.IconButton{
									TestID:    "always-on-top-btn",
									Icon:      squareArrowUpEnter,
									Size:      26,
									IconSize:  14,
									LabelFunc: func() string { return locales.MenuAlwaysOnTop(cx) },
									Tooltip:   func() string { return locales.MenuAlwaysOnTop(cx) },
									Selected:  a.alwaysOnTop.Get,
									OnPress:   a.toggleAlwaysOnTop,
								},
								ui.Menu{
									TestID:       "more-menu-btn",
									Open:         a.menuOpen.Get,
									OnOpenChange: func(open bool, _ base.Reason) { a.menuOpen.Set(open) },
									Placement:    core.PlaceTop,
									Align:        core.AlignEnd,
									Trigger: ui.Button{
										Icon:    lucide.Ellipsis,
										Label:   locales.MoreActions(cx),
										Variant: ui.ButtonGhost,
										Size:    ui.SizeSmall,
									},
									Children: []core.Node{
										ui.MenuItem{
											TestID:   "menu-settings",
											TextFunc: func() string { return locales.MenuSettings(cx) },
											Icon:     lucide.Settings,
											OnSelect: func() {
												if a.onSettings != nil {
													a.onSettings()
													return
												}
												a.OpenSettings()
											},
										},
									},
								},
							},
						},
					},
					Header: []core.Node{
						core.Dynamic(func(cx *core.Scope) core.Node {
							c, ok := a.selectedClip()
							if !ok {
								return core.Text{ContentFunc: func() string { return locales.AppName(cx) }, Style: ui.TypeLabel}
							}
							metaText := formatRelativeTime(cx, c.UpdatedAt)
							if c.Source != "" {
								metaText += " · " + c.Source
							}
							kind := c.Kind
							return hstack(core.Style{Gap: 8},
								ui.Tooltip{
									TextFunc: func() string { return kindBadgeLabel(cx, kind) },
									Trigger: core.View{
										TestID:    "detail-kind-icon",
										Role:      core.RoleImage,
										LabelFunc: func() string { return kindBadgeLabel(cx, kind) },
										Style: core.Style{
											Width:          core.Pt(22),
											Height:         core.Pt(22),
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyCenter,
											CornerRadius:   6,
										},
										Children: []core.Node{
											core.Icon{
												SVG:       kindIcon(kind)(),
												Style:     core.Style{Width: core.Pt(15), Height: core.Pt(15)},
												StyleFunc: func() core.Style { return core.Style{Color: kindTint(cx, colors, kind)} },
											},
										},
									},
								},
								core.Text{
									TestID:    "detail-header-meta",
									Content:   metaText,
									MaxLines:  1,
									Style:     ui.TypeCaption,
									StyleFunc: ui.Colored(colors.Muted),
								},
							)
						}),
					},
					Content: []core.Node{
						a.detailPane(cx),
					},
				},
				a.accessibilityBanner(cx),
			),
			// Override SidebarShellInset's internal insetControls effect, which resets Hidden: false on mount/slide.
			core.Func(func(cx *core.Scope) core.Node {
				cx.Effect(func() {
					_ = desktop.TitleBar(cx)
					_ = a.sidebarOpen.Get()
					desktop.SetWindowControls(cx, desktop.WindowControls{Hidden: true})
				})
				cx.AfterFunc(0, func() {
					desktop.SetWindowControls(cx, desktop.WindowControls{Hidden: true})
				})
				return nil
			}),
			a.resizeHandlesNode(cx),
		},
	}
}

func (a *App) kindIconToolbar(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Scroll{
		TestID:        "kind-toolbar-scroll",
		Horizontal:    true,
		HideIndicator: true,
		EdgeEffects:   core.EdgeEffects{Left: core.EdgeEffectSoft, Right: core.EdgeEffectSoft},
		Style:         core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MaxWidth: core.Pt(240)},
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				kinds := a.visibleKinds()
				nodes := make([]core.Node, 0, len(kinds))
				for _, k := range kinds {
					kv := k
					ic := lucide.Layers
					if kv != "" {
						ic = kindIcon(kv)
					}
					var tint func() core.Color
					if kv == clip.KindAudio {
						tint = func() core.Color { return kindTint(cx, colors, kv) }
					}
					nodes = append(nodes, ui.IconButton{
						TestID:    kindFilterTestID(kv),
						Icon:      ic,
						Size:      26,
						IconSize:  14,
						Tint:      tint,
						LabelFunc: func() string { return kindFilterLabel(cx, kv) },
						Tooltip:   func() string { return kindFilterLabel(cx, kv) },
						Selected:  func() bool { return a.kind.Get() == kv },
						OnPress: func() {
							a.kind.Set(kv)
							a.refresh(false)
							a.blurSearchToPanel()
						},
					})
				}
				return core.View{
					TestID:  "kind-toolbar-row",
					Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
					Style: core.Style{
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyEnd,
						MinWidth:       core.Pct(100),
						Gap:            2,
						Padding:        core.Symmetric(0, 2),
					},
					Children: nodes,
				}
			}),
		},
	}
}

func (a *App) searchBar(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	focused := core.NewSignal(cx, false)

	return core.View{
		TestID: "search-bar",
		Style: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Gap:          8,
			Height:       core.Pt(34),
			Padding:      core.Symmetric(0, 10),
			CornerRadius: ui.RadiusControl,
			BorderCurve:  core.BorderCurveContinuous,
			BorderWidth:  1,
			FlexShrink:   core.NoShrink,
		},
		StyleFunc: func() core.Style {
			border := colors.FieldBorder()
			if focused.Get() && !a.isSearchIdle() {
				border = colors.Accent()
			}
			return core.Style{
				Background:  colors.Field(),
				BorderColor: border,
			}
		},
		Children: []core.Node{
			core.Icon{
				SVG:       lucide.Search(),
				Style:     core.Style{Width: core.Pt(15), Height: core.Pt(15), FlexShrink: core.NoShrink},
				StyleFunc: ui.Colored(colors.Muted),
			},
			ui.Field{
				TestID:              "search-input",
				Ref:                 &a.searchRef,
				AutoFocus:           true,
				Value:               a.query.Get,
				OnChange:            func(text string) { a.query.Set(text); a.refresh(false) },
				OnCompositionChange: func(c core.Composition) { a.composing.Set(c.Composing) },
				OnFocus:             func() { focused.Set(true) },
				OnBlur:              func() { focused.Set(false); a.composing.Set(false) },
				PlaceholderFunc:     func() string { return locales.SearchPlaceholder(cx) },
				Style: core.Style{
					FlexGrow:    1,
					MinWidth:    core.Pt(0),
					Height:      core.Pt(32),
					FontSize:    13.5,
					Padding:     core.All(0),
					Background:  core.Transparent,
					BorderWidth: core.Zero,
				},
				StyleFunc: func() core.Style {
					if a.isSearchIdle() {
						// Use non-zero RGB with alpha 0 because CaretColor == 0 falls back to SelectionColor.
						return core.Style{CaretColor: core.RGBA(0xffffff, 0)}
					}
					return core.Style{}
				},
			},
			core.Show{
				When: func() bool { return a.query.Get() != "" },
				Then: func(*core.Scope) core.Node {
					return ui.IconButton{
						TestID:    "search-clear",
						Icon:      lucide.X,
						Size:      20,
						LabelFunc: func() string { return locales.ClearSearch(cx) },
						OnPress: func() {
							a.composing.Set(false)
							a.query.Set("")
							a.refresh(false)
							a.searchRef.Focus()
						},
					}
				},
			},
		},
	}
}

func (a *App) flatClipList(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Scroll{
		TestID: "clip-list",
		Style:  ui.FillRest,
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				list := a.clips.Get()
				children := make([]core.Node, 0, len(list))
				if len(list) == 0 {
					note := locales.EmptyHistory(cx)
					if a.query.GetUntracked() != "" || a.kind.GetUntracked() != "" {
						note = locales.NoMatches(cx)
					}
					children = append(children, core.View{
						Style: core.Style{Padding: core.Symmetric(12, 8)},
						Children: []core.Node{
							core.Text{
								Content:   note,
								Style:     ui.TypeCaption,
								StyleFunc: ui.Colored(colors.Muted),
							},
						},
					})
				} else {
					for i, c := range list {
						id := c.ID
						kind := c.Kind
						preview := rowPreviewText(c)

						pinWrap := core.View{
							Style: core.Style{FlexShrink: core.NoShrink},
							StyleFunc: func() core.Style {
								if a.isPinned(id) {
									return core.Style{Opacity: core.Alpha(1)}
								}
								return core.Style{
									Opacity: core.Alpha(0),
									GroupStyle: &core.GroupStyle{
										Name:  "clip-row",
										Hover: &core.Style{Opacity: core.Alpha(1)},
									},
								}
							},
							Children: []core.Node{
								ui.IconButton{
									TestID:   fmt.Sprintf("pin-btn-%d", i),
									Icon:     lucide.Pin,
									Size:     22,
									IconSize: 12,
									LabelFunc: func() string {
										if a.isPinned(id) {
											return locales.Unpin(cx)
										}
										return locales.Pin(cx)
									},
									Selected: func() bool { return a.isPinned(id) },
									OnPress:  func() { a.togglePin(id) },
								},
							},
						}

						thumb := a.media.thumbnailNode(c, fmt.Sprintf("clip-thumb-%d", i), core.Pt(32), core.Pt(32), core.Cover)
						var leading core.Node = core.Icon{
							SVG:       kindIcon(kind)(),
							Style:     core.Style{Width: core.Pt(15), Height: core.Pt(15), FlexShrink: core.NoShrink},
							StyleFunc: func() core.Style { return core.Style{Color: kindTint(cx, colors, kind)} },
						}
						if c.Kind == clip.KindColor {
							if cv, ok := clip.ParseCSSColor(c.Text); ok {
								leading = colorSwatch(cx, cv, 16, fmt.Sprintf("clip-swatch-%d", i))
							}
						} else if c.Kind == clip.KindImage && thumb != nil {
							leading = thumb
						} else if c.Kind == clip.KindVideo && thumb != nil {
							videoPath := c.FilePath
							iconFallback := leading
							leading = core.Dynamic(func(_ *core.Scope) core.Node {
								if a.media.videoFrame(videoPath) != nil {
									return thumb
								}
								return iconFallback
							})
						}

						rowChildren := []core.Node{leading}
						if preview != "" {
							rowChildren = append(rowChildren, core.Text{
								Content:  preview,
								MaxLines: 2,
								Style: core.Style{
									FlexGrow:   1,
									MinWidth:   core.Pt(0),
									FontSize:   13,
									LineHeight: 18,
								},
							})
						} else {
							rowChildren = append(rowChildren, ui.Spacer{})
						}
						rowChildren = append(rowChildren, pinWrap)

						row := core.View{
							TestID:   fmt.Sprintf("clip-row-%d", i),
							Role:     core.RoleButton,
							Label:    preview,
							Selected: func() bool { return a.selectedID.Get() == id },
							Desktop:  core.DesktopViewProps{WindowDrag: core.WindowDragOff},
							OnPress: func(ev core.PressEvent) {
								a.selectedID.Set(id)
								a.blurSearchToPanel()
								if ev.Clicks >= 2 {
									a.pasteClip(id)
								}
							},
							Style: core.Style{
								Group:        "clip-row",
								Direction:    core.Row,
								AlignItems:   core.AlignCenter,
								Gap:          8,
								Padding:      core.Symmetric(7, 8),
								CornerRadius: ui.RadiusControl,
								BorderCurve:  core.BorderCurveContinuous,
							},
							StyleFunc: func() core.Style {
								bg := core.Transparent
								if a.selectedID.Get() == id {
									bg = ui.Alpha(colors.Text(), 0.1)
								}
								return core.Style{
									Background: bg,
									Hover:      &core.Style{Background: ui.Alpha(colors.Text(), 0.06)},
									Selected:   &core.Style{Background: ui.Alpha(colors.Text(), 0.1)},
								}
							},
							Children: rowChildren,
						}
						children = append(children, row)
					}
				}

				// Keep WindowDragOn across empty list background while leaving a 14pt right margin
				// so NSGo's 12pt scrollbar grab strip hits core.Scroll directly instead of HTCAPTION.
				return core.View{
					TestID:  "clip-list-content",
					Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
					Style: core.Style{
						MinHeight: core.Pct(100),
						Margin:    core.Edges{Right: 14},
						Padding:   core.Edges{Right: 0, Bottom: 12, Left: 10},
						Gap:       2,
					},
					Children: children,
				}
			}),
		},
	}
}

func (a *App) detailPane(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Dynamic(func(cx *core.Scope) core.Node {
		c, ok := a.selectedClip()
		if !ok {
			emptyText := locales.EmptyHistory(cx)
			if a.query.GetUntracked() != "" || a.kind.GetUntracked() != "" {
				emptyText = locales.NoMatches(cx)
			}
			return core.View{
				Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
				Style:   core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
				Children: []core.Node{
					core.Text{Content: emptyText, Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)},
				},
			}
		}

		var bodyNode core.Node
		switch c.Kind {
		case clip.KindLink:
			href := c.URL
			if href == "" {
				href = c.Text
			}
			bodyNode = hstack(core.Style{Gap: 6, AlignItems: core.AlignStart},
				core.View{
					Selectable: true,
					Desktop:    core.DesktopViewProps{WindowDrag: core.WindowDragOff},
					Style:      core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
					Children: []core.Node{
						core.Text{
							TestID:     "detail-link-text",
							Content:    href,
							Selectable: core.SelectableOn,
							Style:      ui.TypeBody,
							StyleFunc:  func() core.Style { return core.Style{Color: colors.Accent()} },
						},
					},
				},
				ui.IconButton{
					TestID:    "detail-link",
					Icon:      lucide.ExternalLink,
					LabelFunc: func() string { return locales.PreviewOpenLink(cx) },
					Tooltip:   func() string { return locales.PreviewOpenLink(cx) },
					Variant:   ui.IconButtonGhost,
					Size:      24,
					IconSize:  13,
					OnPress:   func() { cx.OpenURL(href, nil) },
				},
			)
		case clip.KindColor:
			bodyNode = a.colorDetailNode(cx, c)
		case clip.KindText:
			bodyNode = core.View{
				Selectable: true,
				Desktop:    core.DesktopViewProps{WindowDrag: core.WindowDragOff},
				Children: []core.Node{
					core.Text{
						TestID:     "detail-body-text",
						Content:    c.Text,
						Selectable: core.SelectableOn,
						Style:      ui.TypeBody,
					},
				},
			}
		default:
			mediaChildren := make([]core.Node, 0, 4)
			var previewTrigger core.Node
			switch c.Kind {
			case clip.KindImage:
				if thumb := a.media.thumbnailNode(c, "detail-media", core.Pct(100), core.Pt(240), core.Contain); thumb != nil {
					previewTrigger = thumb
				}
			case clip.KindVideo:
				if c.FilePath != "" && a.media != nil {
					videoPath := c.FilePath
					videoClip := c
					previewTrigger = core.Dynamic(func(cx *core.Scope) core.Node {
						if frame := a.media.videoFrame(videoPath); frame != nil {
							return core.Image{
								TestID:     "detail-media",
								Source:     core.ImageSource{Pixels: frame, Frozen: true},
								ResizeMode: core.Contain,
								Style: core.Style{
									Width:        core.Pct(100),
									Height:       core.Pt(240),
									CornerRadius: 6,
									FlexShrink:   core.NoShrink,
								},
							}
						}
						return detailMediaPlaceholder(cx, colors, videoClip)
					})
				} else {
					previewTrigger = detailMediaPlaceholder(cx, colors, c)
				}
			case clip.KindAudio:
				previewTrigger = detailMediaPlaceholder(cx, colors, c)
			}
			if previewTrigger != nil {
				mediaChildren = append(mediaChildren, core.View{
					TestID:  "detail-media-open-preview",
					Role:    core.RoleButton,
					Desktop: mergeDragProps(core.DesktopViewProps{WindowDrag: core.WindowDragOff}, a.media.dragFilesProps(c)),
					Style:   core.Style{Cursor: core.CursorPointer, CornerRadius: 8, Overflow: core.Hidden},
					OnPress: func(core.PressEvent) { a.openPreviewPanel() },
					Children: []core.Node{previewTrigger},
				})
			}
			label := c.FileName
			if label == "" {
				label = c.FilePath
			}
			if label == "" && c.Kind != clip.KindImage {
				label = string(c.Kind)
			}
			if label != "" {
				mediaChildren = append(mediaChildren, core.View{
					Selectable: true,
					Desktop:    mergeDragProps(core.DesktopViewProps{WindowDrag: core.WindowDragOff}, a.media.dragFilesProps(c)),
					Style:      core.Style{Padding: core.All(12), CornerRadius: 8, BorderCurve: core.BorderCurveContinuous},
					StyleFunc:  ui.Filled(colors.Inset),
					Children: []core.Node{
						core.Text{Content: label, Selectable: core.SelectableOn, Style: ui.TypeCode},
					},
				})
			}
			if openBtn := previewOpenActionNode(cx, c); openBtn != nil {
				mediaChildren = append(mediaChildren, core.View{
					Style:    core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignCenter},
					Children: []core.Node{openBtn},
				})
			}
			if upload := a.uploadSourceFileNode(cx, c); upload != nil {
				mediaChildren = append(mediaChildren, upload)
			}
			bodyNode = vstack(core.Style{Gap: 10}, mediaChildren...)
		}

		ocrNode := a.ocrCardNode(cx, c, ocrCardIDs{
			card:        "detail-ocr",
			text:        "detail-ocr-text",
			status:      "detail-ocr-status",
			copyBtn:     "copy-ocr-btn",
			rerecognize: "rerecognize-ocr-btn",
			maxHeight:   core.Pt(180),
		})

		metaRows := []core.Node{
			metaRow(cx, locales.MetaKind(cx), kindBadgeLabel(cx, c.Kind), true),
		}
		if c.Source != "" {
			metaRows = append(metaRows, metaRow(cx, locales.MetaSource(cx), c.Source, false))
		}
		metaRows = append(metaRows, metaRow(cx, locales.MetaTime(cx), formatRelativeTime(cx, c.UpdatedAt), false))
		metaSection := vstack(core.Style{Padding: core.Edges{Top: 4}}, metaRows...)
		if c.Kind == clip.KindImage || isFileLikeKind(c.Kind) {
			metaSection = vstack(core.Style{Gap: 8, Padding: core.Edges{Top: 4}},
				metaSection,
				a.previewMetaCard(cx, c),
			)
		}

		footer := core.View{
			Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
			Style: core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Padding:        core.Symmetric(10, 14),
				Borders:        core.Edges{Top: 1},
				FlexShrink:     core.NoShrink,
			},
			StyleFunc: func() core.Style { return core.Style{BorderColor: colors.Line()} },
			Children: []core.Node{
				ui.Tooltip{
					TextFunc: func() string { return locales.Delete(cx) },
					Trigger: base.Button{
						TestID:    "delete-btn",
						LabelFunc: func() string { return locales.Delete(cx) },
						OnPress:   func(core.PressEvent) { a.deleteClip(c.ID) },
						Desktop:   core.DesktopViewProps{WindowDrag: core.WindowDragOff},
						Style: core.Style{
							Width:          core.Pt(28),
							Height:         core.Pt(28),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							CornerRadius:   8,
							Background:     core.Transparent,
						},
						StyleFunc: func() core.Style {
							return core.Style{
								Color: colors.Muted(),
								Hover: &core.Style{
									Background: colors.Down().Faded(0.14),
									Color:      colors.Down(),
								},
								Active: &core.Style{
									Background: colors.Down().Faded(0.22),
									Color:      colors.Down(),
								},
								FocusVisible: ui.FocusRing(cx, -2),
							}
						},
						Children: []core.Node{
							core.Icon{
								SVG:   lucide.Trash(),
								Style: core.Style{Width: core.Pt(15), Height: core.Pt(15)},
							},
						},
					},
				},
				hstack(core.Style{Gap: 8},
					shortcutActionButton(cx, "copy-btn", lucide.Copy, locales.Copy, false, true, a.copySelected),
					shortcutActionButton(cx, "paste-btn", lucide.ClipboardPaste, locales.Paste, true, false, a.pasteSelected),
				),
			},
		}

		return vstack(core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
			core.Scroll{
				TestID: "detail-scroll",
				Style:  ui.FillRest,
				Children: []core.Node{
					// Keep WindowDragOn across empty detail background while leaving a 14pt right margin
					// so NSGo's 12pt scrollbar grab strip hits core.Scroll directly instead of HTCAPTION.
					core.View{
						TestID:  "detail-scroll-content",
						Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
						Style: core.Style{
							MinHeight: core.Pct(100),
							Margin:    core.Edges{Right: 14},
							Padding:   core.Edges{Top: 16, Right: 2, Bottom: 16, Left: 16},
							Gap:       14,
						},
						Children: []core.Node{
							bodyNode,
							ocrNode,
							metaSection,
						},
					},
				},
			},
			footer,
		)
	})
}

func mergeDragProps(baseProps, dragProps core.DesktopViewProps) core.DesktopViewProps {
	if dragProps.DragFiles != nil {
		baseProps.DragFiles = dragProps.DragFiles
		baseProps.OnDragFilesEnd = dragProps.OnDragFilesEnd
	}
	return baseProps
}

func shortcutKeycap(cx *core.Scope, primary bool, icons ...func() *core.SVG) core.Node {
	colors := ui.ColorsOf(cx)
	kids := make([]core.Node, 0, len(icons))
	for _, iconFn := range icons {
		kids = append(kids, core.Icon{
			SVG:   iconFn(),
			Style: core.Style{Width: core.Pt(14), Height: core.Pt(14)},
		})
	}
	return core.View{
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        2,
		},
		StyleFunc: func() core.Style {
			if primary {
				return core.Style{
					Color: colors.OnAccent().Faded(0.85),
				}
			}
			return core.Style{
				Color: colors.Muted(),
			}
		},
		Children: kids,
	}
}

func shortcutActionButton(
	cx *core.Scope,
	testID string,
	icon func() *core.SVG,
	labelFn func(*core.Scope) string,
	primary bool,
	withShift bool,
	onPress func(),
) core.Node {
	colors := ui.ColorsOf(cx)
	capIcons := []func() *core.SVG{lucide.CornerDownLeft}
	if withShift {
		capIcons = []func() *core.SVG{lucide.ArrowBigUp, lucide.CornerDownLeft}
	}
	return base.Button{
		TestID:    testID,
		LabelFunc: func() string { return labelFn(cx) },
		Desktop:   core.DesktopViewProps{WindowDrag: core.WindowDragOff},
		OnPress:   func(core.PressEvent) { onPress() },
		Style: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Gap:          6,
			Height:       core.Pt(28),
			Padding:      core.Symmetric(0, 10),
			CornerRadius: ui.RadiusControl,
			BorderCurve:  core.BorderCurveContinuous,
			BorderWidth:  1,
		},
		StyleFunc: func() core.Style {
			if primary {
				return core.Style{
					Background:   colors.Accent(),
					BorderColor:  colors.Accent(),
					Color:        colors.OnAccent(),
					Hover:        &core.Style{Background: colors.Accent().Faded(0.88)},
					Active:       &core.Style{Background: colors.Accent().Faded(0.78)},
					FocusVisible: ui.FocusRing(cx, 0),
				}
			}
			return core.Style{
				Background:   core.Transparent,
				BorderColor:  colors.Line(),
				Color:        colors.Text(),
				Hover:        &core.Style{Background: colors.Text().Faded(0.06)},
				Active:       &core.Style{Background: colors.Text().Faded(0.1)},
				FocusVisible: ui.FocusRing(cx, 0),
			}
		},
		Children: []core.Node{
			core.Icon{
				SVG:   icon(),
				Style: core.Style{Width: core.Pt(14), Height: core.Pt(14)},
			},
			core.Text{
				ContentFunc: func() string { return labelFn(cx) },
				Style:       core.Style{FontSize: 12.5, FontWeight: ui.Medium},
			},
			shortcutKeycap(cx, primary, capIcons...),
		},
	}
}

func metaRow(cx *core.Scope, key, val string, first bool) core.Node {
	colors := ui.ColorsOf(cx)
	borders := core.Edges{Top: 1}
	if first {
		borders = core.Edges{}
	}
	return core.View{
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Padding:        core.Symmetric(6, 0),
			Borders:        borders,
		},
		StyleFunc: func() core.Style { return core.Style{BorderColor: colors.Line()} },
		Children: []core.Node{
			core.Text{Content: key, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
			core.Text{Content: val, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Text)},
		},
	}
}

func rowPreviewText(c clip.Clip) string {
	var txt string
	switch c.Kind {
	case clip.KindLink:
		txt = c.URL
		if txt == "" {
			txt = c.Text
		}
	case clip.KindImage:
		txt = clip.NormalizeOCRText(c.OCRText)
		if txt == "" {
			return ""
		}
	case clip.KindVideo, clip.KindAudio, clip.KindFile:
		txt = c.FileName
		if txt == "" {
			txt = c.FilePath
		}
	default:
		txt = c.Text
	}
	if txt == "" {
		txt = string(c.Kind)
	}
	return strings.Join(strings.Fields(txt), " ")
}

func kindFilterTestID(k clip.Kind) string {
	if k == "" {
		return "filter-all"
	}
	return "filter-" + string(k)
}

func kindFilterLabel(cx *core.Scope, k clip.Kind) string {
	switch k {
	case clip.KindText:
		return locales.FilterText(cx)
	case clip.KindLink:
		return locales.FilterLink(cx)
	case clip.KindColor:
		return locales.FilterColor(cx)
	case clip.KindImage:
		return locales.FilterImage(cx)
	case clip.KindVideo:
		return locales.FilterVideo(cx)
	case clip.KindAudio:
		return locales.FilterAudio(cx)
	case clip.KindFile:
		return locales.FilterFile(cx)
	default:
		return locales.FilterAll(cx)
	}
}
func kindBadgeLabel(cx *core.Scope, k clip.Kind) string {
	switch k {
	case clip.KindText:
		return locales.KindTextBadge(cx)
	case clip.KindLink:
		return locales.KindLinkBadge(cx)
	case clip.KindColor:
		return locales.KindColorBadge(cx)
	case clip.KindImage:
		return locales.KindImageBadge(cx)
	case clip.KindVideo:
		return locales.KindVideoBadge(cx)
	case clip.KindAudio:
		return locales.KindAudioBadge(cx)
	case clip.KindFile:
		return locales.KindFileBadge(cx)
	default:
		return string(k)
	}
}

func kindIcon(k clip.Kind) func() *core.SVG {
	switch k {
	case clip.KindLink:
		return lucide.Link
	case clip.KindColor:
		return lucide.Palette
	case clip.KindImage:
		return lucide.Image
	case clip.KindVideo:
		return lucide.Film
	case clip.KindAudio:
		return lucide.AudioLines
	case clip.KindFile:
		return lucide.File
	default:
		return lucide.FileText
	}
}

func kindTint(cx *core.Scope, colors ui.Colors, k clip.Kind) core.Color {
	switch k {
	case clip.KindLink:
		return colors.Accent()
	case clip.KindColor:
		// Distinct rose/magenta categorical hue differentiates Color clips from Link (Accent).
		if cx.Dark() {
			return core.RGB(0xf472b6)
		}
		return core.RGB(0xdb2777)
	case clip.KindImage:
		return colors.Up()
	case clip.KindVideo:
		return colors.Warn()
	case clip.KindAudio:
		// Distinct purple categorical hue differentiates Audio clips from Video (Warn) and Image (Up).
		if cx.Dark() {
			return core.RGB(0xc084fc)
		}
		return core.RGB(0x9333ea)
	default:
		return colors.Muted()
	}
}

func formatRelativeTime(cx *core.Scope, t time.Time) string {
	if t.IsZero() {
		return locales.TimeJustNow(cx)
	}
	d := cx.WallTime().Sub(t)
	if d < time.Minute {
		return locales.TimeJustNow(cx)
	}
	if d < time.Hour {
		return locales.TimeMinutesAgo(cx, strconv.Itoa(int(d/time.Minute)))
	}
	if d < 24*time.Hour {
		return locales.TimeHoursAgo(cx, strconv.Itoa(int(d/time.Hour)))
	}
	return locales.TimeDaysAgo(cx, strconv.Itoa(int(d/(24*time.Hour))))
}

func detailMediaPlaceholder(cx *core.Scope, colors ui.Colors, c clip.Clip) core.Node {
	label := c.FileName
	if label == "" {
		label = kindBadgeLabel(cx, c.Kind)
	}
	return core.View{
		TestID: "detail-media",
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Gap:            10,
			Width:          core.Pct(100),
			Height:         core.Pt(110),
			CornerRadius:   8,
			BorderCurve:    core.BorderCurveContinuous,
			Padding:        core.All(16),
		},
		StyleFunc: ui.Filled(colors.Inset),
		Children: []core.Node{
			core.Icon{
				SVG:       kindIcon(c.Kind)(),
				Style:     core.Style{Width: core.Pt(24), Height: core.Pt(24), FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style { return core.Style{Color: kindTint(cx, colors, c.Kind)} },
			},
			core.Text{
				Content:   label,
				MaxLines:  1,
				Style:     ui.TypeBody,
				StyleFunc: ui.Colored(colors.Text),
			},
		},
	}
}

func formatFileMeta(c clip.Clip) string {
	if c.FileName == "" && c.FileSize <= 0 {
		return ""
	}
	var parts []string
	if c.FileName != "" {
		parts = append(parts, c.FileName)
	}
	if sizeStr := formatFileSize(c.FileSize); sizeStr != "" {
		parts = append(parts, sizeStr)
	}
	return strings.Join(parts, " · ")
}
