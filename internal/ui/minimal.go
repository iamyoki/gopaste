package ui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"gopaste/internal/domain/clip"
	"gopaste/internal/locales"
)

const (
	// MinimalPanelWindowWidth is the transparent window width in points:
	// 16pt transparent dismiss margin on each side + 340pt Clip/search column.
	MinimalPanelWindowWidth = 372
	// MinimalPanelWindowHeight is the transparent window height in points:
	// 80pt top overlay zone (padded kind tabs + search bar) + 288pt dial viewport + 8pt bottom margin.
	MinimalPanelWindowHeight = 376

	minimalColumnWidth          core.Points = 340
	minimalMarginX              core.Points = (MinimalPanelWindowWidth - minimalColumnWidth) / 2 // 16pt
	minimalTopBarHeight         core.Points = 34
	minimalSearchTop            core.Points = 42
	minimalTopZoneHeight        core.Points = 80 // 42 + 34 + 4
	minimalDialViewportHeight   core.Points = 288
	minimalRowHeight            core.Points = 44
	minimalRowPadY              core.Points = spaceXS                                                     // 4pt (one tier tighter than Standard Mode's spaceSM)
	minimalRowPadX              core.Points = spaceSM                                                     // 8pt (matches Standard Mode)
	minimalRowGap               core.Points = spaceXS                                                     // 4pt (one tier tighter than Standard Mode's spaceSM)
	minimalRowStep              float64     = float64(minimalRowHeight + minimalRowGap)                   // 48pt
	minimalDialPadY             core.Points = (minimalDialViewportHeight - minimalRowHeight) / 2          // 122pt
	minimalSelectedCenterOffset core.Points = minimalTopZoneHeight + minimalDialPadY + minimalRowHeight/2 // 224pt
	minimalKindHideDelay                    = 1500 * time.Millisecond
)

func minimalCardBgAlpha(dist int) float32 {
	switch {
	case dist <= 0:
		return 0.80
	case dist == 1:
		return 0.60
	case dist == 2:
		return 0.42
	default:
		return 0.26
	}
}

func minimalCardHoverAlpha(dist int) float32 {
	switch {
	case dist <= 0:
		return 0.86
	case dist == 1:
		return 0.72
	case dist == 2:
		return 0.56
	default:
		return 0.40
	}
}

func minimalMacCardBgAlpha(dist int) float32 {
	switch {
	case dist <= 0:
		return 0.55
	case dist == 1:
		return 0.38
	case dist == 2:
		return 0.26
	default:
		return 0.16
	}
}

func minimalMacCardHoverAlpha(dist int) float32 {
	switch {
	case dist <= 0:
		return 0.65
	case dist == 1:
		return 0.48
	case dist == 2:
		return 0.36
	default:
		return 0.24
	}
}

// resolveMinimalAccent preserves vibrant native OS accent colors while falling
// back to Electric Utility Blue when the OS reports a muted/gray auto-accent
// (such as Windows 11 Light Bloom #526472 or macOS Graphite).
func resolveMinimalAccent(resolved core.Color, dark bool) core.Color {
	fallback := core.DefaultTheme().Light.Accent
	if dark {
		fallback = core.DefaultTheme().Dark.Accent
	}
	if resolved == 0 {
		return fallback
	}
	r := uint8(resolved >> 24)
	g := uint8(resolved >> 16)
	b := uint8(resolved >> 8)
	hi := max(r, max(g, b))
	lo := min(r, min(g, b))
	if hi-lo < 64 {
		return fallback
	}
	return resolved
}

func resolveMinimalAccentHover(accent core.Color, dark bool) core.Color {
	if dark {
		return core.RGB(0xffffff).Faded(alphaHoverMix).Over(accent)
	}
	return core.RGB(0x000000).Faded(alphaHoverMix).Over(accent)
}

func minimalWheelStep(deltaY float64) int {
	if deltaY < 0 {
		return 1
	}
	if deltaY > 0 {
		return -1
	}
	return 0
}

func minimalDialScrollMask() *core.Gradient {
	return &core.Gradient{
		Kind:  core.GradientLinear,
		Angle: 180,
		Stops: []core.ColorStop{
			{Color: core.RGBA(0, 0), At: core.Pct(0)},
			{Color: core.RGBA(0, 1), At: core.Pct(22)},
			{Color: core.RGBA(0, 1), At: core.Pct(78)},
			{Color: core.RGBA(0, 0), At: core.Pct(100)},
		},
	}
}

type minimalRowShape struct {
	Kind        clip.Kind
	Icon        bool
	Swatch      bool
	SwatchAlpha bool
	Thumb       bool
	FileDrag    bool
}

func (a *App) minimalRowShape(c clip.Clip) minimalRowShape {
	s := minimalRowShape{
		Kind:     c.Kind,
		Icon:     strings.TrimSpace(c.SourceID) != "",
		FileDrag: a.media != nil && a.media.supportsDragFiles(c),
	}
	if c.Kind == clip.KindColor {
		if cv, ok := clip.ParseCSSColor(c.Text); ok {
			s.Swatch = true
			s.SwatchAlpha = cv.HasAlpha()
		}
	}
	switch c.Kind {
	case clip.KindImage:
		s.Thumb = true
	case clip.KindVideo:
		s.Thumb = c.FilePath != "" && a.media != nil
	}
	return s
}

func (a *App) minimalCtxTargetID() string {
	if a.minimalCtxClipID != nil {
		if id := a.minimalCtxClipID.Get(); id != "" {
			return id
		}
	}
	return a.selectedID.Get()
}

func (a *App) minimalSearchActive() bool {
	if a.minimalSearchFocused != nil && a.minimalSearchFocused.Get() {
		return true
	}
	if a.query != nil && a.query.Get() != "" {
		return true
	}
	if a.composing != nil && a.composing.Get() {
		return true
	}
	return false
}

func (a *App) stepMinimalSelection(delta int) {
	list := a.clips.GetUntracked()
	if len(list) == 0 || delta == 0 {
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
	next := min(max(idx+delta, 0), len(list)-1)
	if next == idx {
		return
	}
	a.selectedID.Set(list[next].ID)
	a.blurSearchToPanel()
	animated := a.root == nil || !core.Untracked(a.root, a.root.Env().ReduceMotion)
	a.scrollMinimalToIndex(next, animated)
}

func (a *App) handleMinimalWheel(ev core.WheelEvent) bool {
	if ev.Touchpad {
		return false
	}
	step := minimalWheelStep(float64(ev.Delta.Y))
	if step == 0 {
		return false
	}
	a.stepMinimalSelection(step)
	return true
}

// minimalCardStyle uses pure neutral semantic tokens aligned with Preview Panel:
// the centered selected row highlights with a vivid accent border, while macOS
// uses native behind-window frosted glass materials (BackdropRegular / BackdropThin).
func (a *App) minimalCardStyle(dist int, dark, macOS bool, accent core.Color) core.Style {
	if dist <= 0 {
		border := resolveMinimalAccent(accent, dark)
		borderHover := resolveMinimalAccentHover(border, dark)
		bgAlpha := minimalCardBgAlpha(0)
		hoverAlpha := minimalCardHoverAlpha(0)
		blurRadius := core.Points(18)
		var mat core.BackdropMaterial
		if macOS {
			bgAlpha = minimalMacCardBgAlpha(0)
			hoverAlpha = minimalMacCardHoverAlpha(0)
			blurRadius = 20
			mat = core.BackdropRegular
		}
		return core.Style{
			Background:       ui.ColorRaised.Faded(bgAlpha),
			BorderWidth:      1,
			BorderColor:      border,
			BackdropFilters:  []core.Filter{core.Blur(blurRadius)},
			BackdropMaterial: mat,
			Hover: &core.Style{
				Background:  ui.ColorRaised.Faded(hoverAlpha),
				BorderWidth: 1,
				BorderColor: borderHover,
			},
		}
	}
	if macOS {
		return core.Style{
			Background:       core.ColorBackground.Faded(minimalMacCardBgAlpha(dist)),
			BorderWidth:      core.Zero,
			BorderColor:      core.Transparent,
			BackdropFilters:  []core.Filter{core.Blur(16)},
			BackdropMaterial: core.BackdropThin,
			Hover: &core.Style{
				Background:  core.ColorSurface.Faded(minimalMacCardHoverAlpha(dist)),
				BorderWidth: core.Zero,
				BorderColor: core.Transparent,
			},
		}
	}
	return core.Style{
		Background:  core.ColorBackground.Faded(minimalCardBgAlpha(dist)),
		BorderWidth: core.Zero,
		BorderColor: core.Transparent,
		Hover: &core.Style{
			Background:  core.ColorSurface.Faded(minimalCardHoverAlpha(dist)),
			BorderWidth: core.Zero,
			BorderColor: core.Transparent,
		},
	}
}

func (a *App) minimalPanelView(cx *core.Scope) core.Node {
	// Disable CompactAuto/TouchAuto: Minimal Mode is narrower than ui.CompactWidth
	// (600pt), so CompactAuto turns ui.ContextMenu into a full-window scrim sheet.
	ui.SetAdapt(cx, ui.Adapt{Touch: ui.TouchOff, Compact: ui.CompactOff, System: ui.SystemAuto})
	base.SetScrollbarTheme(cx, ui.ScrollbarTheme(cx))

	a.bindMainPanelLifecycle(cx, func() *desktop.Window { return a.minimalPanel })
	cx.Cleanup(func() {
		if a.stopMinimalScrollGuard != nil {
			a.stopMinimalScrollGuard()
			a.stopMinimalScrollGuard = nil
		}
		a.minimalProgrammaticScroll = false
	})

	wasVisible := false
	cx.Effect(func() {
		vis := a.minimalPanel != nil && a.minimalPanel.Visible()
		if vis && !wasVisible {
			a.minimalSearchRef.Blur()
			idx := a.selectedClipIndex()
			if a.pendingScrollToTop {
				idx = 0
			}
			a.pendingScrollToTop = false
			a.pendingRevealSelected = false
			if len(a.clips.GetUntracked()) > 0 {
				wantID := a.selectedID.GetUntracked()
				a.scrollMinimalToIndex(idx, false)
				cx.AfterFunc(0, func() {
					if cx.Disposed() || a.minimalPanel == nil || !core.Untracked(cx, a.minimalPanel.Visible) || a.selectedID.GetUntracked() != wantID {
						return
					}
					a.scrollMinimalToIndex(idx, false)
				})
			}
		}
		wasVisible = vis
	})

	a.registerMainPanelShortcuts(cx)
	cx.FocusOnTyping(&a.minimalSearchRef)

	dismissBackdrop := core.View{
		TestID:  "minimal-backdrop-dismiss",
		Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOff},
		OnPress: func(core.PressEvent) {
			if !a.isOverlayOpenUntracked() {
				a.hidePanels()
			}
		},
		Style: core.Style{
			Position:   core.Absolute,
			Top:        core.Pt(0),
			Right:      core.Pt(0),
			Bottom:     core.Pt(0),
			Left:       core.Pt(0),
			Background: core.Transparent,
			ZIndex:     0,
		},
	}

	panelStage := ui.ContextMenu{
		TestID: "minimal-context-menu",
		Open:   a.minimalMenuOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			a.minimalMenuOpen.Set(open)
			if !open && a.minimalCtxClipID != nil {
				a.minimalCtxClipID.Set("")
			}
		},
		Trigger: core.View{
			Desktop:         core.DesktopViewProps{WindowDrag: core.WindowDragOff},
			WheelActivation: core.WheelActivation{Source: core.WheelNotches},
			OnWheel:         a.handleMinimalWheel,
			Style: core.Style{
				Width:      core.Pt(MinimalPanelWindowWidth),
				Height:     core.Pt(MinimalPanelWindowHeight),
				Position:   core.Relative,
				Direction:  core.Column,
				Background: core.Transparent,
			},
			Children: []core.Node{
				dismissBackdrop,
				a.minimalTopOverlayNode(cx),
				core.View{
					Style: core.Style{
						Height: core.Pt(minimalDialViewportHeight),
						Margin: core.Edges{Top: minimalTopZoneHeight},
						ZIndex: 1,
					},
					Children: []core.Node{a.minimalClipList(cx)},
				},
			},
		},
		Children: []core.Node{
			ui.MenuItem{
				TestID: "minimal-ctx-pin",
				TextFunc: func() string {
					id := a.minimalCtxTargetID()
					if id != "" && a.isPinned(id) {
						return locales.Unpin(cx)
					}
					return locales.Pin(cx)
				},
				Icon: lucide.Pin,
				Disabled: func() bool {
					return a.minimalCtxTargetID() == ""
				},
				OnSelect: func() {
					if id := a.minimalCtxTargetID(); id != "" {
						a.togglePin(id)
					}
				},
			},
			ui.MenuItem{
				TestID:   "minimal-ctx-delete",
				TextFunc: func() string { return locales.Delete(cx) },
				Icon:     lucide.Trash,
				Variant:  ui.MenuItemDanger,
				Disabled: func() bool {
					return a.minimalCtxTargetID() == ""
				},
				OnSelect: func() {
					if id := a.minimalCtxTargetID(); id != "" {
						a.deleteClip(id)
					}
				},
			},
			ui.MenuSeparator{},
			ui.MenuItem{
				TestID:   "minimal-ctx-always-on-top",
				TextFunc: func() string { return locales.MenuAlwaysOnTop(cx) },
				Checked:  a.alwaysOnTop.Get,
				OnSelect: a.toggleAlwaysOnTop,
			},
			ui.MenuItem{
				TestID:   "minimal-ctx-standard-mode",
				TextFunc: func() string { return locales.MenuStandardMode(cx) },
				Icon:     lucide.PanelLeft,
				OnSelect: func() { a.setMinimalMode(false) },
			},
			ui.MenuItem{
				TestID:   "minimal-ctx-settings",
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
	}

	return core.View{
		TestID:  "minimal-panel",
		Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOff},
		Style: core.Style{
			Width:      core.Pt(MinimalPanelWindowWidth),
			Height:     core.Pt(MinimalPanelWindowHeight),
			Position:   core.Relative,
			Background: core.Transparent,
		},
		Children: []core.Node{
			panelStage,
			a.incognitoExitConfirmDialogNode(cx),
		},
	}
}

func (a *App) minimalClipList(cx *core.Scope) core.Node {
	selectedIdx := core.NewMemo(cx, func() int {
		cur := a.selectedID.Get()
		for i, c := range a.clips.Get() {
			if c.ID == cur {
				return i
			}
		}
		return 0
	})

	rows := core.List{
		Ref:           &a.minimalListRef,
		Viewport:      core.ListViewportParent,
		EstimatedSize: minimalRowHeight,
		Gap:           minimalRowGap,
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
				return minimalRowShape{}
			}
			return a.minimalRowShape(list[i])
		},
		Row: func(cx *core.Scope, r core.ListRow) core.Node {
			return a.minimalClipRowNode(cx, r, selectedIdx)
		},
	}

	return core.Scroll{
		TestID:        "minimal-clip-list",
		Ref:           &a.minimalListScrollRef,
		HideIndicator: true,
		Behavior: core.ScrollBehavior{
			NoBounces:      true,
			SnapToInterval: core.Points(minimalRowStep),
		},
		Style: core.Style{
			Height: core.Pt(minimalDialViewportHeight),
			Mask:   minimalDialScrollMask(),
		},
		OnScroll: func(ev core.ScrollEvent) {
			oy := float64(ev.Offset.Y)
			if a.minimalProgrammaticScroll {
				a.minimalLastScrollY = oy
				a.minimalHasScrollY = true
				return
			}
			if !a.isMinimalMode() || a.minimalPanel == nil || !core.Untracked(cx, a.minimalPanel.Visible) {
				a.minimalLastScrollY = oy
				a.minimalHasScrollY = true
				return
			}
			if !a.minimalHasScrollY || math.Abs(oy-a.minimalLastScrollY) < 0.5 {
				a.minimalLastScrollY = oy
				a.minimalHasScrollY = true
				return
			}
			a.minimalLastScrollY = oy
			a.minimalHasScrollY = true
			list := a.clips.GetUntracked()
			if len(list) == 0 {
				return
			}
			idx := min(max(int(math.Round(oy/minimalRowStep)), 0), len(list)-1)
			if list[idx].ID != a.selectedID.GetUntracked() {
				a.selectedID.Set(list[idx].ID)
			}
		},
		Children: []core.Node{
			core.View{
				Desktop:         core.DesktopViewProps{WindowDrag: core.WindowDragOff},
				WheelActivation: core.WheelActivation{Source: core.WheelNotches},
				OnWheel:         a.handleMinimalWheel,
				OnPress: func(core.PressEvent) {
					if !a.isOverlayOpenUntracked() {
						a.hidePanels()
					}
				},
				Style: core.Style{
					MinHeight: core.Pct(100),
					Padding: core.Edges{
						Top:    minimalDialPadY,
						Bottom: minimalDialPadY,
						Left:   minimalMarginX,
						Right:  minimalMarginX,
					},
				},
				Children: []core.Node{
					core.Show{
						When: func() bool { return len(a.clips.Get()) == 0 },
						Then: func(cx *core.Scope) core.Node { return a.minimalEmptyNode(cx) },
						Else: func(*core.Scope) core.Node { return rows },
					},
				},
			},
		},
	}
}

func (a *App) minimalEmptyNode(cx *core.Scope) core.Node {
	return core.View{
		TestID: "minimal-empty",
		Style: core.Style{
			Width:          core.Pt(minimalColumnWidth),
			Height:         core.Pt(minimalRowHeight),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Padding:        core.Symmetric(minimalRowPadY, minimalRowPadX),
			CornerRadius:   radiusControl,
			BorderCurve:    core.BorderCurveContinuous,
		},
		StyleFunc: func() core.Style {
			return a.minimalCardStyle(1, cx.Env().Dark(), cx.Env().OS() == core.OSMacOS, cx.Palette().Accent)
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string {
					if a.query.Get() != "" || a.kind.Get() != "" {
						return locales.NoMatches(cx)
					}
					return locales.EmptyHistory(cx)
				},
				MaxLines:      1,
				EllipsizeMode: core.EllipsizeTail,
				Style:         typeCaption.Merge(core.Style{Color: core.ColorTextMuted}),
			},
		},
	}
}

// minimalClipRowNode builds one recycled core.List cell with fixed minimalRowHeight
// so dial centering aligns every row exactly on minimalRowStep intervals.
func (a *App) minimalClipRowNode(cx *core.Scope, r core.ListRow, selectedIdx *core.Memo[int]) core.Node {
	c, ok := a.clipRowClip(r)
	if !ok {
		return core.View{}
	}
	shape := a.minimalRowShape(c)

	children := make([]core.Node, 0, 4)
	if shape.Icon {
		children = append(children, a.clipRowIcon(r))
	}

	if shape.Kind == clip.KindImage {
		// Minimal Mode intentionally hides OCR text for Image Clips, showing
		// only the source app icon and aspect-preserving image thumbnail.
		children = append(children, a.minimalImageThumbOrMissing(cx, r))
	} else {
		if shape.Swatch {
			children = append(children, a.clipRowSwatch(r, shape.SwatchAlpha))
		} else if shape.Thumb {
			children = append(children, a.clipRowThumb(r))
		}
		children = append(children, core.Text{
			ContentFunc: func() string {
				cur, ok := a.clipRowClip(r)
				if !ok {
					return ""
				}
				return rowPreviewText(cur)
			},
			MaxLines:      2,
			EllipsizeMode: core.EllipsizeTail,
			Style: typeBody.Merge(core.Style{
				FlexGrow: 1,
				MinWidth: core.Pt(0),
			}),
			StyleFunc: func() core.Style {
				cur, ok := a.clipRowClip(r)
				if ok && rowPreviewAccent(cur) {
					return core.Style{Color: core.ColorAccent}
				}
				return core.Style{}
			},
		})
	}

	children = append(children, core.View{
		TestIDFunc: func() string { return fmt.Sprintf("minimal-pin-badge-%d", r.Index()) },
		Style: core.Style{
			Width:          core.Pt(12),
			Height:         core.Pt(12),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			FlexShrink:     core.NoShrink,
		},
		StyleFunc: func() core.Style {
			cur, ok := a.clipRowClip(r)
			if !ok || !a.isPinned(cur.ID) {
				return core.Style{Display: core.DisplayNone}
			}
			return core.Style{}
		},
		Children: []core.Node{
			core.Icon{
				SVG:   lucide.Pin(),
				Style: core.Style{Width: core.Pt(12), Height: core.Pt(12), Color: core.ColorTextMuted},
			},
		},
	})

	desktopProps := core.DesktopViewProps{WindowDrag: core.WindowDragOff}
	if shape.FileDrag {
		desktopProps.DragFiles = func() []string {
			cur, ok := a.clipRowClip(r)
			if !ok || a.media == nil {
				return nil
			}
			props := a.media.dragFilesProps(cur)
			if props.DragFiles == nil {
				return nil
			}
			return props.DragFiles()
		}
		desktopProps.OnDragFilesEnd = func(core.DragOperation) {}
	}

	return core.View{
		TestIDFunc: func() string { return fmt.Sprintf("minimal-row-%d", r.Index()) },
		Role:       core.RoleButton,
		LabelFunc: func() string {
			cur, ok := a.clipRowClip(r)
			if !ok {
				return ""
			}
			if cur.Kind == clip.KindImage {
				return kindBadgeLabel(cx, cur.Kind)
			}
			return a.clipRowLabel(cx, cur, rowPreviewText(cur))
		},
		Selected: func() bool {
			cur, ok := a.clipRowClip(r)
			return ok && a.selectedID.Get() == cur.ID
		},
		Desktop: desktopProps,
		OnPress: func(ev core.PressEvent) {
			cur, ok := a.clipRowClipUntracked(r)
			if !ok {
				return
			}
			a.selectedID.Set(cur.ID)
			a.blurSearchToPanel()
			animated := a.root == nil || !core.Untracked(a.root, a.root.Env().ReduceMotion)
			a.scrollMinimalToIndex(r.Index(), animated)
			if ev.Clicks >= 2 {
				a.pasteClip(cur.ID)
			}
		},
		OnContextMenu: func(e core.ContextMenuEvent) {
			cur, ok := a.clipRowClipUntracked(r)
			if ok && a.minimalCtxClipID != nil {
				a.minimalCtxClipID.Set(cur.ID)
			}
			e.Decline()
		},
		Style: core.Style{
			Height:       core.Pt(minimalRowHeight),
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Gap:          spaceSM,
			Padding:      core.Symmetric(minimalRowPadY, minimalRowPadX),
			CornerRadius: radiusControl,
			BorderCurve:  core.BorderCurveContinuous,
			Overflow:     core.Hidden,
			Cursor:       core.CursorPointer,
		},
		StyleFunc: func() core.Style {
			cur, ok := a.clipRowClip(r)
			sel := ok && a.selectedID.Get() == cur.ID
			dist := 0
			if !sel {
				dist = r.Index() - selectedIdx.Get()
				if dist < 0 {
					dist = -dist
				}
				if dist < 1 {
					dist = 1
				}
			}
			return a.minimalCardStyle(dist, cx.Env().Dark(), cx.Env().OS() == core.OSMacOS, cx.Palette().Accent)
		},
		Children: children,
	}
}

func (a *App) minimalImageThumbOrMissing(cx *core.Scope, r core.ListRow) core.Node {
	hasImg := func() bool {
		cur, ok := a.clipRowClip(r)
		if !ok || a.media == nil {
			return false
		}
		return !a.clipImageSource(cur).Empty()
	}
	return core.View{
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        spaceSM,
			FlexGrow:   1,
			MinWidth:   core.Pt(0),
		},
		Children: []core.Node{
			core.Image{
				TestIDFunc: func() string { return fmt.Sprintf("minimal-thumb-%d", r.Index()) },
				ResizeMode: core.Cover,
				SourceFunc: func() core.ImageSource {
					cur, ok := a.clipRowClip(r)
					if !ok || a.media == nil {
						return core.ImageSource{}
					}
					return a.clipImageSource(cur)
				},
				StyleFunc: func() core.Style {
					if !hasImg() {
						return core.Style{Display: core.DisplayNone}
					}
					thumbW := core.Points(56)
					if cur, ok := a.clipRowClip(r); ok && a.media != nil {
						if path := a.media.displayPath(cur); path != "" {
							if imgW, imgH, ok := a.media.imageDims(path); ok && imgW > 0 && imgH > 0 {
								w := 36.0 * float64(imgW) / float64(imgH)
								if w < 36.0 {
									w = 36.0
								}
								if w > 180.0 {
									w = 180.0
								}
								thumbW = core.Points(w)
							}
						}
					}
					return core.Style{
						Width:        core.Pt(thumbW),
						Height:       core.Pt(36),
						CornerRadius: radiusControl,
						FlexShrink:   core.NoShrink,
					}
				},
			},
			core.View{
				StyleFunc: func() core.Style {
					if hasImg() {
						return core.Style{Display: core.DisplayNone}
					}
					return core.Style{
						Direction:  core.Row,
						AlignItems: core.AlignCenter,
						Gap:        spaceXS,
						FlexGrow:   1,
						MinWidth:   core.Pt(0),
					}
				},
				Children: []core.Node{
					core.Icon{
						SVG:   lucide.ImageOff(),
						Style: core.Style{Width: core.Pt(14), Height: core.Pt(14), Color: core.ColorTextMuted, FlexShrink: core.NoShrink},
					},
					core.Text{
						TestIDFunc:    func() string { return fmt.Sprintf("minimal-image-missing-%d", r.Index()) },
						ContentFunc:   func() string { return locales.MissingSourceFile(cx) },
						MaxLines:      1,
						EllipsizeMode: core.EllipsizeTail,
						Style:         typeCaption.Merge(core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Color: core.ColorTextMuted}),
					},
				},
			},
		},
	}
}

func (a *App) minimalTopOverlayNode(cx *core.Scope) core.Node {
	kindBarVisible := core.NewSignal(cx, a.kind.GetUntracked() != "")
	var stopKindHide func() bool
	cx.Cleanup(func() {
		if stopKindHide != nil {
			stopKindHide()
			stopKindHide = nil
		}
	})
	cx.Effect(func() {
		curKind := a.kind.Get()
		vis := a.minimalPanel != nil && a.minimalPanel.Visible()
		if stopKindHide != nil {
			stopKindHide()
			stopKindHide = nil
		}
		if !vis {
			kindBarVisible.Set(curKind != "")
			return
		}
		if curKind != "" {
			kindBarVisible.Set(true)
			return
		}
		if kindBarVisible.GetUntracked() {
			stopKindHide = cx.AfterFunc(minimalKindHideDelay, func() {
				stopKindHide = nil
				if a.kind.GetUntracked() == "" {
					kindBarVisible.Set(false)
				}
			})
		}
	})

	return core.View{
		PointerEvents: core.PointerEventsBoxNone,
		Style: core.Style{
			Position: core.Absolute,
			Top:      core.Pt(0),
			Left:     core.Pt(0),
			Right:    core.Pt(0),
			Height:   core.Pt(minimalTopZoneHeight),
			ZIndex:   10,
		},
		Children: []core.Node{
			// Top bar: Incognito badge (left) and reused Standard Mode kind toolbar (right).
			// Visible even when search has text; waits briefly before hiding on All.
			core.View{
				PointerEvents: core.PointerEventsBoxNone,
				Style: core.Style{
					Position:   core.Absolute,
					Top:        core.Pt(4),
					Left:       core.Pt(minimalMarginX),
					Right:      core.Pt(minimalMarginX),
					Height:     core.Pt(minimalTopBarHeight),
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
				},
				Children: []core.Node{
					core.Show{
						When: a.incognito.Get,
						Then: func(cx *core.Scope) core.Node {
							return base.Button{
								TestID:    "minimal-incognito-badge",
								LabelFunc: func() string { return locales.IncognitoActive(cx) },
								Desktop:   core.DesktopViewProps{WindowDrag: core.WindowDragOff},
								OnPress:   func(core.PressEvent) { a.requestExitIncognito() },
								Style: core.Style{
									Direction:     core.Row,
									AlignItems:    core.AlignCenter,
									Gap:           spaceXS,
									Height:        core.Pt(minimalTopBarHeight),
									Padding:       core.Symmetric(0, spaceSM),
									CornerRadius:  radiusControl,
									BorderCurve:   core.BorderCurveContinuous,
									BorderWidth:   core.Zero,
									BorderColor:   core.Transparent,
									Color:         core.ColorTextMuted,
									PointerEvents: core.PointerEventsAuto,
								},
								StyleFunc: func() core.Style {
									if cx.Env().OS() == core.OSMacOS {
										return core.Style{
											Background:       core.ColorSurface.Faded(0.50),
											BackdropFilters:  []core.Filter{core.Blur(20)},
											BackdropMaterial: core.BackdropRegular,
										}
									}
									return core.Style{Background: core.ColorSurface.Faded(0.76)}
								},
								Children: []core.Node{
									core.Icon{
										SVG:   lucide.Ghost(),
										Style: core.Style{Width: core.Pt(12), Height: core.Pt(12), FlexShrink: core.NoShrink},
									},
									core.Text{
										ContentFunc:   func() string { return locales.IncognitoActive(cx) },
										MaxLines:      1,
										EllipsizeMode: core.EllipsizeTail,
										Style:         typeCaption,
									},
								},
							}
						},
					},
					core.Spacer(),
					core.Show{
						When: kindBarVisible.Get,
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "minimal-kind-bar",
								Style: core.Style{
									Height:         core.Pt(minimalTopBarHeight),
									MaxWidth:       core.Pt(240),
									Padding:        core.All(spaceXS),
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									CornerRadius:   radiusControl,
									BorderCurve:    core.BorderCurveContinuous,
									BorderWidth:    core.Zero,
									BorderColor:    core.Transparent,
									PointerEvents:  core.PointerEventsAuto,
									Overflow:       core.Hidden,
								},
								StyleFunc: func() core.Style {
									if cx.Env().OS() == core.OSMacOS {
										return core.Style{
											Background:       core.ColorSurface.Faded(0.50),
											BackdropFilters:  []core.Filter{core.Blur(20)},
											BackdropMaterial: core.BackdropRegular,
										}
									}
									return core.Style{Background: core.ColorSurface.Faded(0.76)}
								},
								Children: []core.Node{
									a.kindIconToolbarNode(cx, false, 0),
								},
							}
						},
					},
				},
			},
			// Keep search field mounted (hidden via opacity + PointerEventsNone) so
			// cx.FocusOnTyping and IME composition capture the very first keystroke.
			core.View{
				TestID: "minimal-search-bar",
				Style: core.Style{
					Position:     core.Absolute,
					Top:          core.Pt(minimalSearchTop),
					Left:         core.Pt(minimalMarginX),
					Width:        core.Pt(minimalColumnWidth),
					Height:       core.Pt(34),
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          spaceSM,
					Padding:      core.Symmetric(0, spaceSM),
					CornerRadius: radiusControl,
					BorderCurve:  core.BorderCurveContinuous,
					BorderWidth:  1,
				},
				StyleFunc: func() core.Style {
					active := a.minimalSearchActive()
					focused := a.minimalSearchFocused != nil && a.minimalSearchFocused.Get()
					dark := cx.Env().Dark()
					macOS := cx.Env().OS() == core.OSMacOS
					st := core.Style{
						Opacity:       core.Alpha(0),
						PointerEvents: core.PointerEventsNone,
						Background:    ui.ColorField.Faded(0.82),
						BorderColor:   ui.ColorFieldBorder,
					}
					if macOS {
						st.Background = ui.ColorField.Faded(0.55)
						st.BackdropFilters = []core.Filter{core.Blur(20)}
						st.BackdropMaterial = core.BackdropRegular
					}
					if active {
						st.Opacity = core.Alpha(1)
						st.PointerEvents = core.PointerEventsAuto
					}
					if focused {
						st.BorderColor = resolveMinimalAccent(cx.Palette().Accent, dark)
					}
					if !cx.Env().ReduceMotion() {
						st.Transition = core.Transition{
							Duration:   150 * time.Millisecond,
							Easing:     core.EaseOut,
							Properties: core.TransitionOpacity,
						}
					}
					return st
				},
				Children: []core.Node{
					core.Icon{
						SVG:   lucide.Search(),
						Style: core.Style{Width: core.Pt(15), Height: core.Pt(15), FlexShrink: core.NoShrink, Color: core.ColorTextMuted},
					},
					ui.Field{
						TestID:              "minimal-search-input",
						Ref:                 &a.minimalSearchRef,
						Value:               a.query.Get,
						OnChange:            func(text string) { a.query.Set(text); a.refresh(false) },
						OnCompositionChange: func(c core.Composition) { a.composing.Set(c.Composing) },
						OnFocus:             func() { a.minimalSearchFocused.Set(true) },
						OnBlur:              func() { a.minimalSearchFocused.Set(false); a.composing.Set(false) },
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
							if !a.minimalSearchFocused.Get() {
								return core.Style{CaretColor: core.RGBA(0xffffff, 0)}
							}
							return core.Style{}
						},
					},
					core.Show{
						When: func() bool { return a.query.Get() != "" },
						Then: func(*core.Scope) core.Node {
							return ui.IconButton{
								TestID:    "minimal-search-clear",
								Icon:      lucide.X,
								Size:      20,
								IconSize:  12,
								LabelFunc: func() string { return locales.ClearSearch(cx) },
								OnPress: func() {
									a.composing.Set(false)
									a.query.Set("")
									a.refresh(false)
									a.minimalSearchRef.Blur()
								},
							}
						},
					},
				},
			},
		},
	}
}
