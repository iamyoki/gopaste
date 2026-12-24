// Package ui implements GoPaste's NSGo desktop shell: tray icon, floating
// main panel, search and Clip Kind filters, and built-in Preview Panel.
package ui

import (
	"context"
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"gopaste/internal/domain/clip"
	"gopaste/internal/sync/github"
	"gopaste/locales"
)

// AppOption configures an App during construction.
type AppOption func(*App)

// WithClipboard attaches the ScopeClipboard used to suppress self-write echoes.
func WithClipboard(cb *ScopeClipboard) AppOption {
	return func(a *App) {
		a.clipboard = cb
	}
}

// App holds GoPaste's UI state and desktop surfaces.
type App struct {
	svc                *clip.Service
	clipboard          *ScopeClipboard
	paster             clip.Paster
	initialAlwaysOnTop bool
	watcher            *clipboardWatcher
	settingsStore      clip.SettingsStore
	settingsSections   []SettingsSection
	launchAtLoginFn    func(cx *core.Scope, on bool)
	settings           *settingsState
	syncer             *github.Syncer
	secrets            clip.Secrets
	syncDebounce       time.Duration
	sync               *syncState
	root               *core.Scope
	media              *mediaThumbs

	clips               *core.Signal[[]clip.Clip]
	query               *core.Signal[string]
	kind                *core.Signal[clip.Kind]
	selectedID          *core.Signal[string]
	previewOpen         *core.Signal[bool]
	alwaysOnTop         *core.Signal[bool]
	accessibilityDenied *core.Signal[bool]

	mainPanel    *desktop.Window
	previewPanel *desktop.Window
	tray         *desktop.Tray
	hotKey       *desktop.HotKey
}

// NewApp constructs the UI shell bound to svc.
func NewApp(svc *clip.Service, opts ...AppOption) *App {
	a := &App{svc: svc}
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
	a.clips = core.NewSignalFunc[[]clip.Clip](cx, nil, nil)
	a.query = core.NewSignal(cx, "")
	a.kind = core.NewSignal[clip.Kind](cx, "")
	a.selectedID = core.NewSignal(cx, "")
	a.previewOpen = core.NewSignal(cx, false)
	a.alwaysOnTop = core.NewSignal(cx, a.initialAlwaysOnTop)
	a.accessibilityDenied = core.NewSignal(cx, false)
	a.media = newMediaThumbs(cx)

	desktop.SetShutdownMode(cx, desktop.ShutdownOnExplicit)

	a.mainPanel = desktop.OpenPanel(cx, desktop.PanelOptions{
		Width:      420,
		Height:     520,
		HideOnBlur: true,
		Key:        "gopaste-main",
	}, a.mainPanelView)

	a.previewPanel = desktop.OpenPanel(cx, desktop.PanelOptions{
		Width:      460,
		Height:     480,
		HideOnBlur: true,
		Key:        "gopaste-preview",
	}, a.previewPanelView)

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

	a.initSettings(cx)
	a.initSync(cx)

	a.watcher = newClipboardWatcher(cx, clipboardPollInterval, a.handleCaptured)
	if a.clipboard != nil {
		a.clipboard.setOnSelfWrite(a.watcher.markSelfWrite)
	}

	a.refresh(true)
	a.watcher.start()
}

func (a *App) toggleMainPanel() {
	if a.mainPanel == nil {
		return
	}
	a.mainPanel.Toggle()
}

func (a *App) togglePreviewPanel() {
	if a.previewPanel == nil {
		return
	}
	next := !a.previewOpen.GetUntracked()
	a.previewOpen.Set(next)
	if next {
		a.previewPanel.Show()
	} else {
		a.previewPanel.Hide()
	}
}

func (a *App) hidePanels() {
	if a.previewPanel != nil {
		a.previewOpen.Set(false)
		a.previewPanel.Hide()
	}
	if a.mainPanel != nil {
		a.mainPanel.Hide()
	}
}

func (a *App) refresh(selectFirst bool) {
	if a.svc == nil {
		return
	}
	items, err := a.svc.List(context.Background(), clip.Filter{
		Kind:  a.kind.GetUntracked(),
		Query: a.query.GetUntracked(),
	})
	if err != nil {
		return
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
	_, stored, err := a.svc.Capture(context.Background(), in)
	if err == nil && stored {
		a.refresh(true)
		a.scheduleSync()
	}
}

func (a *App) copyAndHide(id string) {
	a.copyClip(id)
}

func (a *App) clearUnpinned() {
	if a.svc == nil {
		return
	}
	_, _ = a.svc.Clear(context.Background())
	a.refresh(false)
	a.scheduleSync()
}

func (a *App) trayMenu(cx *core.Scope) []desktop.MenuItem {
	return []desktop.MenuItem{
		{Label: locales.MenuShow(cx), OnSelect: a.toggleMainPanel},
		{Label: locales.MenuClear(cx), OnSelect: a.clearUnpinned},
		{Label: locales.MenuSync(cx), OnSelect: a.SyncNow},
		{Label: locales.MenuSettings(cx), OnSelect: a.OpenSettings},
		{Separator: true},
		{Label: locales.MenuQuit(cx), OnSelect: func() { cx.Quit() }},
	}
}

func (a *App) selectedClip() (clip.Clip, bool) {
	id := a.selectedID.Get()
	for _, it := range a.clips.Get() {
		if it.ID == id {
			return it, true
		}
	}
	return clip.Clip{}, false
}

func (a *App) mainPanelView(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	cx.Effect(func() {
		if a.alwaysOnTop.Get() {
			desktop.SetWindowLevel(cx, desktop.WindowLevelFloating)
		} else {
			desktop.SetWindowLevel(cx, desktop.WindowLevelNormal)
		}
	})
	cx.OnKey("space", a.togglePreviewPanel)
	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, a.hidePanels)
	cx.OnKeyWith("enter", core.KeyOptions{When: core.KeyAlways}, a.pasteSelected)
	cx.OnKeyWith("shift+enter", core.KeyOptions{When: core.KeyAlways}, a.copySelected)

	filters := []struct {
		kind  clip.Kind
		label func(*core.Scope) string
	}{
		{"", locales.FilterAll},
		{clip.KindText, locales.FilterText},
		{clip.KindLink, locales.FilterLink},
		{clip.KindImage, locales.FilterImage},
		{clip.KindVideo, locales.FilterVideo},
		{clip.KindAudio, locales.FilterAudio},
		{clip.KindFile, locales.FilterFile},
	}

	filterNodes := make([]core.Node, 0, len(filters))
	for _, f := range filters {
		kindVal := f.kind
		labelFn := f.label
		filterNodes = append(filterNodes, core.Dynamic(func(cx *core.Scope) core.Node {
			variant := ui.ButtonGhost
			if a.kind.Get() == kindVal {
				variant = ui.ButtonPrimary
			}
			return ui.Button{
				TextFunc: func() string { return labelFn(cx) },
				Variant:  variant,
				Size:     ui.SizeSmall,
				OnPress: func() {
					a.kind.Set(kindVal)
					a.refresh(false)
				},
			}
		}))
	}

	return core.View{
		TestID: "main-panel",
		Style: core.Style{
			FlexGrow: 1,
			Padding:  core.All(12),
			Gap:      10,
		},
		StyleFunc: func() core.Style {
			return core.Style{
				Background: colors.Background(),
				Color:      colors.Text(),
			}
		},
		Children: []core.Node{
			ui.Field{
				TestID:          "search-input",
				Value:           a.query.Get,
				PlaceholderFunc: func() string { return locales.SearchPlaceholder(cx) },
				Style:           core.Style{Padding: core.Symmetric(7, 10)},
				OnChange: func(text string) {
					a.query.Set(text)
					a.refresh(false)
				},
			},
			core.View{
				Style:    core.Style{Direction: core.Row, Gap: 4, Wrap: core.Wrap},
				Children: filterNodes,
			},
			core.Scroll{
				Style: ui.FillRest,
				Children: []core.Node{
					core.Show{
						When: func() bool { return len(a.clips.Get()) == 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.EmptyHistory(cx) },
										StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
									},
								},
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return core.Dynamic(func(cx *core.Scope) core.Node {
								items := a.clips.Get()
								rows := make([]core.Node, 0, len(items))
								for i, it := range items {
									rowItem := it
									label := clipDisplayLabel(rowItem)
									thumb := a.media.thumbnailNode(rowItem, fmt.Sprintf("clip-thumb-%d", i), core.Pt(36), core.Pt(36), core.Cover)
									rowChildren := make([]core.Node, 0, 2)
									if thumb != nil {
										rowChildren = append(rowChildren, thumb)
									}
									rowChildren = append(rowChildren, core.View{
										Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
										Children: []core.Node{
											core.Text{Content: label, MaxLines: 2},
											core.Text{
												TestID:      fmt.Sprintf("clip-kind-%d", i),
												ContentFunc: func() string { return clipKindLabel(cx, rowItem.Kind) },
												Style:       core.Style{FontSize: 11},
												StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
											},
										},
									})
									rows = append(rows, core.View{
										TestID: fmt.Sprintf("clip-row-%d", i),
										Role:   core.RoleButton,
										Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(8, 10), CornerRadius: 6, Gap: 8},
										StyleFunc: func() core.Style {
											bg := core.Transparent
											if a.selectedID.Get() == rowItem.ID {
												bg = colors.AccentFill()
											}
											return core.Style{Background: bg}
										},
										OnPress: func(core.PressEvent) {
											a.copyAndHide(rowItem.ID)
										},
										Children: rowChildren,
									})
								}
								return core.View{Style: core.Style{Gap: 4}, Children: rows}
							})
						},
					},
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignCenter},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return locales.HotkeyHint(cx, a.activeHotKeyLabel(cx)) },
						Style:       core.Style{FontSize: 11},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							ui.IconButton{
								TestID:   "open-settings-button",
								Icon:     lucide.Settings,
								Label:    locales.MenuSettings(cx),
								Variant:  ui.IconButtonGhost,
								Size:     26,
								IconSize: 14,
								OnPress:  a.OpenSettings,
							},
							a.autoPasteFooterActions(cx),
						},
					},
				},
			},
			a.accessibilityBanner(cx),
		},
	}
}

func clipDisplayLabel(c clip.Clip) string {
	if c.Kind == clip.KindLink && c.URL != "" {
		return c.URL
	}
	if c.Text != "" {
		return c.Text
	}
	if c.FileName != "" {
		return c.FileName
	}
	return string(c.Kind)
}

func clipKindLabel(cx *core.Scope, kind clip.Kind) string {
	switch kind {
	case clip.KindText:
		return locales.FilterText(cx)
	case clip.KindLink:
		return locales.FilterLink(cx)
	case clip.KindImage:
		return locales.FilterImage(cx)
	case clip.KindVideo:
		return locales.FilterVideo(cx)
	case clip.KindAudio:
		return locales.FilterAudio(cx)
	case clip.KindFile:
		return locales.FilterFile(cx)
	default:
		return string(kind)
	}
}

func (a *App) previewPanelView(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	cx.OnKey("space", a.togglePreviewPanel)
	cx.OnKey("escape", a.togglePreviewPanel)

	return core.View{
		TestID: "preview-panel",
		Style: core.Style{
			FlexGrow: 1,
			Padding:  core.All(16),
			Gap:      12,
		},
		StyleFunc: func() core.Style {
			return core.Style{
				Background: colors.Background(),
				Color:      colors.Text(),
			}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string { return locales.PreviewTitle(cx) },
				Role:        core.RoleHeader,
				Style:       ui.TypeHeading,
			},
			core.Scroll{
				Style: ui.FillRest,
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						c, ok := a.selectedClip()
						if !ok {
							return core.Text{
								ContentFunc: func() string { return locales.EmptyHistory(cx) },
								Style:       ui.TypeBody,
							}
						}
						children := make([]core.Node, 0, 4)
						if thumb := a.media.thumbnailNode(c, "preview-media", core.Pct(100), core.Pt(220), core.Contain); thumb != nil {
							children = append(children, thumb)
						}
						bodyText := c.Text
						if bodyText == "" && c.OCRText != "" {
							bodyText = c.OCRText
						}
						if bodyText == "" && c.FilePath != "" {
							bodyText = c.FilePath
						}
						if bodyText == "" {
							bodyText = string(c.Kind)
						}
						children = append(children, core.Text{Content: bodyText, Style: ui.TypeBody})
						if sizeStr := formatFileSize(c.FileSize); sizeStr != "" {
							children = append(children, core.Text{
								Content:   sizeStr,
								Style:     core.Style{FontSize: 12},
								StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
							})
						}
						if actions := mediaActionsNode(cx, c); actions != nil {
							children = append(children, actions)
						}
						if upload := a.uploadSourceFileNode(cx, c); upload != nil {
							children = append(children, upload)
						}
						return core.View{Style: core.Style{Gap: 10}, Children: children}
					}),
				},
			},
		},
	}
}
