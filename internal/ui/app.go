// Package ui implements GoPaste's NSGo desktop shell: tray icon, V3
// SidebarShellInset floating main panel, dynamic Clip Kind filter toolbar,
// keyboard navigation, pin/delete/clear management, and built-in Preview Panel.
package ui

import (
	"context"
	_ "embed"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"gopaste/internal/domain/clip"
	"gopaste/internal/locales"
)

//go:embed tray_icon.png
var trayIconPNG []byte

// AppOption configures an App during construction.
type AppOption func(*App)

// WithClipboard attaches the ScopeClipboard used to suppress self-write echoes.
func WithClipboard(cb *ScopeClipboard) AppOption {
	return func(a *App) {
		a.clipboard = cb
	}
}

// WithClipboardReader attaches an optional OS-specific synchronous System
// Clipboard reader used by the background watcher to avoid OpenClipboard
// contention and handle multi-format image payloads reliably.
func WithClipboardReader(r clip.ClipboardReader) AppOption {
	return func(a *App) {
		a.clipReader = r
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

// WithSourceNameResolver registers an OS-specific hook that refines generic
// frontmost app display names (such as "Electron" on Windows) using sourceID.
func WithSourceNameResolver(fn func(sourceID, fallback string) string) AppOption {
	return func(a *App) {
		a.sourceNameFn = fn
	}
}

// WithReservedShortcutGrabber attaches the OS adapter that intercepts reserved
// shortcuts (Win+V on Windows) which RegisterHotKey cannot claim.
func WithReservedShortcutGrabber(g clip.ReservedShortcutGrabber) AppOption {
	return func(a *App) {
		a.reservedShortcut = g
	}
}

// WithCaretLocator attaches the OS adapter used to locate the active text input
// caret when ShowAtCaret is enabled.
func WithCaretLocator(l clip.CaretLocator) AppOption {
	return func(a *App) {
		a.caretLocator = l
	}
}

// WithCursorPointFunc overrides desktop.CursorPoint (used by headless tests).
func WithCursorPointFunc(fn func(cx *core.Scope, done func(core.Point, bool))) AppOption {
	return func(a *App) {
		a.cursorPointFn = fn
	}
}

// WithDragExportDir overrides the directory where Text, Link, and Color Clips
// materialize temporary files for external drag-out (defaults to
// filepath.Join(os.TempDir(), "gopaste-drag-export")).
func WithDragExportDir(dir string) AppOption {
	return func(a *App) {
		a.dragExportDir = dir
	}
}

// WithDataDir sets the clip data directory displayed in the Settings Data section.
func WithDataDir(dir string) AppOption {
	return func(a *App) {
		a.dataDir = dir
	}
}

// WithOpenDirFunc overrides opening a directory from Settings (used by headless tests).
func WithOpenDirFunc(fn func(cx *core.Scope, path string)) AppOption {
	return func(a *App) {
		a.openDirFn = fn
	}
}

// App holds GoPaste's UI state and desktop surfaces.
type App struct {
	svc                   *clip.Service
	persistentSvc         *clip.Service
	incognitoSvc          *clip.Service
	incognitoStore        clip.Store
	incognitoStoreFactory func() clip.Store
	fileAccess            clip.FileAccess
	appInfo               core.AppInfo
	clipboard             *ScopeClipboard
	clipReader            clip.ClipboardReader
	paster                clip.Paster
	focusRestorer         clip.FocusRestorer
	caretLocator          clip.CaretLocator
	cursorPointFn         func(cx *core.Scope, done func(core.Point, bool))
	ocrAdapter            clip.OCR
	appIconAdapter        clip.AppIcon
	fileIconAdapter       clip.FileIcon
	sourceNameFn          func(sourceID, fallback string) string
	watcher               *clipboardWatcher
	settingsStore         clip.SettingsStore
	settingsWriter        *settingsWriter
	settingsSections      []SettingsSection
	launchAtLoginFn       func(cx *core.Scope, on bool)
	settings              *settingsState
	syncer                clip.SyncClient
	secrets               clip.Secrets
	syncSched             syncSchedule
	sync                  *syncController
	media                 *mediaThumbs
	dataDir               string
	dragExportDir         string
	openDirFn             func(cx *core.Scope, path string)
	appIcons              *appIcons
	fileIcons             *fileIcons
	ocr                   *ocrState
	preview               *previewState
	quickLookFn           func(cx *core.Scope, path string) bool
	reservedShortcut      clip.ReservedShortcutGrabber
	onSync                func()
	onSettings            func()

	root                     *core.Scope
	allClips                 *core.Signal[[]clip.Clip]
	clips                    *core.Signal[[]clip.Clip]
	query                    *core.Signal[string]
	composing                *core.Signal[bool]
	searchFocused            *core.Signal[bool]
	minimalMode              *core.Signal[bool]
	minimalSearchFocused     *core.Signal[bool]
	minimalMenuOpen          *core.Signal[bool]
	minimalCtxClipID         *core.Signal[string]
	kind                     *core.Signal[clip.Kind]
	selectedID               *core.Signal[string]
	sidebarOpen              *core.Signal[bool]
	sidebarWidth             *core.Signal[core.Points]
	alwaysOnTop              *core.Signal[bool]
	applyingKeepFocus        *core.Signal[bool]
	menuOpen                 *core.Signal[bool]
	clearConfirmOpen         *core.Signal[bool]
	incognito                *core.Signal[bool]
	incognitoExitConfirmOpen *core.Signal[bool]
	previewOpen              *core.Signal[bool]
	accessibilityDenied      *core.Signal[bool]
	notificationPerm         *core.Signal[core.NotificationPermission]

	searchRef                 core.Ref
	minimalSearchRef          core.Ref
	minimalListScrollRef      core.Ref
	minimalListRef            core.Ref
	clipListScrollRef         core.Ref
	clipListRef               core.Ref
	kindTabRefs               map[clip.Kind]*core.Ref
	applyingPaste             bool
	applyPasteSeq             uint64
	switchingMode             bool
	switchModeStop            func() bool
	panelWidth                *core.Signal[float32]
	panelHeight               *core.Signal[float32]
	panelMoved                *core.Signal[bool]
	panelDefaultPos           optionalPoint
	panelLastPos              optionalPoint
	panelAnchorPos            optionalPoint
	panelTrayPos              optionalPoint
	panelCaretPos             optionalPoint
	panelCaretActive          *core.Signal[bool]
	panelFrameFn              func(*core.Scope) core.WindowFrame
	panelFramedByApp          bool
	panelRestoring            bool
	stopPanelRestore          func() bool
	stopFocusCapture          func() bool
	minimalProgrammaticScroll bool
	minimalLastScrollY        float64
	minimalHasScrollY         bool
	pendingScrollToTop        bool
	pendingRevealSelected     bool
	stopMinimalScrollGuard    func() bool
	panelBlurHiddenAt         int64

	mainPanel    *desktop.Window
	minimalPanel *desktop.Window
	previewPanel *desktop.Window
	tray         *desktop.Tray
	hotKey       *desktop.HotKey
}

// NewApp constructs the UI shell bound to svc.
func NewApp(svc *clip.Service, opts ...AppOption) *App {
	a := &App{svc: svc, persistentSvc: svc, appInfo: core.App()}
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
	a.searchFocused = core.NewSignal(cx, false)
	a.minimalMode = core.NewSignal(cx, false)
	a.minimalSearchFocused = core.NewSignal(cx, false)
	a.minimalMenuOpen = core.NewSignal(cx, false)
	a.minimalCtxClipID = core.NewSignal(cx, "")
	a.kind = core.NewSignal[clip.Kind](cx, "")
	a.selectedID = core.NewSignal(cx, "")
	a.sidebarOpen = core.NewSignal(cx, true)
	a.sidebarWidth = core.NewSignal[core.Points](cx, core.Points(DefaultSidebarWidth))
	a.menuOpen = core.NewSignal(cx, false)
	a.clearConfirmOpen = core.NewSignal(cx, false)
	a.incognito = core.NewSignal(cx, false)
	a.incognitoExitConfirmOpen = core.NewSignal(cx, false)
	a.previewOpen = core.NewSignal(cx, false)
	a.alwaysOnTop = core.NewSignal(cx, false)
	a.applyingKeepFocus = core.NewSignal(cx, false)
	a.accessibilityDenied = core.NewSignal(cx, false)
	a.kindTabRefs = make(map[clip.Kind]*core.Ref)
	a.media = newMediaThumbs(cx, a.dragExportDir)
	a.media.clearDragExports()
	a.appIcons = newAppIcons(cx, a.appIconAdapter)
	a.fileIcons = newFileIcons(cx, a.fileIconAdapter)
	a.ocr = newOCRState(a, cx)
	a.preview = newPreviewState(cx, a.quickLookFn)

	desktop.SetShutdownMode(cx, desktop.ShutdownOnExplicit)

	a.settingsWriter = newSettingsWriter(a.settingsStore)
	cx.Cleanup(func() {
		a.endSwitchingMode()
		a.settingsWriter.flush()
		if a.incognitoStore != nil {
			_ = a.incognitoStore.Close()
			a.incognitoStore = nil
		}
		a.incognitoSvc = nil
	})
	prefs, settingsFound := a.loadInitialSettings(cx)
	a.minimalMode.Set(prefs.MinimalMode)
	initW, initH := float32(DefaultMainPanelWidth), float32(DefaultMainPanelHeight)
	a.initPanelSize(cx, initW, initH)
	a.initSettingsWithPrefs(cx, prefs, settingsFound)
	a.initNotifications(cx)
	a.initSync(cx)

	panelOpts := desktop.PanelOptions{
		Width:      core.Points(initW),
		Height:     core.Points(initH),
		HideOnBlur: false,
		Material:   core.WindowMaterialPopover,
		Key:        "gopaste-main",
		// NSGo 0.8 ignores WindowDrag on non-floating SurfacePanel windows.
		Floating: true,
	}
	// Do not pass panelOpts.Frame here: on Windows 11, NSGo skips placePanel()
	// (and its SetWindowPos call) whenever panelFramed is true, leaving WS_POPUP
	// Acrylic stuck on its opaque #545454 fallback. showMainPanelWithFrame restores
	// the saved position via ShowAt instead.
	a.mainPanel = desktop.OpenPanel(cx, panelOpts, nil)
	if a.mainPanel != nil {
		a.mainPanel.Mount(a.mainPanelView)
	}
	configureMainPanelWindow(a.mainPanel)
	if prefs.MinimalMode {
		a.ensureMinimalPanel()
	}

	a.previewPanel = desktop.OpenWindow(cx, desktop.WindowOptions{
		Title:    locales.PreviewTitle(cx),
		Width:    core.Points(DefaultPreviewWidth),
		Height:   core.Points(DefaultPreviewHeight),
		Hidden:   true,
		Material: core.WindowMaterialPopover,
		TitleBar: core.TitleBarHidden,
		Key:      "gopaste-preview",
		Constraints: core.WindowConstraints{
			MinWidth:  core.Points(MinPreviewWidth),
			MinHeight: core.Points(MinPreviewHeight),
		},
	}, a.previewPanelView)
	if a.previewPanel != nil {
		a.previewPanel.OnClosing(a.root, func(c *desktop.WindowClosing) {
			c.Cancel()
			a.closePreviewPanel()
		})
	}

	a.tray = desktop.NewTray(cx, desktop.TrayOptions{
		Icon:     trayIconPNG,
		Template: false,
		Tooltip:  locales.TrayTooltip(cx),
		OnClick:  a.toggleMainPanelFromTray,
		Menu:     func() []desktop.MenuItem { return a.trayMenu(cx) },
	})

	a.watcher = newClipboardWatcher(cx, clipboardPollInterval, a.handleCaptured)
	a.watcher.reader = a.clipReader
	a.watcher.resolveSource = a.resolveSourceName
	if a.clipboard != nil {
		a.clipboard.setOnSelfWrite(a.watcher.markSelfWrite)
	}

	a.refresh(true)
	a.watcher.start()
	a.registerAutomationTools(cx)
}

func (a *App) isMinimalMode() bool {
	return a != nil && a.minimalMode != nil && a.minimalMode.GetUntracked()
}

func (a *App) ensureMinimalPanel() *desktop.Window {
	if a == nil || a.root == nil {
		return nil
	}
	if a.minimalPanel != nil && !a.minimalPanel.Closed() {
		return a.minimalPanel
	}
	a.minimalPanel = desktop.OpenPanel(a.root, desktop.PanelOptions{
		Width:       core.Points(MinimalPanelWindowWidth),
		Height:      core.Points(MinimalPanelWindowHeight),
		Transparent: true,
		Floating:    true,
		HideOnBlur:  false,
		Key:         "gopaste-minimal",
	}, nil)
	if a.minimalPanel != nil {
		a.minimalPanel.Mount(a.minimalPanelView)
	}
	return a.minimalPanel
}

func (a *App) activeMainPanel() *desktop.Window {
	if a.isMinimalMode() {
		if win := a.ensureMinimalPanel(); win != nil {
			return win
		}
	}
	return a.mainPanel
}

func (a *App) activeSearchRef() *core.Ref {
	if a.isMinimalMode() {
		return &a.minimalSearchRef
	}
	return &a.searchRef
}

func (a *App) anyMainPanelVisible() bool {
	if a.root == nil {
		return false
	}
	if a.mainPanel != nil && core.Untracked(a.root, a.mainPanel.Visible) {
		return true
	}
	if a.minimalPanel != nil && core.Untracked(a.root, a.minimalPanel.Visible) {
		return true
	}
	return false
}

const modeSwitchBlurGuardDuration = 400 * time.Millisecond

func (a *App) beginSwitchingMode() {
	if a == nil {
		return
	}
	a.switchingMode = true
	if a.switchModeStop != nil {
		a.switchModeStop()
		a.switchModeStop = nil
	}
	if a.root != nil && !a.root.Disposed() {
		a.switchModeStop = a.root.AfterFunc(modeSwitchBlurGuardDuration, func() {
			if a.root == nil || a.root.Disposed() {
				return
			}
			a.switchingMode = false
			a.switchModeStop = nil
		})
	}
}

func (a *App) endSwitchingMode() {
	if a == nil {
		return
	}
	a.switchingMode = false
	if a.switchModeStop != nil {
		a.switchModeStop()
		a.switchModeStop = nil
	}
}

func (a *App) setMinimalMode(on bool) {
	if a == nil || a.settings == nil || a.minimalMode == nil {
		return
	}
	st := a.settings
	cur := st.prefs.GetUntracked()
	if cur.MinimalMode == on && a.minimalMode.GetUntracked() == on {
		return
	}
	prevWin := a.activeMainPanel()
	wasVisible := prevWin != nil && a.root != nil && core.Untracked(a.root, prevWin.Visible)

	cur.MinimalMode = on
	if err := a.persistSettings(cur); err != nil {
		st.retError.Set(err.Error())
		return
	}

	a.menuOpen.Set(false)
	a.minimalMenuOpen.Set(false)
	a.clearConfirmOpen.Set(false)
	a.closePreviewPanelNoFocus()
	a.pendingRevealSelected = true
	st.prefs.Set(cur)
	a.minimalMode.Set(on)
	if wasVisible {
		a.beginSwitchingMode()
	}
	if on {
		a.ensureMinimalPanel()
	}
	if wasVisible {
		if prevWin != nil {
			prevWin.Hide()
		}
		a.showMainPanelWithFrame(func() {
			nextWin := a.activeMainPanel()
			if nextWin == nil {
				return
			}
			if nextWin != a.mainPanel || !isWin32Window(nextWin) {
				nextWin.Focus()
			}
			a.blurSearchToPanel()
		})
	}
}

func (a *App) toggleMainPanel() {
	win := a.activeMainPanel()
	if win == nil {
		return
	}
	if win.Visible() {
		a.hidePanels()
		return
	}
	a.showMainPanel()
}

func (a *App) toggleMainPanelFromTray() {
	win := a.activeMainPanel()
	if win == nil {
		return
	}
	if win.Visible() {
		a.panelBlurHiddenAt = 0
		a.hidePanels()
		return
	}
	// Clicking the taskbar tray icon while open can blur-hide the panel just
	// before OnClick fires; treat that pair as closing instead of reopening.
	if a.panelBlurHiddenAt > 0 && a.root != nil {
		now := a.root.WallTime().UnixMilli()
		elapsed := now - a.panelBlurHiddenAt
		a.panelBlurHiddenAt = 0
		if elapsed >= 0 && elapsed < 350 {
			return
		}
	}
	a.showMainPanelAtBottomRight()
}

func (a *App) showAtCaretEnabled() bool {
	return a.settings != nil && a.settings.prefs.GetUntracked().ShowAtCaret
}

func (a *App) queryCursorPoint(cx *core.Scope, done func(core.Point, bool)) {
	if a.cursorPointFn != nil {
		a.cursorPointFn(cx, done)
		return
	}
	desktop.CursorPoint(cx, done)
}

func (a *App) showMainPanel() {
	win := a.activeMainPanel()
	if win == nil {
		return
	}
	if a.focusRestorer != nil {
		a.focusRestorer.Capture()
	}
	afterShow := func() {
		curWin := a.activeMainPanel()
		if curWin == nil {
			return
		}
		// On Windows, NSGo's WindowShow already calls orderFront() /
		// SetForegroundWindow; a redundant Focus() triggers a second
		// placePanel() pass (2px GetClientRect shrink + visible jitter).
		if curWin != a.mainPanel || !isWin32Window(curWin) {
			curWin.Focus()
		}
		// Leave no control focused so Space opens Preview Panel and the first
		// typed key can be handed to the active search input by FocusOnTyping
		// before the input method sees it (Chinese IME composes from the first key).
		a.blurSearchToPanel()
	}
	if a.showAtCaretEnabled() {
		if a.caretLocator != nil {
			if caret, ok := a.caretLocator.CaretBounds(context.Background()); ok {
				a.showMainPanelAtCaret(caret, afterShow)
				return
			}
		}
		if a.root != nil {
			a.queryCursorPoint(a.root, func(pt core.Point, available bool) {
				if a.activeMainPanel() == nil || a.root == nil || a.root.Disposed() {
					return
				}
				if available {
					a.showMainPanelAtCaret(clip.CaretRect{
						X:      float64(pt.X),
						Y:      float64(pt.Y),
						Width:  0,
						Height: 0,
					}, afterShow)
					return
				}
				a.showMainPanelWithFrame(afterShow)
			})
			return
		}
	}
	a.showMainPanelWithFrame(afterShow)
}

func (a *App) hidePanels() {
	a.endSwitchingMode()
	a.endApplyingPaste()
	a.cancelPendingFocusCapture()
	a.closePreviewPanelNoFocus()
	a.composing.Set(false)
	a.menuOpen.Set(false)
	if a.minimalMenuOpen != nil {
		a.minimalMenuOpen.Set(false)
	}
	if a.minimalCtxClipID != nil {
		a.minimalCtxClipID.Set("")
	}
	a.clearConfirmOpen.Set(false)
	if a.mainPanel != nil {
		a.mainPanel.Hide()
	}
	if a.minimalPanel != nil {
		a.minimalPanel.Hide()
	}
}

func (a *App) toggleAlwaysOnTop() {
	a.alwaysOnTop.Set(!a.alwaysOnTop.GetUntracked())
}

func (a *App) trayMenu(cx *core.Scope) []desktop.MenuItem {
	inc := a.incognito != nil && a.incognito.Get()
	minOn := a.minimalMode != nil && a.minimalMode.Get()
	return []desktop.MenuItem{
		{Label: locales.MenuShow(cx), OnSelect: a.toggleMainPanel},
		{Label: locales.MenuAlwaysOnTop(cx), Checkable: true, Checked: a.alwaysOnTop.Get(), OnSelect: a.toggleAlwaysOnTop},
		{Label: locales.MenuMinimalMode(cx), Checkable: true, Checked: minOn, OnSelect: func() { a.setMinimalMode(!a.isMinimalMode()) }},
		{Label: locales.MenuSync(cx), Disabled: inc, OnSelect: a.SyncNow},
		{Label: locales.MenuSettings(cx), OnSelect: a.OpenSettings},
		{Separator: true},
		{Label: locales.MenuQuit(cx), OnSelect: func() { cx.Quit() }},
	}
}

func (a *App) isOverlayOpen() bool {
	return a.clearConfirmOpen.Get() || a.incognitoExitConfirmOpen.Get() || a.menuOpen.Get() || (a.minimalMenuOpen != nil && a.minimalMenuOpen.Get())
}

func (a *App) isOverlayOpenUntracked() bool {
	return a.clearConfirmOpen.GetUntracked() || a.incognitoExitConfirmOpen.GetUntracked() || a.menuOpen.GetUntracked() || (a.minimalMenuOpen != nil && a.minimalMenuOpen.GetUntracked())
}

func (a *App) registerMainPanelShortcuts(cx *core.Scope) {
	// Space keeps its native behavior inside the search field (typing a space);
	// it toggles the Preview Panel only while no text input holds focus, so IME
	// composition and query editing are never interrupted.
	cx.OnKeyWith("space", core.KeyOptions{When: core.KeyNotEditing}, func() {
		a.togglePreviewPanel()
	})
	// Left/Right yield to the search field while it holds text or an IME
	// composition so the caret moves normally inside the query. With an empty
	// idle search they blur the field and cycle Clip Kinds, keeping the
	// keyboard-only fast path intact.
	cx.Effect(func() {
		if a.isOverlayOpen() {
			return
		}
		if (a.searchFocused.Get() || (a.minimalSearchFocused != nil && a.minimalSearchFocused.Get())) && (a.query.Get() != "" || a.composing.Get()) {
			return
		}
		cx.OnKeyWith("left", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() {
			if a.isOverlayOpenUntracked() {
				return
			}
			a.cycleKind(-1)
		})
		cx.OnKeyWith("right", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() {
			if a.isOverlayOpenUntracked() {
				return
			}
			a.cycleKind(1)
		})
	})
	cx.OnKeyWith("backspace", core.KeyOptions{When: core.KeyNotEditing}, func() {
		if a.isOverlayOpenUntracked() {
			return
		}
		q := a.query.GetUntracked()
		if q != "" {
			_, size := utf8.DecodeLastRuneInString(q)
			a.query.Set(q[:len(q)-size])
			a.refresh(false)
		}
		a.activeSearchRef().Focus()
	})
	cx.OnKeyWith("up", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() {
		if a.isOverlayOpenUntracked() {
			return
		}
		a.moveSelection(-1)
	})
	cx.OnKeyWith("down", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() {
		if a.isOverlayOpenUntracked() {
			return
		}
		a.moveSelection(1)
	})
	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, func() {
		if a.incognitoExitConfirmOpen.GetUntracked() {
			a.incognitoExitConfirmOpen.Set(false)
			return
		}
		if a.clearConfirmOpen.GetUntracked() {
			a.clearConfirmOpen.Set(false)
			return
		}
		if a.menuOpen.GetUntracked() {
			a.menuOpen.Set(false)
			return
		}
		if a.minimalMenuOpen != nil && a.minimalMenuOpen.GetUntracked() {
			a.minimalMenuOpen.Set(false)
			return
		}
		if a.previewOpen.GetUntracked() {
			a.closePreviewPanel()
			return
		}
		if a.query.GetUntracked() != "" {
			a.query.Set("")
			a.refresh(false)
			if a.isMinimalMode() {
				a.minimalSearchFocused.Set(false)
				a.minimalSearchRef.Blur()
			} else {
				a.searchRef.Focus()
			}
			return
		}
		a.hidePanels()
	})
	cx.OnKeyWith("shift+enter", core.KeyOptions{When: core.KeyAlways}, func() {
		if a.isOverlayOpenUntracked() {
			return
		}
		a.copySelected()
	})
	cx.OnKeyWith("enter", core.KeyOptions{When: core.KeyAlways}, func() {
		if a.isOverlayOpenUntracked() {
			return
		}
		a.pasteSelected()
	})
}

// bindMainPanelLifecycle installs the floating window-level effect,
// alwaysOnTop foreground-window tracking, edge-guarded blur-hide, and OCR
// expanded-state reset shared by Standard Mode and Minimal Mode panels.
func (a *App) bindMainPanelLifecycle(cx *core.Scope, win func() *desktop.Window) {
	cx.Effect(func() {
		if cx.Env().OS() == core.OSMacOS || a.alwaysOnTop.Get() || a.applyingKeepFocus.Get() {
			desktop.SetWindowLevel(cx, desktop.WindowLevelFloating)
		} else {
			desktop.SetWindowLevel(cx, desktop.WindowLevelNormal)
		}
	})
	cx.Cleanup(a.cancelPendingFocusCapture)
	cx.Effect(func() {
		if !a.alwaysOnTop.Get() {
			a.cancelPendingFocusCapture()
		}
	})
	// Track the latest external foreground window while pinned and visible.
	// On Windows this uses event-driven SetWinEventHook (zero polling);
	// other platforms fall back to a lightweight inactive-only poll.
	cx.Effect(func() {
		if a.focusRestorer == nil || !a.alwaysOnTop.Get() {
			return
		}
		w := win()
		if w == nil || !w.Visible() {
			return
		}
		if ft, ok := a.focusRestorer.(clip.FocusTracker); ok {
			ft.StartTracking()
			cx.Cleanup(ft.StopTracking)
			return
		}
		if cx.Env().Lifecycle() == core.LifecycleActive {
			return
		}
		stopped := false
		var stop func() bool
		var tick func()
		tick = func() {
			if stopped || cx.Disposed() {
				return
			}
			if a.alwaysOnTop == nil || !a.alwaysOnTop.GetUntracked() {
				return
			}
			curWin := win()
			if curWin == nil || !core.Untracked(cx, curWin.Visible) {
				return
			}
			if a.focusRestorer != nil {
				a.focusRestorer.Capture()
			}
			stop = cx.AfterFunc(alwaysOnTopFocusPollInterval, tick)
		}
		stop = cx.AfterFunc(alwaysOnTopFocusPollInterval, tick)
		cx.Cleanup(func() {
			stopped = true
			if stop != nil {
				stop()
				stop = nil
			}
		})
	})
	// Edge-guard blur-hide: read Visible untracked and only hide on Active -> inactive transitions.
	prevLC := core.Untracked(cx, cx.Env().Lifecycle)
	hadNative := core.Untracked(cx, func() bool {
		_, ok := desktop.NativeWindow(cx)
		return ok
	})
	cx.Effect(func() {
		lc := cx.Env().Lifecycle()
		hasNative := core.Untracked(cx, func() bool {
			_, ok := desktop.NativeWindow(cx)
			return ok
		})
		// A lazily opened panel inherits app.reported.Lifecycle (often
		// LifecycleActive while another panel is open) until the platform
		// creates its hidden native window and reports its initial
		// LifecycleBackground environment. Ignore that initial attach report.
		justAttached := !hadNative && hasNative
		hadNative = hasNative
		wasActive := prevLC == core.LifecycleActive
		prevLC = lc
		if lc == core.LifecycleActive {
			if !wasActive {
				w := win()
				if w != nil && w == a.activeMainPanel() && core.Untracked(cx, w.Visible) {
					a.endSwitchingMode()
				}
			}
			a.cancelPendingFocusCapture()
			a.refreshNotificationPermission(cx)
			a.refreshAccessibilityPermission(cx)
			return
		}
		if justAttached || !wasActive || a.applyingPaste || a.switchingMode {
			return
		}
		w := win()
		vis := w != nil && core.Untracked(cx, w.Visible)
		if a.alwaysOnTop.GetUntracked() {
			if vis {
				a.scheduleFocusCapture(cx)
			}
			return
		}
		if !a.isOverlayOpenUntracked() {
			prevVis := a.previewPanel != nil && core.Untracked(cx, a.previewPanel.Visible)
			if vis || prevVis {
				a.panelBlurHiddenAt = cx.WallTime().UnixMilli()
				a.hidePanels()
			}
		}
	})
	prevSelectedID := a.selectedID.GetUntracked()
	cx.Effect(func() {
		curID := a.selectedID.Get()
		if curID != prevSelectedID {
			prevSelectedID = curID
			a.ocr.resetExpanded()
		}
	})
}

func (a *App) mainPanelView(cx *core.Scope) core.Node {
	ui.SetAdapt(cx, ui.Adapt{Touch: ui.TouchAuto, Compact: ui.CompactAuto, System: ui.SystemAuto})
	base.SetScrollbarTheme(cx, ui.ScrollbarTheme(cx))

	a.bindMainPanelLifecycle(cx, func() *desktop.Window { return a.mainPanel })
	a.trackPanelFrameEffect(cx)

	wasVisible := false
	cx.Effect(func() {
		vis := a.mainPanel.Visible()
		configureMainPanelWindow(a.mainPanel)
		if vis && !wasVisible {
			a.searchRef.Blur()
			if a.pendingScrollToTop {
				a.pendingScrollToTop = false
				a.pendingRevealSelected = false
				wantID := a.selectedID.GetUntracked()
				a.clipListScrollRef.ScrollTo(core.Point{Y: 0}, false)
				cx.AfterFunc(0, func() {
					if cx.Disposed() || a.mainPanel == nil || !core.Untracked(cx, a.mainPanel.Visible) || a.selectedID.GetUntracked() != wantID {
						return
					}
					a.clipListScrollRef.ScrollTo(core.Point{Y: 0}, false)
				})
			} else if a.pendingRevealSelected {
				a.pendingRevealSelected = false
				idx := a.selectedClipIndex()
				wantID := a.selectedID.GetUntracked()
				reveal := func() {
					if idx == 0 {
						a.clipListScrollRef.ScrollTo(core.Point{Y: 0}, false)
					} else {
						a.clipListRef.RevealIndex(idx, false)
					}
				}
				reveal()
				cx.AfterFunc(0, func() {
					if cx.Disposed() || a.mainPanel == nil || !core.Untracked(cx, a.mainPanel.Visible) || a.selectedID.GetUntracked() != wantID {
						return
					}
					reveal()
				})
			}
		}
		wasVisible = vis
	})

	a.registerMainPanelShortcuts(cx)
	cx.FocusOnTyping(&a.searchRef)

	return core.View{
		TestID:  "main-panel",
		Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
		Style:   core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
		Children: []core.Node{
			vstack(core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				// SidebarShellInset adds its own 4pt inset around the toggle and
				// header leading edge; compensate the left inset so the toggle
				// shares the search bar's 8pt compensated left edge.
				core.Func(func(cx *core.Scope) core.Node {
					prevInsets := core.InsetsFunc(cx)
					core.ProvideInsets(cx, func() core.Edges {
						in := prevInsets()
						in.Left -= spaceXS
						return in
					})
					return ui.SidebarShell{
						TestID:         "sidebar-shell",
						Variant:        ui.SidebarShellInset,
						DefaultWidth:   core.Points(DefaultSidebarWidth),
						MinWidth:       core.Points(MinSidebarWidth),
						MaxWidth:       core.Points(MaxSidebarWidth),
						Width:          a.sidebarWidth.Get,
						OnWidthChange:  a.setSidebarWidth,
						Open:           a.sidebarOpen.Get,
						OnOpenChange:   func(open bool) { a.sidebarOpen.Set(open) },
						ToggleLabel:    locales.ToggleSidebar(cx),
						ResizeLabel:    locales.ResizeSidebar(cx),
						Backdrop:       []core.Node{a.incognitoBackdropNode(cx)},
						SidebarActions: []core.Node{a.kindIconToolbar(cx)},
						Sidebar: []core.Node{
							core.View{
								Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
								Style:   core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Gap: spaceSM},
								Children: []core.Node{
									core.View{
										Style:    core.Style{Padding: core.Symmetric(0, spaceSM), FlexShrink: core.NoShrink},
										Children: []core.Node{a.searchBar(cx)},
									},
									core.View{
										Style:    ui.FillRest.Merge(core.Style{Margin: core.Edges{Top: 4}}),
										Children: []core.Node{a.flatClipList(cx)},
									},
								},
							},
						},
						SidebarFooter: []core.Node{
							core.View{
								Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
								Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexGrow: 1, Gap: spaceMicro},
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
										Style: typeCaption.Merge(core.Style{Color: core.ColorTextMuted}),
									},
									core.Spacer(),
									hstack(core.Style{Gap: spaceSM},
										a.incognitoActiveButtonNode(cx),
										a.footerSyncButtonNode(cx),
										a.restoreSizeButton(cx),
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
										core.View{
											Style: core.Style{Position: core.Relative},
											Children: []core.Node{
												ui.Menu{
													TestID:       "more-menu-btn",
													Open:         a.menuOpen.Get,
													OnOpenChange: func(open bool, _ base.Reason) { a.menuOpen.Set(open) },
													Placement:    core.PlaceTop,
													Align:        core.AlignEnd,
													Trigger: ui.Button{
														Icon:     lucide.Ellipsis,
														Label:    locales.MoreActions(cx),
														Variant:  ui.ButtonGhost,
														Size:     ui.SizeSmall,
														Side:     26,
														IconSize: 14,
														Style:    core.Style{Width: core.Pt(26), Height: core.Pt(26)},
													},
													Children: []core.Node{
														ui.MenuItem{
															TestID: "menu-incognito",
															TextFunc: func() string {
																if a.incognito.Get() {
																	return locales.MenuExitIncognito(cx)
																}
																return locales.MenuIncognito(cx)
															},
															Icon:     lucide.Ghost,
															OnSelect: a.toggleIncognito,
														},
														ui.MenuItem{
															TestID:   "menu-minimal-mode",
															TextFunc: func() string { return locales.MenuMinimalMode(cx) },
															Icon:     lucide.Minimize2,
															OnSelect: func() { a.setMinimalMode(true) },
														},
														ui.MenuSeparator{},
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
												core.Show{
													When: a.accessibilityDenied.Get,
													Then: func(cx *core.Scope) core.Node {
														return core.View{
															TestID: "more-menu-badge",
															Style: core.Style{
																Position:     core.Absolute,
																Top:          core.Pt(spaceXS),
																Right:        core.Pt(spaceXS),
																Width:        core.Pt(spaceSM),
																Height:       core.Pt(spaceSM),
																CornerRadius: radiusChip,
																Background:   ui.ColorDown,
															},
														}
													},
												},
											},
										},
									),
								},
							},
						},
						Header: []core.Node{
							core.Dynamic(func(cx *core.Scope) core.Node {
								c, ok := a.selectedClip()
								if !ok {
									return hstack(core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: spaceSM},
										core.Text{ContentFunc: func() string { return locales.AppName(cx) }, Style: typeLabel},
									)
								}
								metaText := formatRelativeTime(cx, c.UpdatedAt)
								headerChildren := make([]core.Node, 0, 2)
								if iconNode := a.appIcons.iconNode(c.SourceID, "detail-app-icon", 16); iconNode != nil {
									headerChildren = append(headerChildren, iconNode)
								}
								headerChildren = append(headerChildren,
									core.Text{
										TestID:        "detail-header-meta",
										Content:       metaText,
										MaxLines:      1,
										EllipsizeMode: core.EllipsizeTail,
										Style:         typeCaption.Merge(core.Style{Color: core.ColorTextMuted}),
									},
								)
								return hstack(core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: spaceSM}, headerChildren...)
							}),
						},
						Content: []core.Node{
							a.detailPane(cx),
						},
					}
				}),
			),
			// Override SidebarShellInset's internal insetControls effect, which resets Hidden: false on mount/slide.
			core.Func(func(cx *core.Scope) core.Node {
				hideWindowControlsEffect(cx, func() { _ = a.sidebarOpen.Get() })
				return nil
			}),
			a.resizeHandlesNode(cx),
			a.incognitoExitConfirmDialogNode(cx),
		},
	}
}
