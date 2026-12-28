package ui

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"gopaste/internal/domain/clip"
	"gopaste/internal/locales"
)

// draggableScrollContent keeps WindowDragOn across empty scrollable backgrounds
// while leaving rightMargin uncovered on the right edge so NSGo's overlay
// scrollbar track/thumb hits the scrollbar directly instead of HTCAPTION.
func draggableScrollContent(testID string, rightMargin core.Points, padding core.Edges, gap core.Points, children []core.Node) core.Node {
	return core.View{
		TestID:  testID,
		Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
		Style: core.Style{
			MinHeight: core.Pct(100),
			Margin:    core.Edges{Right: rightMargin},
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
		Style:         core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MaxWidth: core.Pt(240)},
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
					FontSize:    typeBody.FontSize,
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

const (
	listFadePx           = 24.0
	detailMediaMaxHeight = 360.0
	detailMediaFallbackH = 280.0
)

var rowTextFadeMask = &core.Gradient{
	Kind:  core.GradientLinear,
	Angle: 90,
	Stops: []core.ColorStop{
		{Color: core.RGBA(0, 1), At: core.Pct(0)},
		{Color: core.RGBA(0, 1), At: core.Pct(65)},
		{Color: core.RGBA(0, 0), At: core.Pct(100)},
	},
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
	colors := ui.ColorsOf(cx)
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
	return core.Scroll{
		TestID: "clip-list",
		Ref:    &a.clipListScrollRef,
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
			core.Dynamic(func(cx *core.Scope) core.Node {
				list := a.clips.Get()
				clear(a.clipRowRefs)
				children := make([]core.Node, 0, len(list))
				if len(list) == 0 {
					note := locales.EmptyHistory(cx)
					if a.query.GetUntracked() != "" || a.kind.GetUntracked() != "" {
						note = locales.NoMatches(cx)
					}
					children = append(children, core.View{
						Style: core.Style{Padding: core.Symmetric(spaceMD, spaceSM)},
						Children: []core.Node{
							core.Text{
								Content:   note,
								Style:     typeCaption,
								StyleFunc: ui.Colored(colors.Muted),
							},
						},
					})
				} else {
					for i, c := range list {
						id := c.ID
						preview := rowPreviewText(c)

						const (
							kindIconSize core.Points = 14
							rowPadRight  core.Points = 6 // matches (26 - 14) / 2 inside toolbar IconButton
						)
						pinWrap := core.View{
							Style: core.Style{
								Position:       core.Absolute,
								Right:          core.Pt(rowPadRight + kindIconSize + spaceXS),
								Top:            core.Pt(0),
								Bottom:         core.Pt(0),
								JustifyContent: core.JustifyCenter,
								ZIndex:         2,
							},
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

						rowChildren := make([]core.Node, 0, 4)
						if appIcon := a.appIcons.iconNode(c.SourceID, fmt.Sprintf("clip-app-icon-%d", i), 16); appIcon != nil {
							rowChildren = append(rowChildren, appIcon)
						}
						thumb := a.media.thumbnailNode(c, fmt.Sprintf("clip-thumb-%d", i), core.Pt(32), core.Pt(32), core.Cover)
						if c.Kind == clip.KindColor {
							if cv, ok := clip.ParseCSSColor(c.Text); ok {
								rowChildren = append(rowChildren, colorSwatch(cx, cv, 16, fmt.Sprintf("clip-swatch-%d", i)))
							}
						} else if c.Kind == clip.KindImage && thumb != nil {
							rowChildren = append(rowChildren, thumb)
						} else if c.Kind == clip.KindVideo && thumb != nil {
							videoPath := c.FilePath
							rowChildren = append(rowChildren, core.Dynamic(func(_ *core.Scope) core.Node {
								if a.media.videoFrame(videoPath) != nil {
									return thumb
								}
								return nil
							}))
						}
						if c.Kind == clip.KindImage && preview != "" {
							rowChildren = append(rowChildren, core.Text{
								TestID:   fmt.Sprintf("clip-ocr-text-%d", i),
								Content:  preview,
								MaxLines: 2,
								Style: typeCaption.Merge(core.Style{
									FlexGrow: 1,
									MinWidth: core.Pt(0),
									Mask:     rowTextFadeMask,
								}),
								StyleFunc: ui.Colored(colors.Muted),
							})
						} else if preview != "" {
							rowChildren = append(rowChildren, core.Text{
								Content:  preview,
								MaxLines: 2,
								Style: typeBody.Merge(core.Style{
									FlexGrow: 1,
									MinWidth: core.Pt(0),
									Mask:     rowTextFadeMask,
								}),
							})
						} else {
							rowChildren = append(rowChildren, ui.Spacer{})
						}
						rowChildren = append(rowChildren, core.Icon{
							TestID: fmt.Sprintf("clip-kind-icon-%d", i),
							SVG:    kindIcon(c.Kind)(),
							Style: core.Style{
								Width:      core.Pt(kindIconSize),
								Height:     core.Pt(kindIconSize),
								FlexShrink: core.NoShrink,
							},
							StyleFunc: func() core.Style {
								return core.Style{Color: ui.Alpha(colors.Muted(), 0.45)}
							},
						})
						rowChildren = append(rowChildren, pinWrap)

						rowDesktop := core.DesktopViewProps{WindowDrag: core.WindowDragOff}
						if hasFileBackedPath(c.Kind) {
							rowDesktop = mergeDragProps(rowDesktop, a.media.dragFilesProps(c))
						}
						var rowRef core.Ref
						a.clipRowRefs[id] = &rowRef
						row := core.View{
							TestID:   fmt.Sprintf("clip-row-%d", i),
							Ref:      &rowRef,
							Role:     core.RoleButton,
							Label:    preview,
							Selected: func() bool { return a.selectedID.Get() == id },
							Desktop:  rowDesktop,
							OnPress: func(ev core.PressEvent) {
								a.selectedID.Set(id)
								a.blurSearchToPanel()
								if ev.Clicks >= 2 {
									a.pasteClip(id)
								}
							},
							Style: core.Style{
								Position:     core.Relative,
								Group:        "clip-row",
								Direction:    core.Row,
								AlignItems:   core.AlignCenter,
								Gap:          spaceSM,
								Padding:      core.Edges{Top: spaceSM, Right: rowPadRight, Bottom: spaceSM, Left: spaceSM},
								CornerRadius: radiusControl,
								BorderCurve:  core.BorderCurveContinuous,
								Overflow:     core.Hidden,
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

				return draggableScrollContent(
					"clip-list-content",
					spaceMD,
					core.Edges{Right: 0, Bottom: spaceMD, Left: spaceMD},
					spaceMicro,
					children,
				)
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
					core.Text{Content: emptyText, Style: typeBody, StyleFunc: ui.Colored(colors.Muted)},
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
			bodyNode = hstack(core.Style{Gap: spaceXS, AlignItems: core.AlignStart},
				core.View{
					Selectable: true,
					Desktop:    core.DesktopViewProps{WindowDrag: core.WindowDragOff},
					Style:      core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
					Children: []core.Node{
						core.Text{
							TestID:     "detail-link-text",
							Content:    href,
							Selectable: core.SelectableOn,
							Style:      typeBody,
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
								availW := float64(a.panelWidth.Get()) - 310 - 48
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
				mediaChildren = append(mediaChildren, core.View{
					Selectable: true,
					Desktop:    mergeDragProps(core.DesktopViewProps{WindowDrag: core.WindowDragOff}, a.media.dragFilesProps(c)),
					Style:      core.Style{Padding: core.All(spaceMD), CornerRadius: radiusControl, BorderCurve: core.BorderCurveContinuous},
					StyleFunc:  ui.Filled(colors.Inset),
					Children: []core.Node{
						core.Text{Content: label, Selectable: core.SelectableOn, Style: typeCode},
					},
				})
			}
			if openBtn := previewOpenActionNode(cx, c); openBtn != nil {
				mediaChildren = append(mediaChildren, core.View{
					Style:    core.Style{Direction: core.Row, Gap: spaceSM, AlignItems: core.AlignCenter},
					Children: []core.Node{openBtn},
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
				Padding:        core.Symmetric(spaceSM, spaceLG),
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
						spaceMD,
						core.Edges{Top: spaceLG, Right: spaceXS, Bottom: spaceLG, Left: spaceLG},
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
			// core.Icon{
			// 	SVG:   icon(),
			// 	Style: core.Style{Width: core.Pt(14), Height: core.Pt(14)},
			// },
			core.Text{
				ContentFunc: func() string { return labelFn(cx) },
				Style:       typeLabel,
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
			core.Text{Content: key, Style: typeCaption, StyleFunc: ui.Colored(colors.Muted)},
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
		StyleFunc: ui.Filled(colors.Inset),
		Children: []core.Node{
			core.Icon{
				SVG:       kindIcon(c.Kind)(),
				Style:     core.Style{Width: core.Pt(24), Height: core.Pt(24), FlexShrink: core.NoShrink},
				StyleFunc: ui.Colored(colors.Muted),
			},
			core.Text{
				Content:       label,
				MaxLines:      1,
				EllipsizeMode: core.EllipsizeTail,
				Style:         typeBody,
				StyleFunc:     ui.Colored(colors.Text),
			},
		},
	}
}
