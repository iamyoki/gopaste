package ui

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"gopaste/internal/domain/clip"
	"gopaste/internal/locales"
)

// draggableScrollContent keeps WindowDragOn across scrollable backgrounds. It
// takes no layout margin: inset comes from its own padding so the scroll
// viewport and the content share one box.
func draggableScrollContent(testID string, padding core.Edges, gap core.Points, children []core.Node) core.Node {
	return core.View{
		TestID:  testID,
		Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
		Style: core.Style{
			MinHeight: core.Pct(100),
			Padding:   padding,
			Gap:       gap,
		},
		Children: children,
	}
}

func (a *App) kindIconToolbar(cx *core.Scope) core.Node {
	return core.Scroll{
		TestID:        "kind-toolbar-scroll",
		Horizontal:    true,
		HideIndicator: true,
		EdgeEffects:   core.EdgeEffects{Left: core.EdgeEffectSoft, Right: core.EdgeEffectSoft},
		Style:         core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MaxWidth: core.Pt(240), Margin: core.Edges{Right: -spaceXS}},
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				kinds := a.visibleKinds()
				clear(a.kindTabRefs)
				nodes := make([]core.Node, 0, len(kinds))
				for _, k := range kinds {
					kv := k
					ic := lucide.Layers
					if kv != "" {
						ic = kindIcon(kv)
					}
					var tabRef core.Ref
					a.kindTabRefs[kv] = &tabRef
					nodes = append(nodes, core.View{
						Ref: &tabRef,
						Children: []core.Node{
							ui.IconButton{
								TestID:    kindFilterTestID(kv),
								Icon:      ic,
								Size:      26,
								IconSize:  14,
								LabelFunc: func() string { return kindFilterLabel(cx, kv) },
								Tooltip:   func() string { return kindFilterLabel(cx, kv) },
								Selected:  func() bool { return a.kind.Get() == kv },
								OnPress: func() {
									a.kind.Set(kv)
									a.refresh(true)
									a.revealFirstClipRow()
									a.blurSearchToPanel()
								},
							},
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
						Gap:            spaceMicro,
						Padding:        core.Edges{Left: spaceMicro, Right: 0},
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
			Gap:          spaceSM,
			Height:       core.Pt(34),
			Padding:      core.Symmetric(0, spaceSM),
			CornerRadius: radiusControl,
			BorderCurve:  core.BorderCurveContinuous,
			BorderWidth:  1,
			FlexShrink:   core.NoShrink,
		},
		StyleFunc: func() core.Style {
			border := colors.FieldBorder()
			if focused.Get() {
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
				StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
			},
			ui.Field{
				TestID:              "search-input",
				Ref:                 &a.searchRef,
				Value:               a.query.Get,
				OnChange:            func(text string) { a.query.Set(text); a.refresh(false) },
				OnCompositionChange: func(c core.Composition) { a.composing.Set(c.Composing) },
				OnFocus:             func() { focused.Set(true); a.searchFocused.Set(true) },
				OnBlur:              func() { focused.Set(false); a.searchFocused.Set(false); a.composing.Set(false) },
				PlaceholderFunc:     func() string { return locales.SearchPlaceholder(cx) },
				Style: core.Style{
					FlexGrow:    1,
					MinWidth:    core.Pt(0),
					Height:      core.Pt(32),
					FontSize:    typeBody.FontSize,
					Padding:     core.All(0),
					Background:  core.Transparent,
					BorderWidth: core.Zero,
				},
				StyleFunc: func() core.Style {
					if !focused.Get() {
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

const (
	listFadePx           = 24.0
	detailMediaMaxHeight = 360.0
	detailMediaFallbackH = 280.0
)

// clipListScrollbarTheme keeps the Clip list scrollbar compact and closer to
// the sidebar's right edge so the reduced 8pt list margin never collides with
// the thumb.
func clipListScrollbarTheme(cx *core.Scope) *base.ScrollbarTheme {
	theme := ui.ScrollbarTheme(cx)
	if theme.Vertical != nil {
		theme.Vertical.Style = theme.Vertical.Style.Merge(core.Style{
			Width:   core.Pt(8),
			Padding: core.Symmetric(2, 2),
		})
	}
	return theme
}

func listScrollMask(fadeTop, fadeBottom bool, viewportH float64) *core.Gradient {
	if !fadeTop && !fadeBottom {
		return nil
	}
	stops := make([]core.ColorStop, 0, 4)
	if fadeTop {
		fadeLen := listFadePx
		if viewportH > 0 && fadeLen > viewportH*0.2 {
			fadeLen = viewportH * 0.2
		}
		stops = append(stops,
			core.ColorStop{Color: core.RGBA(0, 0), At: core.Pt(0)},
			core.ColorStop{Color: core.RGBA(0, 1), At: core.Pt(core.Points(fadeLen))},
		)
	} else {
		stops = append(stops, core.ColorStop{Color: core.RGBA(0, 1), At: core.Pt(0)})
	}
	if fadeBottom {
		if viewportH > listFadePx*2 {
			stops = append(stops,
				core.ColorStop{Color: core.RGBA(0, 1), At: core.Pt(core.Points(viewportH - listFadePx))},
				core.ColorStop{Color: core.RGBA(0, 0), At: core.Pct(100)},
			)
		} else {
			stops = append(stops,
				core.ColorStop{Color: core.RGBA(0, 1), At: core.Pct(88)},
				core.ColorStop{Color: core.RGBA(0, 0), At: core.Pct(100)},
			)
		}
	} else {
		stops = append(stops, core.ColorStop{Color: core.RGBA(0, 1), At: core.Pct(100)})
	}
	return &core.Gradient{
		Kind:  core.GradientLinear,
		Angle: 180,
		Stops: stops,
	}
}

func (a *App) flatClipList(cx *core.Scope) core.Node {
	fadeTop := core.NewSignal(cx, false)
	fadeBottom := core.NewSignal(cx, false)
	viewportH := core.NewSignal(cx, 0.0)
	// Seed bottom fade when the list changes and has enough rows to overflow
	// before the first scroll event reports exact ContentSize.
	cx.Effect(func() {
		n := len(a.clips.Get())
		if viewportH.GetUntracked() <= 0 {
			fadeBottom.Set(n >= 8)
		}
	})
	rows := core.List{
		Ref:           &a.clipListRef,
		Viewport:      core.ListViewportParent,
		EstimatedSize: 52,
		Gap:           spaceSM,
		Count:         func() int { return len(a.clips.Get()) },
		Key: func(i int) any {
			list := a.clips.Get()
			if i >= 0 && i < len(list) {
				return list[i].ID
			}
			return i
		},
		RowType: func(i int) any {
			list := a.clips.Get()
			if i < 0 || i >= len(list) {
				return clipRowShape{}
			}
			return a.clipRowShape(list[i])
		},
		Row: func(cx *core.Scope, r core.ListRow) core.Node {
			return a.clipRowNode(cx, r)
		},
	}
	return core.Scroll{
		TestID: "clip-list",
		Ref:    &a.clipListScrollRef,
		Bar:    clipListScrollbarTheme(cx),
		Style:  ui.FillRest,
		StyleFunc: func() core.Style {
			mask := listScrollMask(fadeTop.Get(), fadeBottom.Get(), viewportH.Get())
			return core.Style{Mask: mask}
		},
		OnScroll: func(ev core.ScrollEvent) {
			vh := float64(ev.Size.Height)
			ch := float64(ev.ContentSize.Height)
			oy := float64(ev.Offset.Y)
			if vh > 0 {
				viewportH.Set(vh)
			}
			fadeTop.Set(oy > 1)
			fadeBottom.Set(ch > 0 && vh > 0 && oy+vh < ch-1)
		},
		Children: []core.Node{
			draggableScrollContent(
				"clip-list-content",
				core.Edges{Right: spaceSM, Bottom: spaceMD, Left: spaceSM},
				0,
				[]core.Node{rows},
			),
		},
	}
}

type clipRowShape struct {
	Kind         clip.Kind
	Icon         bool
	Swatch       bool
	SwatchAlpha  bool
	Thumb        bool
	Preview      bool
	ImagePreview bool
	FileDrag     bool
}

func (a *App) clipRowShape(c clip.Clip) clipRowShape {
	preview := rowPreviewText(c)
	s := clipRowShape{
		Kind:         c.Kind,
		Icon:         strings.TrimSpace(c.SourceID) != "",
		Preview:      preview != "",
		ImagePreview: c.Kind == clip.KindImage && preview != "",
		FileDrag:     a.media.supportsDragFiles(c),
	}
	if c.Kind == clip.KindColor {
		if cv, ok := clip.ParseCSSColor(c.Text); ok {
			s.Swatch = true
			s.SwatchAlpha = cv.HasAlpha()
		}
	}
	switch c.Kind {
	case clip.KindImage:
		s.Thumb = clipFilePath(c) != ""
	case clip.KindVideo:
		s.Thumb = c.FilePath != "" && a.media != nil
	}
	return s
}

func (a *App) clipRowClip(r core.ListRow) (clip.Clip, bool) {
	i := r.Index()
	list := a.clips.Get()
	if i < 0 || i >= len(list) {
		return clip.Clip{}, false
	}
	return list[i], true
}

func (a *App) clipRowClipUntracked(r core.ListRow) (clip.Clip, bool) {
	i := r.Index()
	list := a.clips.GetUntracked()
	if i < 0 || i >= len(list) {
		return clip.Clip{}, false
	}
	return list[i], true
}

// clipRowNode builds one recycled core.List cell. Structure is chosen from
// RowType and every value reads r.Index() reactively, so reusing a cell updates
// it in place without rebuilding its view subtree.
func (a *App) clipRowNode(cx *core.Scope, r core.ListRow) core.Node {
	colors := ui.ColorsOf(cx)
	c, ok := a.clipRowClip(r)
	if !ok {
		return core.View{}
	}
	shape := a.clipRowShape(c)

	children := make([]core.Node, 0, 4)
	if shape.Icon {
		children = append(children, a.clipRowIcon(r))
	}
	if shape.Swatch {
		children = append(children, a.clipRowSwatch(colors, r, shape.SwatchAlpha))
	} else if shape.Thumb {
		children = append(children, a.clipRowThumb(r))
	}
	if shape.Preview {
		children = append(children, a.clipRowPreview(colors, r, shape.ImagePreview))
	} else {
		children = append(children, core.Spacer())
	}
	children = append(children, a.clipRowPin(cx, r))

	desktop := core.DesktopViewProps{WindowDrag: core.WindowDragOff}
	if shape.FileDrag {
		desktop.DragFiles = func() []string {
			cur, ok := a.clipRowClipUntracked(r)
			if !ok || a.media == nil {
				return nil
			}
			props := a.media.dragFilesProps(cur)
			if props.DragFiles == nil {
				return nil
			}
			return props.DragFiles()
		}
		desktop.OnDragFilesEnd = func(core.DragOperation) {}
	}

	return core.View{
		TestIDFunc: func() string { return fmt.Sprintf("clip-row-%d", r.Index()) },
		Role:       core.RoleButton,
		LabelFunc: func() string {
			cur, ok := a.clipRowClip(r)
			if !ok {
				return ""
			}
			return a.clipRowLabel(cx, cur, rowPreviewText(cur))
		},
		Selected: func() bool {
			cur, ok := a.clipRowClip(r)
			return ok && a.selectedID.Get() == cur.ID
		},
		Desktop: desktop,
		OnPress: func(ev core.PressEvent) {
			cur, ok := a.clipRowClipUntracked(r)
			if !ok {
				return
			}
			a.selectedID.Set(cur.ID)
			a.blurSearchToPanel()
			if ev.Clicks >= 2 {
				a.pasteClip(cur.ID)
			}
		},
		Style: core.Style{
			Position:     core.Relative,
			Group:        "clip-row",
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Gap:          spaceSM,
			Padding:      core.Edges{Top: spaceSM, Right: spaceSM, Bottom: spaceSM, Left: spaceSM},
			CornerRadius: radiusControl,
			BorderCurve:  core.BorderCurveContinuous,
			Overflow:     core.Hidden,
		},
		StyleFunc: func() core.Style {
			bg := core.Transparent
			if cur, ok := a.clipRowClip(r); ok && a.selectedID.Get() == cur.ID {
				bg = ui.Alpha(colors.Text(), 0.1)
			}
			return core.Style{
				Background: bg,
				Hover:      &core.Style{Background: ui.Alpha(colors.Text(), 0.06)},
				Selected:   &core.Style{Background: ui.Alpha(colors.Text(), 0.1)},
			}
		},
		Children: children,
	}
}

func (a *App) clipRowIcon(r core.ListRow) core.Node {
	ic := a.appIcons
	return core.Image{
		TestIDFunc: func() string { return fmt.Sprintf("clip-app-icon-%d", r.Index()) },
		ResizeMode: core.Contain,
		SourceFunc: func() core.ImageSource {
			c, ok := a.clipRowClip(r)
			if !ok {
				return core.ImageSource{}
			}
			path := ic.iconPath(c.SourceID)
			if path == "" {
				return core.ImageSource{}
			}
			return core.ImageSource{URI: path}
		},
		StyleFunc: func() core.Style {
			st := core.Style{Width: core.Pt(16), Height: core.Pt(16), CornerRadius: radiusChip, FlexShrink: core.NoShrink}
			c, ok := a.clipRowClip(r)
			if !ok || ic.iconPath(c.SourceID) == "" {
				st.Display = core.DisplayNone
			}
			return st
		},
	}
}

func (a *App) clipRowThumb(r core.ListRow) core.Node {
	return core.Image{
		TestIDFunc: func() string { return fmt.Sprintf("clip-thumb-%d", r.Index()) },
		ResizeMode: core.Cover,
		SourceFunc: func() core.ImageSource {
			c, ok := a.clipRowClip(r)
			if !ok || a.media == nil {
				return core.ImageSource{}
			}
			switch c.Kind {
			case clip.KindImage:
				if path := clipFilePath(c); path != "" {
					return core.ImageSource{URI: a.media.displayPath(c)}
				}
			case clip.KindVideo:
				if c.FilePath != "" {
					if frame := a.media.videoFrame(c.FilePath); frame != nil {
						return core.ImageSource{Pixels: frame, Frozen: true}
					}
				}
			}
			return core.ImageSource{}
		},
		StyleFunc: func() core.Style {
			st := core.Style{Width: core.Pt(32), Height: core.Pt(32), CornerRadius: radiusControl, FlexShrink: core.NoShrink}
			show := false
			if c, ok := a.clipRowClip(r); ok && a.media != nil {
				switch c.Kind {
				case clip.KindImage:
					show = clipFilePath(c) != ""
				case clip.KindVideo:
					show = c.FilePath != "" && a.media.videoFrame(c.FilePath) != nil
				}
			}
			if !show {
				st.Display = core.DisplayNone
			}
			return st
		},
	}
}

func (a *App) clipRowSwatch(colors ui.Colors, r core.ListRow, withAlpha bool) core.Node {
	tile := core.View{
		TestIDFunc: func() string { return fmt.Sprintf("clip-swatch-%d", r.Index()) },
		Style: core.Style{
			Width:        core.Pt(16),
			Height:       core.Pt(16),
			CornerRadius: radiusChip,
			BorderCurve:  core.BorderCurveContinuous,
			BorderWidth:  1,
			Overflow:     core.Hidden,
			FlexShrink:   core.NoShrink,
		},
		StyleFunc: func() core.Style {
			bg := core.Transparent
			if c, ok := a.clipRowClip(r); ok {
				if cv, ok := clip.ParseCSSColor(c.Text); ok {
					bg = colorToNSGo(cv)
					if cv.HasAlpha() {
						bg = colors.Inset()
					}
				}
			}
			return core.Style{Background: bg, BorderColor: colors.Line()}
		},
	}
	if withAlpha {
		tile.Children = []core.Node{core.View{
			Style: core.Style{FlexGrow: 1},
			StyleFunc: func() core.Style {
				c, ok := a.clipRowClip(r)
				if !ok {
					return core.Style{}
				}
				cv, ok := clip.ParseCSSColor(c.Text)
				if !ok {
					return core.Style{}
				}
				return core.Style{Background: colorToNSGo(cv)}
			},
		}}
	}
	return tile
}

func (a *App) clipRowPreview(colors ui.Colors, r core.ListRow, imagePreview bool) core.Node {
	content := func() string {
		c, ok := a.clipRowClip(r)
		if !ok {
			return ""
		}
		return rowPreviewText(c)
	}
	if imagePreview {
		return core.Text{
			TestIDFunc:  func() string { return fmt.Sprintf("clip-ocr-text-%d", r.Index()) },
			ContentFunc: content,
			MaxLines:    2,
			Style: typeCaption.Merge(core.Style{
				FlexGrow: 1,
				MinWidth: core.Pt(0),
			}),
			StyleFunc: func() core.Style {
				c, ok := a.clipRowClip(r)
				if ok && rowPreviewAccent(c) {
					return core.Style{Color: colors.Accent()}
				}
				return core.Style{Color: colors.Muted()}
			},
		}
	}
	return core.Text{
		ContentFunc: content,
		MaxLines:    2,
		Style: typeBody.Merge(core.Style{
			FlexGrow: 1,
			MinWidth: core.Pt(0),
		}),
		StyleFunc: func() core.Style {
			c, ok := a.clipRowClip(r)
			if ok && rowPreviewAccent(c) {
				return core.Style{Color: colors.Accent()}
			}
			return core.Style{}
		},
	}
}

func (a *App) clipRowPin(cx *core.Scope, r core.ListRow) core.Node {
	return core.View{
		TestIDFunc: func() string { return fmt.Sprintf("pin-btn-%d", r.Index()) },
		LabelFunc: func() string {
			c, ok := a.clipRowClip(r)
			if ok && a.isPinned(c.ID) {
				return locales.Unpin(cx)
			}
			return locales.Pin(cx)
		},
		NoFocus: true,
		Selected: func() bool {
			c, ok := a.clipRowClip(r)
			return ok && a.isPinned(c.ID)
		},
		OnPress: func(core.PressEvent) {
			if c, ok := a.clipRowClipUntracked(r); ok {
				a.togglePin(c.ID)
			}
		},
		Style: core.Style{
			Position:       core.Absolute,
			Right:          core.Pt(spaceSM),
			Top:            core.Pt(0),
			Bottom:         core.Pt(0),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			ZIndex:         2,
		},
		StyleFunc: func() core.Style {
			if c, ok := a.clipRowClip(r); ok && a.isPinned(c.ID) {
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
				Icon:     lucide.Pin,
				Size:     22,
				IconSize: 12,
				LabelFunc: func() string {
					c, ok := a.clipRowClip(r)
					if ok && a.isPinned(c.ID) {
						return locales.Unpin(cx)
					}
					return locales.Pin(cx)
				},
				Selected: func() bool {
					c, ok := a.clipRowClip(r)
					return ok && a.isPinned(c.ID)
				},
				OnPress: func() {
					if c, ok := a.clipRowClipUntracked(r); ok {
						a.togglePin(c.ID)
					}
				},
			},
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
					core.Text{Content: emptyText, Style: typeBody, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} }},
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
			bodyNode = core.View{
				Desktop: mergeDragProps(core.DesktopViewProps{WindowDrag: core.WindowDragOff}, a.media.dragFilesProps(c)),
				Style:   core.Style{MinWidth: core.Pt(0)},
				Children: []core.Node{
					ui.Link{
						TestID: "detail-link",
						Text:   href,
						Label:  href,
						OnPress: func(core.PressEvent) {
							cx.OpenURL(href, nil)
						},
					},
				},
			}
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
						Style:      typeBody,
					},
				},
			}
		default:
			mediaChildren := make([]core.Node, 0, 4)
			var previewTrigger core.Node
			switch c.Kind {
			case clip.KindImage:
				if imgPath := a.media.displayPath(c); imgPath != "" {
					previewTrigger = core.Image{
						TestID:     "detail-media",
						Source:     core.ImageSource{URI: imgPath},
						ResizeMode: core.Contain,
						StyleFunc: func() core.Style {
							h := detailMediaFallbackH
							if imgW, imgH, ok := a.media.imageDims(imgPath); ok && imgW > 0 && imgH > 0 {
								availW := float64(a.panelWidth.Get()) - float64(a.sidebarWidth.Get()) - 48
								if availW < 240 {
									availW = 240
								}
								scaled := availW * float64(imgH) / float64(imgW)
								if scaled < 120 {
									scaled = 120
								}
								if scaled > detailMediaMaxHeight {
									scaled = detailMediaMaxHeight
								}
								h = scaled
							}
							return core.Style{
								Width:        core.Pct(100),
								Height:       core.Pt(core.Points(h)),
								MaxHeight:    core.Pt(detailMediaMaxHeight),
								CornerRadius: radiusControl,
								FlexShrink:   core.NoShrink,
							}
						},
					}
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
									MaxHeight:    core.Pt(detailMediaMaxHeight),
									Height:       core.Pt(detailMediaFallbackH),
									CornerRadius: radiusControl,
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
					TestID:   "detail-media-open-preview",
					Role:     core.RoleButton,
					Desktop:  mergeDragProps(core.DesktopViewProps{WindowDrag: core.WindowDragOff}, a.media.dragFilesProps(c)),
					Style:    core.Style{Cursor: core.CursorPointer, CornerRadius: radiusControl, Overflow: core.Hidden},
					OnPress:  func(core.PressEvent) { a.openPreviewPanel() },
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
				var info core.Node
				if c.FilePath != "" {
					path, name := c.FilePath, c.FileName
					info = ui.Link{
						TestID: "action-open-file",
						Text:   label,
						Label:  label,
						OnPress: func(core.PressEvent) {
							cx.OpenFile(core.SharedFile{Path: path, Name: name}, func(bool, error) {})
						},
					}
				} else {
					info = core.Text{Content: label, Selectable: core.SelectableOn, Style: typeCode}
				}
				mediaChildren = append(mediaChildren, core.View{
					Desktop:  core.DesktopViewProps{WindowDrag: core.WindowDragOff},
					Style:    core.Style{MinWidth: core.Pt(0)},
					Children: []core.Node{info},
				})
			}
			bodyNode = vstack(core.Style{Gap: spaceSM}, mediaChildren...)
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
		if src := a.resolveSourceName(c.SourceID, c.Source); src != "" {
			metaRows = append(metaRows, metaRow(cx, locales.MetaSource(cx), src, false))
		}
		metaRows = append(metaRows, metaRow(cx, locales.MetaTime(cx), formatRelativeTime(cx, c.UpdatedAt), false))
		if syncRow := a.syncMetaRowNode(cx, c); syncRow != nil {
			metaRows = append(metaRows, syncRow)
		}
		metaSection := vstack(core.Style{Padding: core.Edges{Top: spaceXS}}, metaRows...)
		if hasFileBackedPath(c.Kind) {
			metaSection = vstack(core.Style{Padding: core.Edges{Top: spaceXS}},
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
				Padding:        core.Symmetric(spaceSM, spaceMD),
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
							CornerRadius:   radiusControl,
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
								FocusVisible: ui.FocusRing(-2),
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
				hstack(core.Style{Gap: spaceSM},
					shortcutActionButton(cx, "copy-btn", locales.Copy, false, true, a.copySelected),
					shortcutActionButton(cx, "paste-btn", locales.Paste, true, false, a.pasteSelected),
				),
			},
		}

		return vstack(core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
			core.Scroll{
				TestID: "detail-scroll",
				Style:  ui.FillRest,
				Children: []core.Node{
					draggableScrollContent(
						"detail-scroll-content",
						core.Edges{Top: 0, Right: spaceMD, Bottom: spaceMD, Left: spaceMD},
						spaceMD,
						[]core.Node{
							bodyNode,
							ocrNode,
							metaSection,
						},
					),
				},
			},
			footer,
		)
	})
}

func shortcutKeycap(cx *core.Scope, primary bool, icons ...func() *core.SVG) core.Node {
	colors := ui.ColorsOf(cx)
	kids := make([]core.Node, 0, len(icons))
	for _, iconFn := range icons {
		kids = append(kids, core.Icon{
			SVG:   iconFn(),
			Style: core.Style{Width: core.Pt(12), Height: core.Pt(12)},
		})
	}
	return core.View{
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			// Gap:        2,
		},
		StyleFunc: func() core.Style {
			if primary {
				return core.Style{Color: colors.OnAccent().Faded(0.8)}
			}
			return core.Style{Color: colors.Muted()}
		},
		Children: kids,
	}
}

func shortcutActionButton(
	cx *core.Scope,
	testID string,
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
			Gap:          spaceXS,
			Height:       core.Pt(28),
			Padding:      core.Symmetric(0, spaceMD),
			CornerRadius: radiusControl,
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
					FocusVisible: ui.FocusRing(0),
				}
			}
			return core.Style{
				Background:   core.Transparent,
				BorderColor:  colors.Line(),
				Color:        colors.Text(),
				Hover:        &core.Style{Background: colors.Text().Faded(0.06)},
				Active:       &core.Style{Background: colors.Text().Faded(0.1)},
				FocusVisible: ui.FocusRing(0),
			}
		},
		Children: []core.Node{
			// core.Icon{
			// 	SVG:   icon(),
			// 	Style: core.Style{Width: core.Pt(14), Height: core.Pt(14)},
			// },
			core.Text{
				ContentFunc: func() string { return labelFn(cx) },
				Style: core.Style{
					FontSize:   typeLabel.FontSize,
					FontWeight: typeLabel.FontWeight,
				},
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
			Padding:        core.Symmetric(spaceSM, 0),
			Borders:        borders,
		},
		StyleFunc: func() core.Style { return core.Style{BorderColor: colors.Line()} },
		Children: []core.Node{
			core.Text{Content: key, Style: typeCaption, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} }},
			metaValueText(colors, core.Text{Content: val}),
		},
	}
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
			Gap:            spaceSM,
			Width:          core.Pct(100),
			Height:         core.Pt(110),
			CornerRadius:   radiusControl,
			BorderCurve:    core.BorderCurveContinuous,
			Padding:        core.All(spaceLG),
		},
		StyleFunc: func() core.Style { return core.Style{Background: colors.Inset()} },
		Children: []core.Node{
			core.Icon{
				SVG:       kindIcon(c.Kind)(),
				Style:     core.Style{Width: core.Pt(24), Height: core.Pt(24), FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
			},
			core.Text{
				Content:       label,
				MaxLines:      1,
				EllipsizeMode: core.EllipsizeTail,
				Style:         typeBody,
				StyleFunc:     func() core.Style { return core.Style{Color: colors.Text()} },
			},
		},
	}
}
