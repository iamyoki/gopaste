package ui

import (
	"fmt"
	"math"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"gopaste/internal/domain/clip"
	"gopaste/internal/locales"
)

const (
	// DefaultPreviewWidth is the default Preview Panel width in points.
	DefaultPreviewWidth = 880
	// DefaultPreviewHeight is the default Preview Panel height in points.
	DefaultPreviewHeight = 620
	// MinPreviewWidth is the minimum allowed Preview Panel width in points.
	MinPreviewWidth = 520
	// MinPreviewHeight is the minimum allowed Preview Panel height in points.
	MinPreviewHeight = 400
)

// WithQuickLookFunc overrides system Quick Look availability and invocation.
// Headless tests use this because nsgotest does not intercept driver.ItemQuickLook.
func WithQuickLookFunc(fn func(cx *core.Scope, path string) bool) AppOption {
	return func(a *App) {
		a.quickLookFn = fn
	}
}

type previewState struct {
	root        *core.Scope
	quickLookFn func(cx *core.Scope, path string) bool
	zoomPct     *core.Signal[int]
	panX        *core.Signal[core.Points]
	panY        *core.Signal[core.Points]
	liveTextOn  *core.Signal[bool]
	panStartX   core.Points
	panStartY   core.Points

	audioScope   *core.Scope
	audioPlayer  *audio.Player
	audioClipID  string
	audioPlaying *core.Signal[bool]
	audioPos     *core.Signal[time.Duration]
	audioDur     *core.Signal[time.Duration]
	audioErr     *core.Signal[string]

	backfilledOCR map[string]bool
}

func newPreviewState(root *core.Scope, quickLookFn func(cx *core.Scope, path string) bool) *previewState {
	return &previewState{
		root:          root,
		quickLookFn:   quickLookFn,
		zoomPct:       core.NewSignal(root, imageZoomDefault),
		panX:          core.NewSignal[core.Points](root, 0),
		panY:          core.NewSignal[core.Points](root, 0),
		liveTextOn:    core.NewSignal(root, false),
		audioPlaying:  core.NewSignal(root, false),
		audioPos:      core.NewSignal(root, time.Duration(0)),
		audioDur:      core.NewSignal(root, time.Duration(0)),
		audioErr:      core.NewSignal(root, ""),
		backfilledOCR: make(map[string]bool),
	}
}

func (p *previewState) resetLiveText() {
	if p == nil || p.liveTextOn == nil {
		return
	}
	if p.liveTextOn.GetUntracked() {
		p.liveTextOn.Set(false)
	}
}

func (p *previewState) zoomPercent() int {
	if p == nil || p.zoomPct == nil {
		return imageZoomDefault
	}
	return clampZoom(p.zoomPct.Get())
}

func (p *previewState) clampCurrentPan() {
	if p == nil || p.zoomPct == nil || p.panX == nil || p.panY == nil {
		return
	}
	nx, ny := clampPanOffset(p.panX.GetUntracked(), p.panY.GetUntracked(), clampZoom(p.zoomPct.GetUntracked()))
	if p.panX.GetUntracked() != nx {
		p.panX.Set(nx)
	}
	if p.panY.GetUntracked() != ny {
		p.panY.Set(ny)
	}
}

func (p *previewState) setZoom(pct int) {
	if p == nil || p.zoomPct == nil {
		return
	}
	p.zoomPct.Set(clampZoom(pct))
	p.clampCurrentPan()
}

func (p *previewState) stepZoom(delta int) {
	if p == nil || p.zoomPct == nil || delta == 0 {
		return
	}
	cur := clampZoom(p.zoomPct.GetUntracked())
	if delta > 0 {
		for _, lvl := range imageZoomLevels {
			if lvl > cur {
				p.zoomPct.Set(lvl)
				p.clampCurrentPan()
				return
			}
		}
		p.zoomPct.Set(imageZoomMax)
		p.clampCurrentPan()
		return
	}
	for _, imageZoomLevel := range slices.Backward(imageZoomLevels) {
		if imageZoomLevel < cur {
			p.zoomPct.Set(imageZoomLevel)
			p.clampCurrentPan()
			return
		}
	}
	p.zoomPct.Set(imageZoomMin)
	p.clampCurrentPan()
}

func (p *previewState) zoomByWheel(deltaY float64) {
	if p == nil || p.zoomPct == nil || deltaY == 0 {
		return
	}
	mag := math.Abs(deltaY) * 0.5
	if mag < 10 {
		mag = 10
	}
	if mag > 40 {
		mag = 40
	}
	step := int(math.Round(mag))
	if deltaY < 0 {
		step = -step
	}
	p.setZoom(p.zoomPct.GetUntracked() + step)
}

func (p *previewState) clampCurrentPanFor(fitW, fitH, viewW, viewH float64) {
	if p == nil || p.zoomPct == nil || p.panX == nil || p.panY == nil {
		return
	}
	nx, ny := clampPanOffsetFor(p.panX.GetUntracked(), p.panY.GetUntracked(), clampZoom(p.zoomPct.GetUntracked()), fitW, fitH, viewW, viewH)
	if p.panX.GetUntracked() != nx {
		p.panX.Set(nx)
	}
	if p.panY.GetUntracked() != ny {
		p.panY.Set(ny)
	}
}

func (p *previewState) handlePanFor(ev core.PanEvent, fitW, fitH, viewW, viewH float64) {
	if p == nil || p.panX == nil || p.panY == nil || p.zoomPct == nil {
		return
	}
	zoom := clampZoom(p.zoomPct.GetUntracked())
	switch ev.Phase {
	case core.GestureBegan:
		p.panStartX = p.panX.GetUntracked()
		p.panStartY = p.panY.GetUntracked()
		nx, ny := clampPanOffsetFor(p.panStartX+ev.Translation.X, p.panStartY+ev.Translation.Y, zoom, fitW, fitH, viewW, viewH)
		p.panX.Set(nx)
		p.panY.Set(ny)
	case core.GestureChanged, core.GestureEnded:
		nx, ny := clampPanOffsetFor(p.panStartX+ev.Translation.X, p.panStartY+ev.Translation.Y, zoom, fitW, fitH, viewW, viewH)
		p.panX.Set(nx)
		p.panY.Set(ny)
	}
}

func (p *previewState) handlePan(ev core.PanEvent) {
	p.handlePanFor(ev, 0, 0, 0, 0)
}

func (p *previewState) resetZoom() {
	if p == nil {
		return
	}
	if p.zoomPct != nil && p.zoomPct.GetUntracked() != imageZoomDefault {
		p.zoomPct.Set(imageZoomDefault)
	}
	if p.panX != nil && p.panX.GetUntracked() != 0 {
		p.panX.Set(0)
	}
	if p.panY != nil && p.panY.GetUntracked() != 0 {
		p.panY.Set(0)
	}
	p.panStartX = 0
	p.panStartY = 0
}

func (a *App) placePreviewBesideSidebar() {
	win := a.activeMainPanel()
	if a.previewPanel == nil || win == nil || a.root == nil {
		return
	}
	mf := win.Frame()
	if !mf.Move || mf.Width <= 0 || mf.Height <= 0 {
		return
	}
	pf := a.previewPanel.Frame()
	pw, ph := pf.Width, pf.Height
	if pw < MinPreviewWidth || ph < MinPreviewHeight {
		pw, ph = DefaultPreviewWidth, DefaultPreviewHeight
	}
	var x, y core.Points
	if a.isMinimalMode() {
		// Place Preview snug beside the Clip column edge, skipping the transparent margin.
		x = mf.X + mf.Width - minimalMarginX + spaceSM
		y = mf.Y + minimalTopZoneHeight
	} else {
		sidebarW := core.Points(DefaultSidebarWidth)
		if a.sidebarOpen != nil && !a.sidebarOpen.GetUntracked() {
			sidebarW = 0
		} else if a.sidebarWidth != nil && a.sidebarWidth.GetUntracked() > 0 {
			sidebarW = a.sidebarWidth.GetUntracked()
		}
		x = mf.X + sidebarW + spaceSM
		y = mf.Y
	}
	disp := activeDisplay(a.root, mf)
	work := disp.VisibleFrame
	if work.Size.Width <= 0 || work.Size.Height <= 0 {
		work = disp.Frame
	}
	if work.Size.Width > 0 && work.Size.Height > 0 {
		if a.isMinimalMode() && x+pw > work.Origin.X+work.Size.Width {
			leftX := mf.X + minimalMarginX - pw - spaceSM
			if leftX >= work.Origin.X {
				x = leftX
			}
		}
		maxX := work.Origin.X + work.Size.Width - pw
		maxY := work.Origin.Y + work.Size.Height - ph
		if maxX < work.Origin.X {
			maxX = work.Origin.X
		}
		if maxY < work.Origin.Y {
			maxY = work.Origin.Y
		}
		x = clampPt(x, work.Origin.X, maxX)
		y = clampPt(y, work.Origin.Y, maxY)
	}
	a.previewPanel.SetFrame(core.WindowFrame{
		X:      roundPt(x),
		Y:      roundPt(y),
		Width:  pw,
		Height: ph,
		Move:   true,
	})
}

func (a *App) openPreviewPanel() {
	if a.previewPanel == nil {
		return
	}
	wasOpen := a.previewOpen != nil && a.previewOpen.GetUntracked()
	if !wasOpen {
		a.placePreviewBesideSidebar()
	}
	win := a.activeMainPanel()
	nonActivating := configurePreviewPanelWindow(win, a.previewPanel)
	a.previewOpen.Set(true)
	a.previewPanel.Show()
	if configurePreviewPanelWindow(win, a.previewPanel) {
		nonActivating = true
	}
	floating := (a.alwaysOnTop != nil && a.alwaysOnTop.GetUntracked()) ||
		(a.root != nil && a.root.Env().OS() == core.OSMacOS)
	if nonActivating {
		afterPreviewPanelShow(win, a.previewPanel, floating)
	} else {
		a.previewPanel.Focus()
	}
}

func (a *App) togglePreviewPanel() {
	if a.previewPanel == nil {
		return
	}
	if a.previewOpen.GetUntracked() {
		a.closePreviewPanel()
		return
	}
	a.openPreviewPanel()
}

func (a *App) closePreviewPanel() {
	a.closePreviewPanelWithFocus(true)
}

func (a *App) closePreviewPanelNoFocus() {
	a.closePreviewPanelWithFocus(false)
}

func (a *App) closePreviewPanelWithFocus(restoreFocus bool) {
	if a.preview != nil {
		a.preview.releaseAudio()
		a.preview.resetLiveText()
	}
	if a.previewOpen != nil && a.previewOpen.GetUntracked() {
		a.previewOpen.Set(false)
	}
	if a.previewPanel != nil {
		a.previewPanel.Hide()
	}
	win := a.activeMainPanel()
	if restoreFocus && win != nil && a.root != nil && core.Untracked(a.root, win.Visible) {
		if win == a.mainPanel {
			if !focusMainPanelInPlace(win) {
				a.syncPanelAnchorBeforeFocus()
				win.Focus()
			}
			a.root.Run(func() {
				a.root.AfterFunc(0, func() {
					if a.mainPanel == nil || a.root == nil || a.root.Disposed() {
						return
					}
					if !core.Untracked(a.root, a.mainPanel.Visible) {
						return
					}
					// TODO(nsgo#6653): Remove once an NSGo release includes PR #6653
					// (v0.8.0 verified still required; see docs/agents/nsgo-gotchas.md).
					refreshMainPanelBackdrop(a.mainPanel)
				})
			})
		} else {
			win.Focus()
		}
	}
}

func (a *App) previewPanelView(cx *core.Scope) core.Node {
	base.SetScrollbarTheme(cx, ui.ScrollbarTheme(cx))
	cx.Effect(func() {
		if cx.Env().OS() == core.OSMacOS || a.alwaysOnTop.Get() {
			desktop.SetWindowLevel(cx, desktop.WindowLevelFloating)
		} else {
			desktop.SetWindowLevel(cx, desktop.WindowLevelNormal)
		}
	})
	cx.OnKeyWith("space", core.KeyOptions{When: core.KeyAuto}, a.closePreviewPanel)
	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, a.closePreviewPanel)
	cx.OnKeyWith("up", core.KeyOptions{When: core.KeyNotEditing, Repeat: true}, func() { a.moveSelectionKeepFocus(-1) })
	cx.OnKeyWith("down", core.KeyOptions{When: core.KeyNotEditing, Repeat: true}, func() { a.moveSelectionKeepFocus(1) })
	cx.OnKeyWith("left", core.KeyOptions{When: core.KeyNotEditing, Repeat: true}, func() { a.cycleKindKeepFocus(-1) })
	cx.OnKeyWith("right", core.KeyOptions{When: core.KeyNotEditing, Repeat: true}, func() { a.cycleKindKeepFocus(1) })
	cx.OnKeyWith("enter", core.KeyOptions{When: core.KeyNotEditing}, a.pasteSelected)
	cx.OnKeyWith("shift+enter", core.KeyOptions{When: core.KeyNotEditing}, a.copySelected)
	hideWindowControlsEffect(cx)
	cx.Cleanup(func() {
		if a.preview != nil {
			a.preview.releaseAudio()
		}
	})

	prevID := a.selectedID.GetUntracked()
	cx.Effect(func() {
		curID := a.selectedID.Get()
		if curID != prevID {
			prevID = curID
			a.preview.resetZoom()
			a.preview.releaseAudio()
			a.preview.resetLiveText()
		}
	})

	type previewClipKey struct {
		ok        bool
		id        string
		kind      clip.Kind
		mediaPath string
		filePath  string
		fileName  string
		text      string
		url       string
	}
	selectedKey := core.NewMemo(cx, func() previewClipKey {
		c, ok := a.selectedClip()
		if !ok {
			return previewClipKey{}
		}
		return previewClipKey{
			ok:        true,
			id:        c.ID,
			kind:      c.Kind,
			mediaPath: c.MediaPath,
			filePath:  c.FilePath,
			fileName:  c.FileName,
			text:      c.Text,
			url:       c.URL,
		}
	})

	// Preload audio metadata on open/selection so duration shows before pressing Play.
	cx.Effect(func() {
		if !a.previewOpen.Get() {
			return
		}
		key := selectedKey.Get()
		if !key.ok || key.kind != clip.KindAudio || key.filePath == "" {
			return
		}
		a.preview.preloadAudio(cx, key.id, key.filePath)
	})

	// Automatically backfill structured OCR blocks for legacy image clips when opened in Preview Panel.
	cx.Effect(func() {
		if !a.previewOpen.Get() {
			return
		}
		key := selectedKey.Get()
		if !key.ok || key.kind != clip.KindImage || !a.hasStructuredOCR() {
			return
		}
		if len(a.clipOCRBlocks(key.id, nil)) > 0 {
			return
		}
		if a.ocr.isRunning(key.id) || a.preview.backfilledOCR[key.id] {
			return
		}
		a.preview.backfilledOCR[key.id] = true
		a.enqueueOCR(key.id, true)
	})

	// Rely on native WindowDragOn for both window dragging and double-click maximize/restore.
	header := core.View{
		TestID:  "preview-header",
		Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Height:         core.Pt(40),
			Padding:        core.Symmetric(0, spaceMD),
			Gap:            spaceSM,
			Borders:        core.Edges{Bottom: 1},
			BorderColor:    ui.ColorLine,
			FlexShrink:     core.NoShrink,
		},
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				key := selectedKey.Get()
				if !key.ok {
					return core.Text{
						ContentFunc: func() string { return locales.PreviewTitle(cx) },
						Role:        core.RoleHeader,
						Style:       typeLabel,
					}
				}
				return hstack(core.Style{Gap: spaceXS, FlexGrow: 1, MinWidth: core.Pt(0)},
					core.Icon{
						SVG:   kindIcon(key.kind)(),
						Style: core.Style{Width: core.Pt(14), Height: core.Pt(14), FlexShrink: core.NoShrink, Color: core.ColorTextMuted},
					},
					core.Text{
						TestID:        "preview-header-title",
						ContentFunc:   func() string { return previewHeaderTitle(cx, key.kind, key.fileName, key.url) },
						MaxLines:      1,
						EllipsizeMode: core.EllipsizeTail,
						Role:          core.RoleHeader,
						Style:         typeLabel.Merge(core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}),
					},
				)
			}),
			core.View{
				Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOff},
				Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: spaceMicro, FlexShrink: core.NoShrink},
				Children: []core.Node{
					ui.IconButton{
						TestID:    "preview-minimize",
						Icon:      lucide.Minus,
						LabelFunc: func() string { return locales.WindowMinimize(cx) },
						Tooltip:   func() string { return locales.WindowMinimize(cx) },
						Variant:   ui.IconButtonGhost,
						Size:      26,
						IconSize:  13,
						OnPress:   func() { desktop.MinimizeWindow(cx) },
					},
					core.Dynamic(func(cx *core.Scope) core.Node {
						maxed := desktop.Maximized(cx)
						ic := lucide.Square
						labelFn := locales.WindowMaximize
						if maxed {
							ic = lucide.Copy
							labelFn = locales.WindowRestore
						}
						return ui.IconButton{
							TestID:    "preview-maximize",
							Icon:      ic,
							LabelFunc: func() string { return labelFn(cx) },
							Tooltip:   func() string { return labelFn(cx) },
							Variant:   ui.IconButtonGhost,
							Size:      26,
							IconSize:  12,
							OnPress:   func() { desktop.ToggleMaximize(cx) },
						}
					}),
					ui.IconButton{
						TestID:    "preview-close",
						Icon:      lucide.X,
						LabelFunc: func() string { return locales.PreviewClose(cx) },
						Tooltip:   func() string { return locales.PreviewClose(cx) },
						Variant:   ui.IconButtonGhost,
						Size:      26,
						IconSize:  14,
						OnPress:   a.closePreviewPanel,
					},
				},
			},
		},
	}

	return core.View{
		TestID: "preview-panel",
		Style: core.Style{
			FlexGrow:   1,
			MinWidth:   core.Pt(0),
			Background: core.ColorBackground.Faded(0.94),
			Color:      core.ColorText,
		},
		Children: []core.Node{
			header,
			core.View{
				Style: core.Style{
					FlexGrow:  1,
					MinHeight: core.Pt(0),
				},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						key := selectedKey.Get()
						if !key.ok {
							return core.View{
								Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(spaceLG)},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.EmptyHistory(cx) },
										Style:       typeBody.Merge(core.Style{Color: core.ColorTextMuted}),
									},
								},
							}
						}
						c, ok := a.SelectedClip()
						if !ok || c.ID != key.id {
							return core.View{
								Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(spaceLG)},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.EmptyHistory(cx) },
										Style:       typeBody.Merge(core.Style{Color: core.ColorTextMuted}),
									},
								},
							}
						}
						return a.previewContentNode(cx, c)
					}),
				},
			},
		},
	}
}

func previewLinkHost(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Host
}

func previewHeaderTitle(cx *core.Scope, kind clip.Kind, fileName, rawURL string) string {
	if fileName != "" {
		return fileName
	}
	if kind == clip.KindLink && rawURL != "" {
		if host := previewLinkHost(rawURL); host != "" {
			return host
		}
		return rawURL
	}
	if badge := kindBadgeLabel(cx, kind); badge != "" {
		return badge
	}
	return locales.PreviewTitle(cx)
}

func (a *App) previewMissingFileCard(cx *core.Scope, c clip.Clip, testID string, icon func() *core.SVG, fill bool) core.Node {
	style := core.Style{
		AlignItems:     core.AlignCenter,
		JustifyContent: core.JustifyCenter,
		Gap:            spaceSM,
		Height:         core.Pt(120),
	}
	if fill {
		style = ui.FillRest.Merge(core.Style{
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Gap:            spaceSM,
			MinHeight:      core.Pt(180),
		})
	}
	return previewStageCard(core.DesktopViewProps{WindowDrag: core.WindowDragOff}, core.All(spaceXL), style,
		a.fallbackFileIconNode(c, icon, 40, 24, testID+"-icon"),
		core.Text{
			TestID:      testID,
			ContentFunc: func() string { return locales.MissingSourceFile(cx) },
			Style:       typeBody.Merge(core.Style{Color: core.ColorTextMuted}),
		},
	)
}

func previewStageCard(drag core.DesktopViewProps, padding core.Edges, style core.Style, children ...core.Node) core.Node {
	base := core.Style{
		CornerRadius: radiusCard,
		BorderCurve:  core.BorderCurveContinuous,
		BorderWidth:  1,
		Background:   ui.ColorInset,
		BorderColor:  ui.ColorLine,
		Overflow:     core.Hidden,
		Padding:      padding,
	}.Merge(style)
	return core.View{
		Desktop:  drag,
		Style:    base,
		Children: children,
	}
}

func previewScaffold(toolbarLeft []core.Node, toolbarRight []core.Node, stage core.Node, extras ...core.Node) core.Node {
	bodyChildren := make([]core.Node, 0, 2+len(extras))
	if len(toolbarLeft) > 0 || len(toolbarRight) > 0 {
		rowChildren := make([]core.Node, 0, 3)
		if len(toolbarLeft) > 0 {
			rowChildren = append(rowChildren, core.View{
				Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: spaceXS, FlexShrink: core.NoShrink},
				Children: toolbarLeft,
			})
		}
		rowChildren = append(rowChildren, core.View{Style: core.Style{FlexGrow: 1}})
		if len(toolbarRight) > 0 {
			rowChildren = append(rowChildren, core.View{
				Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: spaceSM, FlexShrink: core.NoShrink},
				Children: toolbarRight,
			})
		}
		bodyChildren = append(bodyChildren, core.View{
			TestID:   "preview-toolbar",
			Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: spaceSM, FlexShrink: core.NoShrink},
			Children: rowChildren,
		})
	}
	bodyChildren = append(bodyChildren, stage)
	for _, ex := range extras {
		if ex != nil {
			bodyChildren = append(bodyChildren, ex)
		}
	}
	return core.View{
		Style:    ui.FillRest.Merge(core.Style{Padding: core.All(spaceLG), Gap: spaceMD}),
		Children: bodyChildren,
	}
}

func (a *App) previewContentNode(cx *core.Scope, c clip.Clip) core.Node {
	switch c.Kind {
	case clip.KindText:
		return a.previewTextNode(cx, c)
	case clip.KindLink:
		return a.previewLinkNode(cx, c)
	case clip.KindColor:
		stage := core.Scroll{
			Style:    ui.FillRest,
			Children: []core.Node{a.colorPreviewNode(cx, c)},
		}
		return previewScaffold(nil, nil, stage)
	case clip.KindImage:
		return a.previewImageNode(cx, c)
	case clip.KindVideo:
		return a.previewVideoNode(cx, c)
	case clip.KindAudio:
		return a.previewAudioNode(cx, c)
	case clip.KindFile:
		return a.previewFileNode(cx, c)
	default:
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
		children := []core.Node{
			core.Text{Content: bodyText, Style: typeBody},
		}
		if actions := a.mediaActionsNode(cx, c); actions != nil {
			children = append(children, actions)
		}
		return core.Scroll{
			Style:    ui.FillRest,
			Children: []core.Node{core.View{Style: core.Style{Gap: spaceSM}, Children: children}},
		}
	}
}

func (a *App) previewTextNode(cx *core.Scope, c clip.Clip) core.Node {
	text := c.Text
	stage := previewStageCard(core.DesktopViewProps{WindowDrag: core.WindowDragOff}, core.Edges{}, ui.FillRest,
		core.Scroll{
			Style: ui.FillRest,
			Children: []core.Node{
				core.View{
					Style: core.Style{Width: core.Pct(100), AlignItems: core.AlignCenter, Padding: core.All(spaceLG)},
					Children: []core.Node{
						core.View{
							Selectable: true,
							Desktop:    core.DesktopViewProps{WindowDrag: core.WindowDragOff},
							Style:      core.Style{Width: core.Pct(100), MaxWidth: core.Pt(760)},
							Children: []core.Node{
								core.Text{
									TestID:     "preview-text",
									Content:    text,
									Selectable: core.SelectableOn,
									Style:      typeBody,
								},
							},
						},
					},
				},
			},
		},
	)
	return previewScaffold(nil, nil, stage)
}

func (a *App) previewLinkNode(cx *core.Scope, c clip.Clip) core.Node {
	linkURL := c.URL
	if linkURL == "" {
		linkURL = c.Text
	}
	stage := core.Scroll{
		Style: ui.FillRest,
		Children: []core.Node{
			previewStageCard(core.DesktopViewProps{WindowDrag: core.WindowDragOff}, core.All(spaceLG), core.Style{Gap: spaceSM},
				ui.Link{
					TestID: "preview-link",
					Text:   linkURL,
					Href:   linkURL,
					Style:  typeBody,
				},
			),
		},
	}
	rightActions := []core.Node{
		ui.Button{
			TestID:   "preview-open-link",
			TextFunc: func() string { return locales.PreviewOpenLink(cx) },
			Icon:     lucide.ExternalLink,
			Variant:  ui.ButtonOutline,
			OnPress: func() {
				cx.OpenURL(linkURL, nil)
			},
		},
	}
	return previewScaffold(nil, rightActions, stage)
}

func (a *App) previewImageNode(cx *core.Scope, c clip.Clip) core.Node {
	clipID := c.ID
	imgPath := a.media.displayPath(c)
	initialBlocks := c.OCRBlocks
	liveTextOn := a.preview.liveTextOn
	selectedOverlayText := core.NewSignal(cx, "")
	viewW := core.NewSignal[float64](cx, 0)
	viewH := core.NewSignal[float64](cx, 0)

	cx.OnKeyWith("mod+c", core.KeyOptions{When: core.KeyAuto}, func() {
		if sel := selectedOverlayText.GetUntracked(); sel != "" {
			a.copyTextDirect(cx, sel)
		}
	})

	stageSize := func() (float64, float64) {
		scale := float64(a.preview.zoomPercent()) / 100.0
		baseW, baseH := previewImageBaseW, previewImageBaseH
		if vw, vh := viewW.Get(), viewH.Get(); vw > 0 && vh > 0 {
			baseW, baseH = vw, vh
		}
		boxW, boxH := baseW*scale, baseH*scale
		if a.media != nil {
			if imgW, imgH, ok := a.media.imageDims(imgPath); ok {
				return fittedPreviewImageSize(imgW, imgH, boxW, boxH)
			}
		}
		return boxW, boxH
	}
	stageSizeUntracked := func() (float64, float64, float64, float64) {
		scale := float64(clampZoom(a.preview.zoomPct.GetUntracked())) / 100.0
		vw, vh := viewW.GetUntracked(), viewH.GetUntracked()
		baseW, baseH := previewImageBaseW, previewImageBaseH
		if vw > 0 && vh > 0 {
			baseW, baseH = vw, vh
		}
		boxW, boxH := baseW*scale, baseH*scale
		if a.media != nil {
			if imgW, imgH, ok := a.media.imageDims(imgPath); ok {
				fw, fh := fittedPreviewImageSize(imgW, imgH, boxW, boxH)
				return fw, fh, vw, vh
			}
		}
		return boxW, boxH, vw, vh
	}

	toolbarLeft := []core.Node{
		ui.IconButton{
			TestID:    "preview-zoom-out",
			Icon:      lucide.ZoomOut,
			LabelFunc: func() string { return locales.PreviewZoomOut(cx) },
			Variant:   ui.IconButtonGhost,
			Size:      28,
			IconSize:  14,
			Disabled:  func() bool { return a.preview.zoomPercent() <= imageZoomMin },
			OnPress: func() {
				a.preview.stepZoom(-1)
				fw, fh, vw, vh := stageSizeUntracked()
				a.preview.clampCurrentPanFor(fw, fh, vw, vh)
			},
		},
		core.Text{
			TestID:      "preview-zoom-level",
			ContentFunc: func() string { return fmt.Sprintf("%d%%", a.preview.zoomPercent()) },
			Style:       typeCaption.Merge(core.Style{MinWidth: core.Pt(42), TextAlign: core.TextAlignCenter, Color: core.ColorTextMuted}),
		},
		ui.IconButton{
			TestID:    "preview-zoom-in",
			Icon:      lucide.ZoomIn,
			LabelFunc: func() string { return locales.PreviewZoomIn(cx) },
			Variant:   ui.IconButtonGhost,
			Size:      28,
			IconSize:  14,
			Disabled:  func() bool { return a.preview.zoomPercent() >= imageZoomMax },
			OnPress: func() {
				a.preview.stepZoom(1)
				fw, fh, vw, vh := stageSizeUntracked()
				a.preview.clampCurrentPanFor(fw, fh, vw, vh)
			},
		},
		ui.Button{
			TestID:   "preview-zoom-reset",
			TextFunc: func() string { return locales.PreviewZoomReset(cx) },
			Variant:  ui.ButtonGhost,
			Disabled: func() bool {
				return a.preview.zoomPercent() == imageZoomDefault && a.preview.panX.Get() == 0 && a.preview.panY.Get() == 0
			},
			OnPress: a.preview.resetZoom,
		},
	}
	toolbarRight := []core.Node{
		core.Show{
			When: func() bool { return selectedOverlayText.Get() != "" },
			Then: func(cx *core.Scope) core.Node {
				return ui.Button{
					TestID:   "preview-ocr-copy-selection",
					TextFunc: func() string { return locales.PreviewCopySelection(cx) },
					Icon:     lucide.Copy,
					Variant:  ui.ButtonGhost,
					OnPress: func() {
						a.copyTextDirect(cx, selectedOverlayText.GetUntracked())
					},
				}
			},
		},
		core.Show{
			When: func() bool { return len(a.clipOCRBlocks(clipID, initialBlocks)) > 0 || a.hasStructuredOCR() },
			Then: func(cx *core.Scope) core.Node {
				return ui.Tooltip{
					Placement: core.PlaceBottom,
					TextFunc:  func() string { return locales.PreviewLiveTextTooltip(cx) },
					Trigger: core.Dynamic(func(cx *core.Scope) core.Node {
						variant := ui.ButtonOutline
						if liveTextOn.Get() {
							variant = ui.ButtonPrimary
						}
						return ui.Button{
							TestID:   "preview-live-text-toggle",
							Icon:     lucide.ScanText,
							TextFunc: func() string { return locales.PreviewLiveText(cx) },
							Variant:  variant,
							OnPress: func() {
								next := !liveTextOn.GetUntracked()
								liveTextOn.Set(next)
								if next {
									if len(a.clipOCRBlocks(clipID, initialBlocks)) == 0 && a.hasOCR() {
										a.enqueueOCR(clipID, true)
									}
								} else {
									selectedOverlayText.Set("")
								}
							},
						}
					}),
				}
			},
		},
	}
	if openBtn := a.previewOpenActionNode(cx, c); openBtn != nil {
		toolbarRight = append(toolbarRight, openBtn)
	}

	panning := core.NewSignal(cx, false)

	stage := core.View{
		TestID: "preview-image-stage",
		Style:  core.Style{Position: core.Relative, FlexShrink: core.NoShrink},
		StyleFunc: func() core.Style {
			fitW, fitH := stageSize()
			return core.Style{
				Width:  core.Pt(core.Points(fitW)),
				Height: core.Pt(core.Points(fitH)),
			}
		},
		Children: []core.Node{
			core.Image{
				TestID:     "preview-image",
				Source:     a.clipImageSource(c),
				ResizeMode: core.Contain,
				StyleFunc: func() core.Style {
					return core.Style{
						Width:  core.Pct(100),
						Height: core.Pct(100),
						Transform: core.Transform{
							TranslateX: a.preview.panX.Get(),
							TranslateY: a.preview.panY.Get(),
						},
					}
				},
			},
			core.Dynamic(func(cx *core.Scope) core.Node {
				if !liveTextOn.Get() {
					return nil
				}
				blocks, rowIdx := clip.OrderOCRBlocks(a.clipOCRBlocks(clipID, initialBlocks))
				if len(blocks) == 0 {
					return nil
				}
				blockRefs := make([]core.Ref, len(blocks))
				rowCount := 0
				for _, ri := range rowIdx {
					if ri+1 > rowCount {
						rowCount = ri + 1
					}
				}
				var stopClear func() bool
				onOverlaySelection := func(sel core.TextSelection) {
					formatted := formatLiveTextSelection(sel, blocks, rowIdx, blockRefs)
					if formatted != "" {
						if stopClear != nil {
							stopClear()
							stopClear = nil
						}
						selectedOverlayText.Set(formatted)
						return
					}
					if a.root != nil && !a.root.Disposed() {
						if stopClear != nil {
							stopClear()
						}
						a.root.Run(func() {
							stopClear = a.root.AfterFunc(150*time.Millisecond, func() {
								stopClear = nil
								selectedOverlayText.Set("")
							})
						})
					} else {
						selectedOverlayText.Set("")
					}
				}
				rowBoundsAt := func(fitH float64) (minTop, maxBottom []float64) {
					minTop = make([]float64, rowCount)
					maxBottom = make([]float64, rowCount)
					has := make([]bool, rowCount)
					for i, b := range blocks {
						ri := rowIdx[i]
						t := b.Y * fitH
						bt := (b.Y + b.Height) * fitH
						if !has[ri] {
							minTop[ri], maxBottom[ri], has[ri] = t, bt, true
							continue
						}
						if t < minTop[ri] {
							minTop[ri] = t
						}
						if bt > maxBottom[ri] {
							maxBottom[ri] = bt
						}
					}
					return minTop, maxBottom
				}
				blockNodes := make([]core.Node, 0, len(blocks))
				for i, blk := range blocks {
					b := blk
					ri := rowIdx[i]
					ref := &blockRefs[i]
					blockNodes = append(blockNodes, core.View{
						TestID:        fmt.Sprintf("preview-ocr-box-%d", i),
						PointerEvents: core.PointerEventsOn,
						Desktop:       core.DesktopViewProps{WindowDrag: core.WindowDragOff},
						Style: core.Style{
							Position:       core.Absolute,
							CornerRadius:   radiusChip,
							BorderCurve:    core.BorderCurveContinuous,
							Borders:        core.Edges{Top: 1, Right: 1, Bottom: 1, Left: 1},
							Padding:        core.Symmetric(0, spaceMicro),
							JustifyContent: core.JustifyCenter,
							Overflow:       core.Hidden,
							Cursor:         core.CursorText,
						},
						StyleFunc: func() core.Style {
							fitW, fitH := stageSize()
							const (
								padX = 2.0
								padY = 1.0
							)
							rowTops, rowBottoms := rowBoundsAt(fitH)
							left := b.X*fitW - padX
							if left < 0 {
								left = 0
							}
							top := b.Y*fitH - padY
							if top < 0 {
								top = 0
							}
							right := (b.X+b.Width)*fitW + padX
							if right > fitW {
								right = fitW
							}
							bottom := (b.Y+b.Height)*fitH + padY
							if bottom > fitH {
								bottom = fitH
							}
							// Prevent padding/min-height from overlapping adjacent visual rows so
							// NSGo's native SelectionModel keeps '\n' between stacked lines.
							if ri > 0 {
								mid := (rowBottoms[ri-1] + rowTops[ri]) / 2
								if top < mid {
									top = mid
								}
							}
							if ri+1 < rowCount {
								mid := (rowBottoms[ri] + rowTops[ri+1]) / 2
								if bottom > mid {
									bottom = mid
								}
							}
							w := right - left
							if w < 12 {
								w = 12
							}
							h := bottom - top
							if h < 14 {
								extra := 14 - h
								topLimit := 0.0
								if ri > 0 {
									topLimit = (rowBottoms[ri-1] + rowTops[ri]) / 2
								}
								bottomLimit := fitH
								if ri+1 < rowCount {
									bottomLimit = (rowBottoms[ri] + rowTops[ri+1]) / 2
								}
								growTop := math.Min(extra/2, math.Max(0, top-topLimit))
								growBot := math.Min(extra-growTop, math.Max(0, bottomLimit-bottom))
								top -= growTop
								bottom += growBot
								h = bottom - top
								if h < 1 {
									h = 1
								}
							}
							return core.Style{
								Left:        core.Pt(core.Points(left)),
								Top:         core.Pt(core.Points(top)),
								Width:       core.Pt(core.Points(w)),
								Height:      core.Pt(core.Points(h)),
								Background:  core.ColorSurface.Faded(0.88),
								BorderColor: core.ColorAccent.Faded(0.32),
								Hover: &core.Style{
									Background:  core.ColorSurface.Faded(0.94),
									BorderColor: core.ColorAccent.Faded(0.60),
								},
							}
						},
						Children: []core.Node{
							core.Text{
								TestID:               fmt.Sprintf("preview-ocr-block-%d", i),
								Ref:                  ref,
								Content:              b.Text,
								Selectable:           core.SelectableOn,
								MaxLines:             1,
								AdjustsFontSizeToFit: true,
								MinimumFontScale:     0.30,
								StyleFunc: func() core.Style {
									_, fitH := stageSize()
									rawH := b.Height * fitH
									// Clamp line height and font size to the actual box height so dense
									// rows stay legible without overflowing vertically out of their chip.
									boxH := rawH
									if ri > 0 || ri+1 < rowCount {
										rowTops, rowBottoms := rowBoundsAt(fitH)
										topLimit := 0.0
										if ri > 0 {
											topLimit = (rowBottoms[ri-1] + rowTops[ri]) / 2
										}
										bottomLimit := fitH
										if ri+1 < rowCount {
											bottomLimit = (rowBottoms[ri] + rowTops[ri+1]) / 2
										}
										if avail := bottomLimit - topLimit; avail < boxH {
											boxH = avail
										}
									}
									lh := math.Max(4, boxH)
									fs := math.Min(rawH*0.72, lh*0.85)
									if fs < 4 {
										fs = 4
									}
									if fs > 72 {
										fs = 72
									}
									return core.Style{
										FontSize:       core.Points(fs),
										LineHeight:     core.Points(lh),
										Color:          core.ColorText,
										SelectionColor: core.ColorAccent.Faded(0.38),
										Cursor:         core.CursorText,
									}
								},
							},
						},
					})
				}
				return core.View{
					TestID:          "preview-ocr-overlay",
					Selectable:      true,
					PointerEvents:   core.PointerEventsBoxNone,
					Desktop:         core.DesktopViewProps{WindowDrag: core.WindowDragOff},
					OnTextSelection: onOverlaySelection,
					StyleFunc: func() core.Style {
						return core.Style{
							Position: core.Absolute,
							Top:      core.Pt(a.preview.panY.Get()),
							Left:     core.Pt(a.preview.panX.Get()),
							Width:    core.Pct(100),
							Height:   core.Pct(100),
						}
					},
					Children: blockNodes,
				}
			}),
		},
	}

	viewport := core.View{
		TestID:  "preview-image-viewport",
		Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOff},
		OnLayout: func(b core.Bounds) {
			w := float64(b.Size.Width) - float64(spaceSM*2)
			h := float64(b.Size.Height) - float64(spaceSM*2)
			if w > 0 && h > 0 && (math.Abs(w-viewW.GetUntracked()) > 0.5 || math.Abs(h-viewH.GetUntracked()) > 0.5) {
				viewW.Set(w)
				viewH.Set(h)
				fw, fh, vw, vh := stageSizeUntracked()
				a.preview.clampCurrentPanFor(fw, fh, vw, vh)
			}
		},
		Style: ui.FillRest.Merge(core.Style{
			CornerRadius:   radiusCard,
			BorderCurve:    core.BorderCurveContinuous,
			BorderWidth:    1,
			Background:     ui.ColorInset,
			BorderColor:    ui.ColorLine,
			Overflow:       core.Hidden,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Padding:        core.All(spaceSM),
			MinHeight:      core.Pt(180),
		}),
		StyleFunc: func() core.Style {
			cur := core.CursorGrab
			if panning.Get() {
				cur = core.CursorGrabbing
			}
			return core.Style{
				Cursor: cur,
			}
		},
		PanActivation: core.PanActivation{ActiveOffsetX: 1, ActiveOffsetY: 1},
		OnWheel: func(ev core.WheelEvent) bool {
			a.preview.zoomByWheel(float64(ev.Delta.Y))
			fw, fh, vw, vh := stageSizeUntracked()
			a.preview.clampCurrentPanFor(fw, fh, vw, vh)
			return true
		},
		OnPan: func(ev core.PanEvent) {
			switch ev.Phase {
			case core.GestureBegan:
				panning.Set(true)
			case core.GestureEnded, core.GestureCancelled:
				panning.Set(false)
			}
			fw, fh, vw, vh := stageSizeUntracked()
			a.preview.handlePanFor(ev, fw, fh, vw, vh)
		},
		Children: []core.Node{stage},
	}

	stageOrMissing := core.Dynamic(func(cx *core.Scope) core.Node {
		if a.media != nil && a.media.isPathMissing(imgPath) {
			return a.previewMissingFileCard(cx, c, "preview-image-missing", lucide.ImageOff, false)
		}
		return viewport
	})

	return previewScaffold(toolbarLeft, toolbarRight, stageOrMissing, a.previewOCRCard(cx, c))
}

// previewOCRCard renders OCR Text, status, copy, and re-recognition controls for Image Clips.
func (a *App) previewOCRCard(cx *core.Scope, c clip.Clip) core.Node {
	return a.ocrCardNode(cx, c, ocrCardIDs{
		card:            "preview-ocr-card",
		text:            "preview-ocr-text",
		status:          "preview-ocr-status",
		copyBtn:         "preview-ocr-copy",
		rerecognize:     "preview-ocr-rerecognize",
		maxHeight:       core.Pt(260),
		scrollMaxHeight: core.Pt(200),
	})
}

// previewVideoNode renders inline video playback with explicit failure handling.
// Root cause (#33): on NSGo v0.8.0 (Windows Media Foundation), decode/source
// errors surfaced only via core.Video.OnError (previously unwired, leaving an
// empty black box), and DragFiles on the native video wrapper intercepted
// pointer drags on the control bar and scrubber.
func (a *App) previewVideoNode(cx *core.Scope, c clip.Clip) core.Node {
	videoErr := core.NewSignal(cx, "")
	path := c.FilePath
	videoClip := c
	stage := core.View{
		Style: ui.FillRest.Merge(core.Style{MinHeight: core.Pt(180)}),
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				if a.media != nil && a.media.isPathMissing(path) {
					return a.previewMissingFileCard(cx, videoClip, "preview-video-missing", lucide.Film, true)
				}
				if videoErr.Get() != "" {
					return previewStageCard(core.DesktopViewProps{WindowDrag: core.WindowDragOff}, core.All(spaceXL), ui.FillRest.Merge(core.Style{
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Gap:            spaceSM,
						MinHeight:      core.Pt(180),
					}),
						a.fallbackFileIconNode(videoClip, lucide.Film, 40, 24, "preview-video-error-icon"),
						core.Text{
							TestID:      "preview-video-error",
							ContentFunc: func() string { return locales.PreviewVideoError(cx) },
							Style:       typeBody.Merge(core.Style{Color: core.ColorTextMuted, TextAlign: core.TextAlignCenter}),
						},
						ui.Button{
							TestID:   "preview-video-open-external",
							TextFunc: func() string { return locales.ActionOpenFile(cx) },
							Icon:     lucide.ExternalLink,
							Variant:  ui.ButtonOutline,
							OnPress: func() {
								a.openClipFile(cx, videoClip)
							},
						},
					)
				}
				// Use WindowDragOff instead of dragFilesProps so pointer drags on
				// the native video control bar and scrubber are never intercepted.
				return previewStageCard(core.DesktopViewProps{WindowDrag: core.WindowDragOff}, core.Edges{}, ui.FillRest.Merge(core.Style{MinHeight: core.Pt(180)}),
					core.Video{
						TestID:     "preview-video",
						Source:     path,
						Paused:     true,
						Controls:   true,
						ResizeMode: core.Contain,
						Style: core.Style{
							Width:    core.Pct(100),
							Height:   core.Pct(100),
							FlexGrow: 1,
						},
						OnError: func(err error) {
							if a.media != nil {
								a.media.recheckPath(path)
							}
							if err != nil && strings.TrimSpace(err.Error()) != "" {
								videoErr.Set(err.Error())
							} else {
								videoErr.Set(locales.PreviewVideoError(cx))
							}
						},
					},
				)
			}),
		},
	}
	var rightActions []core.Node
	if openBtn := a.previewOpenActionNode(cx, c); openBtn != nil {
		rightActions = append(rightActions, openBtn)
	}
	return previewScaffold(nil, rightActions, stage)
}

func (a *App) previewAudioNode(cx *core.Scope, c clip.Clip) core.Node {
	playerCard := previewStageCard(a.media.dragFilesProps(c), core.All(spaceXL), core.Style{Gap: spaceSM},
		core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: spaceSM},
			Children: []core.Node{
				core.Dynamic(func(cx *core.Scope) core.Node {
					playing := a.preview.audioPlaying.Get()
					icon := lucide.Play
					labelFn := locales.PreviewAudioPlay
					if playing {
						icon = lucide.Pause
						labelFn = locales.PreviewAudioPause
					}
					return ui.Button{
						TestID:   "preview-audio-toggle",
						TextFunc: func() string { return labelFn(cx) },
						Icon:     icon,
						Variant:  ui.ButtonPrimary,
						Disabled: func() bool { return !cx.Env().CanPlayAudio() },
						OnPress: func() {
							a.preview.toggleAudio(cx, c)
						},
					}
				}),
				core.Text{
					TestID: "preview-audio-time",
					ContentFunc: func() string {
						return formatPlaybackDuration(a.preview.audioPos.Get()) + " / " + formatPlaybackDuration(a.preview.audioDur.Get())
					},
					Style: typeCaption.Merge(core.Style{Color: core.ColorTextMuted}),
				},
			},
		},
		core.Show{
			When: func() bool {
				return !cx.Env().CanPlayAudio() || a.preview.audioErr.Get() != ""
			},
			Then: func(cx *core.Scope) core.Node {
				return core.Text{
					TestID: "preview-audio-error",
					ContentFunc: func() string {
						if !cx.Env().CanPlayAudio() {
							return locales.PreviewAudioUnavailable(cx)
						}
						if msg := a.preview.audioErr.Get(); msg != "" {
							return msg
						}
						return locales.PreviewAudioError(cx)
					},
					Style: typeCaption.Merge(core.Style{Color: core.ColorWarning}),
				}
			},
		},
	)
	if v, ok := playerCard.(core.View); ok {
		v.TestID = "preview-audio-card"
		playerCard = v
	}

	stage := core.Scroll{
		Style: ui.FillRest,
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				if c.FilePath != "" && a.media != nil && a.media.isPathMissing(c.FilePath) {
					return a.previewMissingFileCard(cx, c, "preview-audio-missing", lucide.AudioLines, false)
				}
				return playerCard
			}),
		},
	}
	var rightActions []core.Node
	if openBtn := a.previewOpenActionNode(cx, c); openBtn != nil {
		rightActions = append(rightActions, openBtn)
	}
	return previewScaffold(nil, rightActions, stage)
}

func (a *App) canQuickLook(cx *core.Scope) bool {
	if a.preview != nil && a.preview.quickLookFn != nil {
		return true
	}
	return desktop.CanQuickLook(cx)
}

func (a *App) quickLookFile(cx *core.Scope, path string) bool {
	if path == "" {
		return false
	}
	if a.preview != nil && a.preview.quickLookFn != nil {
		return a.preview.quickLookFn(cx, path)
	}
	return desktop.QuickLook(cx, []string{path}, 0)
}

func (a *App) previewFileNode(cx *core.Scope, c clip.Clip) core.Node {
	fileLabel := c.FileName
	if fileLabel == "" {
		fileLabel = c.FilePath
	}
	fileCard := previewStageCard(a.media.dragFilesProps(c), core.All(spaceXL), core.Style{AlignItems: core.AlignCenter, Gap: spaceSM},
		core.Icon{
			SVG:   lucide.File(),
			Style: core.Style{Width: core.Pt(40), Height: core.Pt(40), Color: core.ColorTextMuted},
		},
		core.Text{
			TestID:     "preview-file-name",
			Content:    fileLabel,
			Selectable: core.SelectableOn,
			Style:      typeBody,
		},
	)
	if v, ok := fileCard.(core.View); ok {
		v.TestID = "preview-file-card"
		fileCard = v
	}

	stage := core.Scroll{
		Style: ui.FillRest,
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				if c.FilePath != "" && a.media != nil && a.media.isPathMissing(c.FilePath) {
					return a.previewMissingFileCard(cx, c, "preview-file-missing", lucide.FileX, false)
				}
				return fileCard
			}),
		},
	}
	rightActions := make([]core.Node, 0, 2)
	if c.FilePath != "" && a.canQuickLook(cx) {
		path := c.FilePath
		rightActions = append(rightActions, ui.Button{
			TestID:   "action-quick-look",
			TextFunc: func() string { return locales.PreviewQuickLook(cx) },
			Icon:     lucide.Eye,
			Variant:  ui.ButtonOutline,
			OnPress: func() {
				a.quickLookFile(cx, path)
			},
		})
	}
	if openBtn := a.previewOpenActionNode(cx, c); openBtn != nil {
		rightActions = append(rightActions, openBtn)
	}
	return previewScaffold(nil, rightActions, stage)
}
