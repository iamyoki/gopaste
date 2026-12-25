package ui

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"gopaste/internal/domain/clip"
	"gopaste/internal/locales"
)

const (
	imageZoomMin      = 50
	imageZoomMax      = 400
	imageZoomDefault  = 100
	previewImageBaseW = 720.0
	previewImageBaseH = 440.0
)

var imageZoomLevels = []int{50, 75, 100, 150, 200, 300, 400}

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

	pendingPreviewW int
	pendingPreviewH int
	stopPreviewSave func() bool
	backfilledOCR   map[string]bool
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

func (p *previewState) releaseAudio() {
	if p == nil {
		return
	}
	if p.audioScope != nil {
		scope := p.audioScope
		p.audioScope = nil
		p.audioPlayer = nil
		p.audioClipID = ""
		scope.Dispose()
	} else if p.audioPlayer != nil {
		p.audioPlayer.Close()
		p.audioPlayer = nil
		p.audioClipID = ""
	}
	if p.audioPlaying != nil && p.audioPlaying.GetUntracked() {
		p.audioPlaying.Set(false)
	}
	if p.audioPos != nil && p.audioPos.GetUntracked() != 0 {
		p.audioPos.Set(0)
	}
	if p.audioDur != nil && p.audioDur.GetUntracked() != 0 {
		p.audioDur.Set(0)
	}
	if p.audioErr != nil && p.audioErr.GetUntracked() != "" {
		p.audioErr.Set("")
	}
}

func (p *previewState) ensureAudioPlayer(cx *core.Scope, clipID, filePath string) *audio.Player {
	if p == nil || p.root == nil || filePath == "" {
		return nil
	}
	if !cx.Env().CanPlayAudio() {
		p.audioErr.Set(locales.PreviewAudioUnavailable(cx))
		return nil
	}
	if p.audioClipID == clipID && p.audioPlayer != nil {
		return p.audioPlayer
	}
	p.releaseAudio()
	var scope *core.Scope
	var player *audio.Player
	p.root.Run(func() {
		scope = p.root.Child()
		player = audio.NewPlayer(scope, audio.Source{URI: filePath}, audio.PlayerOptions{
			ProgressInterval: 200 * time.Millisecond,
			OnLoad: func(dur time.Duration) {
				if p.audioPlayer == player {
					p.audioDur.Set(dur)
				}
			},
			OnProgress: func(pos, dur time.Duration) {
				if p.audioPlayer == player {
					p.audioPos.Set(pos)
					if dur > 0 {
						p.audioDur.Set(dur)
					}
				}
			},
			OnPause: func(core.AudioPauseReason) {
				if p.audioPlayer == player {
					p.audioPlaying.Set(false)
				}
			},
			OnEnd: func() {
				if p.audioPlayer == player {
					p.audioPlaying.Set(false)
					p.audioPos.Set(0)
				}
			},
			OnError: func(err error) {
				if p.audioPlayer == player {
					p.audioPlaying.Set(false)
					msg := locales.PreviewAudioError(p.root)
					if err != nil && err.Error() != "" {
						msg = err.Error()
					}
					p.audioErr.Set(msg)
				}
			},
		})
	})
	p.audioScope = scope
	p.audioPlayer = player
	p.audioClipID = clipID
	return player
}

func (p *previewState) preloadAudio(cx *core.Scope, clipID, filePath string) {
	if p == nil || filePath == "" || !cx.Env().CanPlayAudio() {
		return
	}
	if p.audioClipID == clipID && p.audioPlayer != nil {
		return
	}
	if player := p.ensureAudioPlayer(cx, clipID, filePath); player != nil {
		player.Preload()
	}
}

func (p *previewState) toggleAudio(cx *core.Scope, c clip.Clip) {
	player := p.ensureAudioPlayer(cx, c.ID, c.FilePath)
	if player == nil {
		return
	}

	if p.audioPlaying.GetUntracked() {
		player.Pause()
		p.audioPlaying.Set(false)
		return
	}
	p.audioErr.Set("")
	player.Play(func(err error) {
		if p.audioPlayer != player {
			return
		}
		if err != nil {
			p.audioPlaying.Set(false)
			msg := locales.PreviewAudioError(p.root)
			if err.Error() != "" {
				msg = err.Error()
			}
			p.audioErr.Set(msg)
			return
		}
		p.audioPlaying.Set(true)
	})
}

func (p *previewState) zoomPercent() int {
	if p == nil || p.zoomPct == nil {
		return imageZoomDefault
	}
	return clampZoom(p.zoomPct.Get())
}

func clampZoom(pct int) int {
	if pct < imageZoomMin {
		return imageZoomMin
	}
	if pct > imageZoomMax {
		return imageZoomMax
	}
	return pct
}

func clampPanOffset(x, y core.Points, zoomPct int) (core.Points, core.Points) {
	if zoomPct <= imageZoomDefault {
		const basePan core.Points = 200
		return clampPt(x, -basePan, basePan), clampPt(y, -basePan, basePan)
	}
	scale := float64(zoomPct) / 100.0
	maxX := core.Points(previewImageBaseW * (scale - 1.0) / 2.0)
	maxY := core.Points(previewImageBaseH * (scale - 1.0) / 2.0)
	if maxX < 200 {
		maxX = 200
	}
	if maxY < 200 {
		maxY = 200
	}
	return clampPt(x, -maxX, maxX), clampPt(y, -maxY, maxY)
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
	for i := len(imageZoomLevels) - 1; i >= 0; i-- {
		if imageZoomLevels[i] < cur {
			p.zoomPct.Set(imageZoomLevels[i])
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

func (p *previewState) handlePan(ev core.PanEvent) {
	if p == nil || p.panX == nil || p.panY == nil || p.zoomPct == nil {
		return
	}
	zoom := clampZoom(p.zoomPct.GetUntracked())
	switch ev.Phase {
	case core.GestureBegan:
		p.panStartX = p.panX.GetUntracked()
		p.panStartY = p.panY.GetUntracked()
		nx, ny := clampPanOffset(p.panStartX+ev.Translation.X, p.panStartY+ev.Translation.Y, zoom)
		p.panX.Set(nx)
		p.panY.Set(ny)
	case core.GestureChanged, core.GestureEnded:
		nx, ny := clampPanOffset(p.panStartX+ev.Translation.X, p.panStartY+ev.Translation.Y, zoom)
		p.panX.Set(nx)
		p.panY.Set(ny)
	}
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

func (a *App) openPreviewPanel() {
	if a.previewPanel == nil {
		return
	}
	a.previewOpen.Set(true)
	a.previewPanel.Show()
	a.previewPanel.Focus()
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

func (a *App) flushPreviewSize() {
	if a == nil || a.preview == nil {
		return
	}
	p := a.preview
	if p.stopPreviewSave != nil {
		p.stopPreviewSave()
		p.stopPreviewSave = nil
	}
	w, h := p.pendingPreviewW, p.pendingPreviewH
	p.pendingPreviewW = 0
	p.pendingPreviewH = 0
	if w < clip.MinPreviewWidth || h < clip.MinPreviewHeight || a.settings == nil {
		return
	}
	latest := a.settings.prefs.GetUntracked()
	lw, lh := latest.PreviewSize()
	if w == lw && h == lh {
		return
	}
	latest.PreviewWidth = w
	latest.PreviewHeight = h
	a.settings.prefs.Set(latest)
	a.persistSettingsAsync(latest)
}

func (a *App) closePreviewPanelWithFocus(restoreFocus bool) {
	a.flushPreviewSize()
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
	if restoreFocus && a.mainPanel != nil && a.root != nil && core.Untracked(a.root, a.mainPanel.Visible) {
		a.mainPanel.Focus()
	}
}

func (a *App) previewPanelView(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	cx.OnKeyWith("space", core.KeyOptions{When: core.KeyAuto}, a.closePreviewPanel)
	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, a.closePreviewPanel)
	cx.Effect(func() {
		_ = desktop.TitleBar(cx)
		desktop.SetWindowControls(cx, desktop.WindowControls{Hidden: true})
	})
	cx.AfterFunc(0, func() {
		desktop.SetWindowControls(cx, desktop.WindowControls{Hidden: true})
	})
	cx.Cleanup(func() {
		a.flushPreviewSize()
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

	// Remember Preview Panel size when the user resizes the window (ignoring maximized/minimized).
	// Pending dimensions are flushed on close/cleanup so rapid closes never drop the latest resize.
	cx.Effect(func() {
		if a.settings == nil || !a.previewOpen.Get() {
			return
		}
		if desktop.Maximized(cx) || desktop.Minimized(cx) {
			return
		}
		frame := desktop.Frame(cx)
		w, h := int(math.Round(float64(frame.Width))), int(math.Round(float64(frame.Height)))
		if w < clip.MinPreviewWidth || h < clip.MinPreviewHeight {
			return
		}
		cur := a.settings.prefs.GetUntracked()
		curW, curH := cur.PreviewSize()
		if w == curW && h == curH {
			return
		}
		if a.preview.stopPreviewSave != nil {
			a.preview.stopPreviewSave()
			a.preview.stopPreviewSave = nil
		}
		a.preview.pendingPreviewW = w
		a.preview.pendingPreviewH = h
		a.preview.stopPreviewSave = cx.AfterFunc(250*time.Millisecond, func() {
			a.preview.stopPreviewSave = nil
			a.flushPreviewSize()
		})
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
			Padding:        core.Symmetric(0, 12),
			Gap:            8,
			Borders:        core.Edges{Bottom: 1},
			FlexShrink:     core.NoShrink,
		},
		StyleFunc: func() core.Style {
			return core.Style{BorderColor: colors.Line()}
		},
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				key := selectedKey.Get()
				if !key.ok {
					return core.Text{
						ContentFunc: func() string { return locales.PreviewTitle(cx) },
						Role:        core.RoleHeader,
						Style:       ui.TypeLabel,
					}
				}
				return hstack(core.Style{Gap: 6, FlexGrow: 1, MinWidth: core.Pt(0)},
					core.Icon{
						SVG:       kindIcon(key.kind)(),
						Style:     core.Style{Width: core.Pt(14), Height: core.Pt(14), FlexShrink: core.NoShrink},
						StyleFunc: func() core.Style { return core.Style{Color: kindTint(cx, colors, key.kind)} },
					},
					core.Text{
						TestID:      "preview-header-title",
						ContentFunc: func() string { return previewHeaderTitle(cx, key.kind, key.fileName, key.url) },
						MaxLines:    1,
						Role:        core.RoleHeader,
						Style:       ui.TypeLabel.Merge(core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}),
					},
				)
			}),
			core.View{
				Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOff},
				Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, FlexShrink: core.NoShrink},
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
			FlexGrow: 1,
			MinWidth: core.Pt(0),
		},
		StyleFunc: func() core.Style {
			return core.Style{
				Color: colors.Text(),
			}
		},
		Children: []core.Node{
			header,
			core.View{
				Style: core.Style{
					FlexGrow:  1,
					MinHeight: core.Pt(0),
					Padding:   core.All(16),
					Gap:       12,
				},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						key := selectedKey.Get()
						if !key.ok {
							return core.Text{
								ContentFunc: func() string { return locales.EmptyHistory(cx) },
								Style:       ui.TypeBody,
							}
						}
						c, ok := a.SelectedClip()
						if !ok || c.ID != key.id {
							return core.Text{
								ContentFunc: func() string { return locales.EmptyHistory(cx) },
								Style:       ui.TypeBody,
							}
						}
						return a.previewContentNode(cx, c)
					}),
				},
			},
		},
	}
}

func previewHeaderTitle(cx *core.Scope, kind clip.Kind, fileName, rawURL string) string {
	if fileName != "" {
		return fileName
	}
	if kind == clip.KindLink && rawURL != "" {
		return rawURL
	}
	if badge := kindBadgeLabel(cx, kind); badge != "" {
		return badge
	}
	return locales.PreviewTitle(cx)
}

func (a *App) copyTextDirect(cx *core.Scope, text string) {
	if text == "" {
		return
	}
	if a.clipboard != nil {
		_ = a.clipboard.WriteText(context.Background(), text)
		return
	}
	cx.SetClipboard(text)
}

func (a *App) previewContentNode(cx *core.Scope, c clip.Clip) core.Node {
	switch c.Kind {
	case clip.KindText:
		return a.previewTextNode(cx, c)
	case clip.KindLink:
		return a.previewLinkNode(cx, c)
	case clip.KindColor:
		return core.Scroll{
			Style:    ui.FillRest,
			Children: []core.Node{a.colorDetailNode(cx, c)},
		}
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
			core.Text{Content: bodyText, Style: ui.TypeBody},
		}
		if actions := mediaActionsNode(cx, c); actions != nil {
			children = append(children, actions)
		}
		return core.Scroll{
			Style:    ui.FillRest,
			Children: []core.Node{core.View{Style: core.Style{Gap: 10}, Children: children}},
		}
	}
}

func (a *App) previewTextNode(cx *core.Scope, c clip.Clip) core.Node {
	text := c.Text
	return core.View{
		Style: ui.FillRest.Merge(core.Style{Gap: 10}),
		Children: []core.Node{
			core.Scroll{
				Style: ui.FillRest,
				Children: []core.Node{
					core.Text{
						TestID:     "preview-text",
						Content:    text,
						Selectable: core.SelectableOn,
						Style:      ui.TypeBody,
					},
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, FlexShrink: core.NoShrink},
				Children: []core.Node{
					ui.Button{
						TestID:   "preview-copy-text",
						TextFunc: func() string { return locales.Copy(cx) },
						Icon:     lucide.Copy,
						Variant:  ui.ButtonGhost,
						Size:     ui.SizeSmall,
						OnPress: func() {
							a.copyTextDirect(cx, text)
						},
					},
				},
			},
		},
	}
}

func (a *App) previewLinkNode(cx *core.Scope, c clip.Clip) core.Node {
	linkURL := c.URL
	if linkURL == "" {
		linkURL = c.Text
	}
	return core.Scroll{
		Style: ui.FillRest,
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 12},
				Children: []core.Node{
					ui.Link{
						TestID: "preview-link",
						Text:   linkURL,
						Href:   linkURL,
					},
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignCenter},
						Children: []core.Node{
							ui.Button{
								TestID:   "preview-open-link",
								TextFunc: func() string { return locales.PreviewOpenLink(cx) },
								Icon:     lucide.ExternalLink,
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								OnPress: func() {
									cx.OpenURL(linkURL, nil)
								},
							},
							ui.Button{
								TestID:   "preview-copy-link",
								TextFunc: func() string { return locales.PreviewCopyLink(cx) },
								Icon:     lucide.Copy,
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								OnPress: func() {
									a.copyTextDirect(cx, linkURL)
								},
							},
						},
					},
				},
			},
		},
	}
}

func sliceUTF16(s string, start, end int) string {
	if start >= end || s == "" {
		return ""
	}
	u := utf16.Encode([]rune(s))
	if start < 0 {
		start = 0
	}
	if end > len(u) {
		end = len(u)
	}
	if start >= end {
		return ""
	}
	return string(utf16.Decode(u[start:end]))
}

func formatLiveTextSelection(sel core.TextSelection, blocks []clip.OCRBlock, rows []int, refs []core.Ref) string {
	if len(sel.Ranges) > 0 && len(blocks) > 0 && len(refs) == len(blocks) && len(rows) == len(blocks) {
		refToIdx := make(map[*core.Ref]int, len(refs))
		for i := range refs {
			refToIdx[&refs[i]] = i
		}
		var (
			rowLines  []string
			rowParts  []string
			lastRow   = -1
			matched   bool
		)
		flushRow := func() {
			if len(rowParts) == 0 {
				return
			}
			norm := clip.NormalizeOCRText(strings.Join(rowParts, " "))
			if norm != "" {
				rowLines = append(rowLines, norm)
			}
			rowParts = rowParts[:0]
		}
		for _, r := range sel.Ranges {
			if r.Ref == nil || r.End <= r.Start {
				continue
			}
			idx, ok := refToIdx[r.Ref]
			if !ok {
				continue
			}
			matched = true
			part := sliceUTF16(blocks[idx].Text, r.Start, r.End)
			if strings.TrimSpace(part) == "" {
				continue
			}
			ri := rows[idx]
			if lastRow >= 0 && ri != lastRow {
				flushRow()
			}
			lastRow = ri
			rowParts = append(rowParts, part)
		}
		flushRow()
		if matched {
			return strings.Join(rowLines, "\n")
		}
	}
	if sel.Text == "" {
		return ""
	}
	return clip.NormalizeOCRText(strings.ReplaceAll(sel.Text, "\t", " "))
}

func fittedPreviewImageSize(imgW, imgH int, boxW, boxH float64) (float64, float64) {
	if imgW <= 0 || imgH <= 0 || boxW <= 0 || boxH <= 0 {
		return boxW, boxH
	}
	iw := float64(imgW)
	ih := float64(imgH)
	scale := math.Min(boxW/iw, boxH/ih)
	return iw * scale, ih * scale
}

func (a *App) previewImageNode(cx *core.Scope, c clip.Clip) core.Node {
	colors := ui.ColorsOf(cx)
	clipID := c.ID
	mediaPath := c.MediaPath
	initialBlocks := c.OCRBlocks
	liveTextOn := a.preview.liveTextOn
	selectedOverlayText := core.NewSignal(cx, "")

	cx.OnKeyWith("mod+c", core.KeyOptions{When: core.KeyAuto}, func() {
		if sel := selectedOverlayText.GetUntracked(); sel != "" {
			a.copyTextDirect(cx, sel)
		}
	})

	stageSize := func() (float64, float64) {
		scale := float64(a.preview.zoomPercent()) / 100.0
		boxW, boxH := previewImageBaseW*scale, previewImageBaseH*scale
		if a.media != nil {
			if imgW, imgH, ok := a.media.imageDims(mediaPath); ok {
				return fittedPreviewImageSize(imgW, imgH, boxW, boxH)
			}
		}
		return boxW, boxH
	}

	zoomBar := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
		Children: []core.Node{
			ui.IconButton{
				TestID:    "preview-zoom-out",
				Icon:      lucide.ZoomOut,
				LabelFunc: func() string { return locales.PreviewZoomOut(cx) },
				Variant:   ui.IconButtonGhost,
				Size:      26,
				IconSize:  14,
				Disabled:  func() bool { return a.preview.zoomPercent() <= imageZoomMin },
				OnPress:   func() { a.preview.stepZoom(-1) },
			},
			core.Text{
				TestID:      "preview-zoom-level",
				ContentFunc: func() string { return fmt.Sprintf("%d%%", a.preview.zoomPercent()) },
				Style:       core.Style{FontSize: 12, MinWidth: core.Pt(42), TextAlign: core.TextAlignCenter},
				StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
			},
			ui.IconButton{
				TestID:    "preview-zoom-in",
				Icon:      lucide.ZoomIn,
				LabelFunc: func() string { return locales.PreviewZoomIn(cx) },
				Variant:   ui.IconButtonGhost,
				Size:      26,
				IconSize:  14,
				Disabled:  func() bool { return a.preview.zoomPercent() >= imageZoomMax },
				OnPress:   func() { a.preview.stepZoom(1) },
			},
			ui.Button{
				TestID:   "preview-zoom-reset",
				TextFunc: func() string { return locales.PreviewZoomReset(cx) },
				Variant:  ui.ButtonGhost,
				Size:     ui.SizeSmall,
				OnPress:  a.preview.resetZoom,
			},
			core.View{Style: core.Style{FlexGrow: 1}},
			core.Show{
				When: func() bool { return selectedOverlayText.Get() != "" },
				Then: func(cx *core.Scope) core.Node {
					return ui.Button{
						TestID:   "preview-ocr-copy-selection",
						TextFunc: func() string { return locales.PreviewCopySelection(cx) },
						Icon:     lucide.Copy,
						Variant:  ui.ButtonGhost,
						Size:     ui.SizeSmall,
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
								Size:     ui.SizeSmall,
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
		},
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
				Source:     core.ImageSource{URI: mediaPath},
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
							CornerRadius:   3,
							Borders:        core.Edges{Top: 1, Right: 1, Bottom: 1, Left: 1},
							Padding:        core.Symmetric(0, 3),
							JustifyContent: core.JustifyCenter,
							Overflow:       core.Hidden,
							Cursor:         core.CursorText,
						},
						StyleFunc: func() core.Style {
							fitW, fitH := stageSize()
							const (
								padX = 3.0
								padY = 1.5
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
								Background:  colors.Surface().Faded(0.92),
								BorderColor: colors.Accent().Faded(0.50),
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
								MinimumFontScale:     0.45,
								StyleFunc: func() core.Style {
									_, fitH := stageSize()
									rawH := b.Height * fitH
									fs := rawH * 0.72
									if fs < 9 {
										fs = 9
									}
									if fs > 72 {
										fs = 72
									}
									lh := rawH
									if lh < 12 {
										lh = 12
									}
									return core.Style{
										FontSize:       core.Points(fs),
										LineHeight:     core.Points(lh),
										Color:          colors.Text(),
										SelectionColor: colors.Accent().Faded(0.38),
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
		TestID:        "preview-image-viewport",
		Desktop:       core.DesktopViewProps{WindowDrag: core.WindowDragOff},
		Style:         ui.FillRest.Merge(core.Style{CornerRadius: 8, Overflow: core.Hidden, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(8), MinHeight: core.Pt(180)}),
		StyleFunc: func() core.Style {
			cur := core.CursorGrab
			if panning.Get() {
				cur = core.CursorGrabbing
			}
			return core.Style{
				Background: colors.Inset(),
				Cursor:     cur,
			}
		},
		PanActivation: core.PanActivation{ActiveOffsetX: 1, ActiveOffsetY: 1},
		OnWheel: func(ev core.WheelEvent) {
			a.preview.zoomByWheel(float64(ev.Delta.Y))
		},
		OnPan: func(ev core.PanEvent) {
			switch ev.Phase {
			case core.GestureBegan:
				panning.Set(true)
			case core.GestureEnded, core.GestureCancelled:
				panning.Set(false)
			}
			a.preview.handlePan(ev)
		},
		Children: []core.Node{stage},
	}

	children := []core.Node{zoomBar, viewport}
	if ocrCard := a.previewOCRCard(cx, c); ocrCard != nil {
		children = append(children, ocrCard)
	}
	return core.View{
		Style:    ui.FillRest.Merge(core.Style{Gap: 10}),
		Children: children,
	}
}

// previewOCRCard renders OCR Text, status, copy, and re-recognition controls for Image Clips.
func (a *App) previewOCRCard(cx *core.Scope, c clip.Clip) core.Node {
	return a.ocrCardNode(cx, c, ocrCardIDs{
		card:        "preview-ocr-card",
		text:        "preview-ocr-text",
		status:      "preview-ocr-status",
		copyBtn:     "preview-ocr-copy",
		rerecognize: "preview-ocr-rerecognize",
		maxHeight:   core.Pt(180),
	})
}

func (a *App) previewVideoNode(cx *core.Scope, c clip.Clip) core.Node {
	colors := ui.ColorsOf(cx)
	children := []core.Node{
		core.View{
			Desktop: a.media.dragFilesProps(c),
			Children: []core.Node{
				core.Video{
					TestID:     "preview-video",
					Source:     c.FilePath,
					Paused:     true,
					Controls:   true,
					ResizeMode: core.Contain,
					Style: core.Style{
						Width:        core.Pct(100),
						Height:       core.Pt(240),
						CornerRadius: 8,
					},
					StyleFunc: func() core.Style {
						return core.Style{Background: colors.Inset()}
					},
				},
			},
		},
	}
	if openBtn := previewOpenActionNode(cx, c); openBtn != nil {
		children = append(children, core.View{
			Style:    core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignCenter},
			Children: []core.Node{openBtn},
		})
	}
	if upload := a.uploadSourceFileNode(cx, c); upload != nil {
		children = append(children, upload)
	}
	return core.Scroll{
		Style:    ui.FillRest,
		Children: []core.Node{core.View{Style: core.Style{Gap: 12}, Children: children}},
	}
}

func (a *App) previewAudioNode(cx *core.Scope, c clip.Clip) core.Node {
	colors := ui.ColorsOf(cx)

	playerCard := core.View{
		TestID:  "preview-audio-card",
		Desktop: a.media.dragFilesProps(c),
		Style: core.Style{
			Padding:      core.All(14),
			CornerRadius: 8,
			Gap:          10,
		},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset()}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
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
							Size:     ui.SizeSmall,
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
						Style:     core.Style{FontSize: 12},
						StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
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
						Style:     core.Style{FontSize: 12},
						StyleFunc: func() core.Style { return core.Style{Color: colors.Warn()} },
					}
				},
			},
		},
	}

	children := []core.Node{playerCard}
	if openBtn := previewOpenActionNode(cx, c); openBtn != nil {
		children = append(children, core.View{
			Style:    core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignCenter},
			Children: []core.Node{openBtn},
		})
	}
	if upload := a.uploadSourceFileNode(cx, c); upload != nil {
		children = append(children, upload)
	}
	return core.Scroll{
		Style:    ui.FillRest,
		Children: []core.Node{core.View{Style: core.Style{Gap: 12}, Children: children}},
	}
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
	colors := ui.ColorsOf(cx)
	fileLabel := c.FileName
	if fileLabel == "" {
		fileLabel = c.FilePath
	}
	children := []core.Node{
		core.View{
			TestID:  "preview-file-card",
			Desktop: a.media.dragFilesProps(c),
			Style: core.Style{
				Padding:      core.All(24),
				CornerRadius: 10,
				AlignItems:   core.AlignCenter,
				Gap:          10,
			},
			StyleFunc: func() core.Style { return core.Style{Background: colors.Inset()} },
			Children: []core.Node{
				core.Icon{
					SVG:       lucide.File(),
					Style:     core.Style{Width: core.Pt(40), Height: core.Pt(40)},
					StyleFunc: ui.Colored(colors.Muted),
				},
				core.Text{
					TestID:     "preview-file-name",
					Content:    fileLabel,
					Selectable: core.SelectableOn,
					Style:      ui.TypeBody,
				},
			},
		},
	}
	actionRowChildren := make([]core.Node, 0, 2)
	if openBtn := previewOpenActionNode(cx, c); openBtn != nil {
		actionRowChildren = append(actionRowChildren, openBtn)
	}
	if c.FilePath != "" && a.canQuickLook(cx) {
		path := c.FilePath
		actionRowChildren = append(actionRowChildren, ui.Button{
			TestID:   "action-quick-look",
			TextFunc: func() string { return locales.PreviewQuickLook(cx) },
			Icon:     lucide.Eye,
			Variant:  ui.ButtonOutline,
			Size:     ui.SizeSmall,
			OnPress: func() {
				a.quickLookFile(cx, path)
			},
		})
	}
	if len(actionRowChildren) > 0 {
		children = append(children, core.View{
			Style:    core.Style{Direction: core.Row, Gap: 8, Wrap: core.Wrap, AlignItems: core.AlignCenter},
			Children: actionRowChildren,
		})
	}
	if upload := a.uploadSourceFileNode(cx, c); upload != nil {
		children = append(children, upload)
	}
	return core.Scroll{
		Style:    ui.FillRest,
		Children: []core.Node{core.View{Style: core.Style{Gap: 12}, Children: children}},
	}
}

func (a *App) previewMetaCard(cx *core.Scope, c clip.Clip) core.Node {
	colors := ui.ColorsOf(cx)
	filePath := clipFilePath(c)
	actionScope := a.root
	if actionScope == nil {
		actionScope = cx
	}
	return core.View{
		TestID: "preview-meta-card",
		Style: core.Style{
			Padding:      core.Symmetric(6, 12),
			CornerRadius: 8,
			FlexShrink:   core.NoShrink,
		},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset()}
		},
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				rows := make([]core.Node, 0, 5)
				addRow := func(labelFn func(*core.Scope) string, value, testID string, selectable bool, trailing core.Node) {
					if value == "" && trailing == nil {
						return
					}
					var borders core.Edges
					if len(rows) > 0 {
						borders = core.Edges{Top: 1}
					}
					sel := core.SelectableAuto
					if selectable {
						sel = core.SelectableOn
					}
					rowChildren := []core.Node{
						core.Text{
							ContentFunc: func() string { return labelFn(cx) },
							Style:       core.Style{FontSize: 12, Width: core.Pt(56), FlexShrink: core.NoShrink},
							StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
						},
						core.Text{
							TestID:     testID,
							Content:    value,
							Selectable: sel,
							Style:      core.Style{FontSize: 12, FlexGrow: 1, MinWidth: core.Pt(0)},
						},
					}
					if trailing != nil {
						rowChildren = append(rowChildren, trailing)
					}
					rows = append(rows, core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        10,
							Padding:    core.Symmetric(5, 0),
							Borders:    borders,
						},
						StyleFunc: func() core.Style {
							return core.Style{BorderColor: colors.Line()}
						},
						Children: rowChildren,
					})
				}

				addRow(locales.PreviewMetaName, c.FileName, "preview-file-name", true, nil)

				sizeBytes, sizeKnown := a.media.fileSizeKnown(filePath, c.FileSize)
				sizeLabel := formatFileSize(sizeBytes)
				if sizeLabel == "" && filePath != "" {
					if sizeKnown {
						sizeLabel = "0 B"
					} else {
						sizeLabel = "—"
					}
				}
				var saveBtn core.Node
				if filePath != "" {
					cc := c
					saveBtn = ui.IconButton{
						TestID:    "action-save-file",
						Icon:      lucide.Download,
						LabelFunc: func() string { return locales.ActionSaveFile(cx) },
						Tooltip:   func() string { return locales.ActionSaveFile(cx) },
						Variant:   ui.IconButtonGhost,
						Size:      22,
						IconSize:  13,
						OnPress:   func() { saveClipFile(actionScope, cc) },
					}
				}
				addRow(locales.PreviewMetaSize, sizeLabel, "preview-file-size", false, saveBtn)

				formatLabel := mediaFormatInfo(c)
				if c.Kind == clip.KindImage && filePath != "" {
					if formatLabel == "" {
						formatLabel = a.media.imageFormat(filePath)
					}
					if w, h, ok := a.media.imageDims(filePath); ok {
						if formatLabel != "" {
							formatLabel = fmt.Sprintf("%s · %d×%d", formatLabel, w, h)
						} else {
							formatLabel = fmt.Sprintf("%d×%d", w, h)
						}
					}
				}
				addRow(locales.PreviewMetaFormat, formatLabel, "preview-file-format", false, nil)

				var dur time.Duration
				switch c.Kind {
				case clip.KindVideo:
					dur = a.media.videoDuration(c.FilePath)
				case clip.KindAudio:
					if a.preview != nil {
						d := a.preview.audioDur.Get()
						if a.preview.audioClipID == c.ID {
							dur = d
						}
					}
				}
				if dur > 0 {
					addRow(locales.PreviewMetaDuration, formatPlaybackDuration(dur), "preview-file-duration", false, nil)
				}

				var revealBtn core.Node
				if filePath != "" {
					revealPath := filePath
					revealBtn = ui.IconButton{
						TestID:    "action-reveal-file",
						Icon:      lucide.FolderOpen,
						LabelFunc: func() string { return locales.ActionRevealFile(cx) },
						Tooltip:   func() string { return locales.ActionRevealFile(cx) },
						Variant:   ui.IconButtonGhost,
						Size:      22,
						IconSize:  13,
						OnPress:   func() { desktop.RevealFile(actionScope, revealPath, func(error) {}) },
					}
				}
				addRow(locales.PreviewMetaPath, filePath, "preview-file-path", true, revealBtn)

				return core.View{Children: rows}
			}),
		},
	}
}

func formatPlaybackDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	total := int(d / time.Second)
	h := total / 3600
	m := (total % 3600) / 60
	s := total % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}
