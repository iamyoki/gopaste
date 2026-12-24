package ui

import (
	"context"
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"gopaste/internal/domain/clip"
	"gopaste/locales"
)

const (
	imageZoomDefaultIdx = 2 // 100%
	previewImageBaseW   = 420.0
	previewImageBaseH   = 280.0
)

var imageZoomLevels = []int{50, 75, 100, 150, 200, 300}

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
	zoomIdx     *core.Signal[int]

	audioScope   *core.Scope
	audioPlayer  *audio.Player
	audioClipID  string
	audioPlaying *core.Signal[bool]
	audioPos     *core.Signal[time.Duration]
	audioDur     *core.Signal[time.Duration]
	audioErr     *core.Signal[string]
}

func newPreviewState(root *core.Scope, quickLookFn func(cx *core.Scope, path string) bool) *previewState {
	return &previewState{
		root:         root,
		quickLookFn:  quickLookFn,
		zoomIdx:      core.NewSignal(root, imageZoomDefaultIdx),
		audioPlaying: core.NewSignal(root, false),
		audioPos:     core.NewSignal(root, time.Duration(0)),
		audioDur:     core.NewSignal(root, time.Duration(0)),
		audioErr:     core.NewSignal(root, ""),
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

func (p *previewState) toggleAudio(cx *core.Scope, c clip.Clip) {
	if p == nil || p.root == nil || c.FilePath == "" {
		return
	}
	if !cx.Env().CanPlayAudio() {
		p.audioErr.Set(locales.PreviewAudioUnavailable(cx))
		return
	}
	if p.audioClipID != c.ID || p.audioPlayer == nil {
		p.releaseAudio()
		var scope *core.Scope
		var player *audio.Player
		p.root.Run(func() {
			scope = p.root.Child()
			player = audio.NewPlayer(scope, audio.Source{URI: c.FilePath}, audio.PlayerOptions{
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
		p.audioClipID = c.ID
	}

	if p.audioPlaying.GetUntracked() {
		p.audioPlayer.Pause()
		p.audioPlaying.Set(false)
		return
	}
	p.audioErr.Set("")
	player := p.audioPlayer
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
	if p == nil || p.zoomIdx == nil {
		return imageZoomLevels[imageZoomDefaultIdx]
	}
	idx := p.zoomIdx.Get()
	if idx < 0 || idx >= len(imageZoomLevels) {
		return imageZoomLevels[imageZoomDefaultIdx]
	}
	return imageZoomLevels[idx]
}

func (p *previewState) stepZoom(delta int) {
	if p == nil || p.zoomIdx == nil {
		return
	}
	next := p.zoomIdx.GetUntracked() + delta
	if next < 0 {
		next = 0
	}
	if next >= len(imageZoomLevels) {
		next = len(imageZoomLevels) - 1
	}
	p.zoomIdx.Set(next)
}

func (p *previewState) resetZoom() {
	if p != nil && p.zoomIdx != nil && p.zoomIdx.GetUntracked() != imageZoomDefaultIdx {
		p.zoomIdx.Set(imageZoomDefaultIdx)
	}
}

func (a *App) togglePreviewPanel() {
	if a.onPreviewToggle != nil {
		if c, ok := a.SelectedClip(); ok {
			a.onPreviewToggle(c)
		}
		return
	}
	if a.previewPanel == nil {
		return
	}
	if a.previewOpen.GetUntracked() {
		a.closePreviewPanel()
		return
	}
	a.previewOpen.Set(true)
	a.previewPanel.Show()
	a.previewPanel.Focus()
}

func (a *App) closePreviewPanel() {
	if a.preview != nil {
		a.preview.releaseAudio()
	}
	if a.previewOpen != nil && a.previewOpen.GetUntracked() {
		a.previewOpen.Set(false)
	}
	if a.previewPanel != nil {
		a.previewPanel.Hide()
	}
}

func (a *App) previewPanelView(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	cx.OnKeyWith("space", core.KeyOptions{When: core.KeyAuto}, a.closePreviewPanel)
	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, a.closePreviewPanel)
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
		}
	})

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
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return locales.PreviewTitle(cx) },
						Role:        core.RoleHeader,
						Style:       ui.TypeHeading,
					},
					ui.IconButton{
						TestID:    "preview-close",
						Icon:      lucide.X,
						LabelFunc: func() string { return locales.PreviewClose(cx) },
						Variant:   ui.IconButtonGhost,
						Size:      26,
						IconSize:  14,
						OnPress:   a.closePreviewPanel,
					},
				},
			},
			core.Dynamic(func(cx *core.Scope) core.Node {
				c, ok := a.selectedClip()
				if !ok {
					return core.Text{
						ContentFunc: func() string { return locales.EmptyHistory(cx) },
						Style:       ui.TypeBody,
					}
				}
				return a.previewContentNode(cx, c)
			}),
		},
	}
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
						TextFunc: func() string { return locales.ActionCopy(cx) },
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

func (a *App) previewImageNode(cx *core.Scope, c clip.Clip) core.Node {
	colors := ui.ColorsOf(cx)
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
				Disabled:  func() bool { return a.preview.zoomIdx.Get() <= 0 },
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
				Disabled:  func() bool { return a.preview.zoomIdx.Get() >= len(imageZoomLevels)-1 },
				OnPress:   func() { a.preview.stepZoom(1) },
			},
			ui.Button{
				TestID:   "preview-zoom-reset",
				TextFunc: func() string { return locales.PreviewZoomReset(cx) },
				Variant:  ui.ButtonGhost,
				Size:     ui.SizeSmall,
				OnPress:  a.preview.resetZoom,
			},
		},
	}

	viewport := core.Scroll{
		Style:         ui.FillRest.Merge(core.Style{CornerRadius: 8}),
		StyleFunc:     func() core.Style { return core.Style{Background: colors.Inset()} },
		MinZoomScale:  0.5,
		MaxZoomScale:  3.0,
		CenterContent: true,
		ZoomScaleFunc: func() float32 { return float32(a.preview.zoomPercent()) / 100.0 },
		Children: []core.Node{
			core.View{
				Style: core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(8)},
				Children: []core.Node{
					core.Image{
						TestID:     "preview-image",
						Source:     core.ImageSource{URI: c.MediaPath},
						ResizeMode: core.Contain,
						StyleFunc: func() core.Style {
							scale := float32(a.preview.zoomPercent()) / 100.0
							return core.Style{
								Width:  core.Pt(core.Points(previewImageBaseW * scale)),
								Height: core.Pt(core.Points(previewImageBaseH * scale)),
							}
						},
					},
				},
			},
		},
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

// previewOCRCard renders extracted OCR Text for Image Clips.
// Issue #9 extends this seam with re-recognition, loading, and empty states.
func (a *App) previewOCRCard(cx *core.Scope, c clip.Clip) core.Node {
	if c.OCRText == "" {
		return nil
	}
	colors := ui.ColorsOf(cx)
	ocrText := c.OCRText
	return core.View{
		TestID: "preview-ocr-card",
		Style: core.Style{
			Padding:      core.All(12),
			CornerRadius: 8,
			Gap:          6,
			FlexShrink:   core.NoShrink,
		},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset()}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							core.Icon{
								SVG:   lucide.Sparkles(),
								Style: core.Style{Width: core.Pt(13), Height: core.Pt(13)},
								StyleFunc: func() core.Style {
									return core.Style{Color: colors.Accent()}
								},
							},
							core.Text{
								ContentFunc: func() string { return locales.PreviewOCRLabel(cx) },
								Style:       core.Style{FontSize: 11, FontWeight: ui.Semibold},
							},
						},
					},
					ui.Button{
						TestID:   "preview-ocr-copy",
						TextFunc: func() string { return locales.ActionCopy(cx) },
						Icon:     lucide.Copy,
						Variant:  ui.ButtonGhost,
						Size:     ui.SizeSmall,
						OnPress: func() {
							a.copyTextDirect(cx, ocrText)
						},
					},
				},
			},
			core.Text{
				TestID:     "preview-ocr-text",
				Content:    ocrText,
				Selectable: core.SelectableOn,
				Style:      ui.TypeBody,
			},
		},
	}
}

func (a *App) previewVideoNode(cx *core.Scope, c clip.Clip) core.Node {
	colors := ui.ColorsOf(cx)
	children := []core.Node{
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
		previewMetaCard(cx, c),
	}
	if actions := mediaActionsNode(cx, c); actions != nil {
		children = append(children, actions)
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

	children := []core.Node{playerCard, previewMetaCard(cx, c)}
	if actions := mediaActionsNode(cx, c); actions != nil {
		children = append(children, actions)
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
	children := []core.Node{
		previewMetaCard(cx, c),
	}
	actionRowChildren := make([]core.Node, 0, 2)
	if actions := mediaActionsNode(cx, c); actions != nil {
		actionRowChildren = append(actionRowChildren, actions)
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

func previewMetaCard(cx *core.Scope, c clip.Clip) core.Node {
	colors := ui.ColorsOf(cx)
	rows := make([]core.Node, 0, 3)
	addRow := func(labelFn func(*core.Scope) string, value, testID string, selectable bool) {
		if value == "" {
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
		rows = append(rows, core.View{
			Style: core.Style{
				Direction: core.Row,
				Gap:       10,
				Padding:   core.Symmetric(6, 0),
				Borders:   borders,
			},
			StyleFunc: func() core.Style {
				return core.Style{BorderColor: colors.Line()}
			},
			Children: []core.Node{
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
			},
		})
	}
	addRow(locales.PreviewMetaName, c.FileName, "preview-file-name", true)
	addRow(locales.PreviewMetaSize, formatFileSize(c.FileSize), "preview-file-size", false)
	addRow(locales.PreviewMetaPath, c.FilePath, "preview-file-path", true)

	return core.View{
		Style: core.Style{
			Padding:      core.Symmetric(6, 12),
			CornerRadius: 8,
		},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset()}
		},
		Children: rows,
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
