package ui

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"gopaste/internal/domain/clip"
	"gopaste/internal/platform"
	"gopaste/locales"
)

const (
	// DefaultMainPanelWidth is the default main panel width in points.
	DefaultMainPanelWidth = 780
	// DefaultMainPanelHeight is the default main panel height in points.
	DefaultMainPanelHeight = 520
	// MinMainPanelWidth is the minimum allowed main panel width in points.
	MinMainPanelWidth = 640
	// MinMainPanelHeight is the minimum allowed main panel height in points.
	MinMainPanelHeight = 420
	// MaxMainPanelWidth is the maximum allowed main panel width in points.
	MaxMainPanelWidth = 1600
	// MaxMainPanelHeight is the maximum allowed main panel height in points.
	MaxMainPanelHeight = 1200

	resizeEdgeThickness core.Points = 6
	resizeCornerSize    core.Points = 12
	panelSizeEpsilon                = 1
)

type resizeDir uint8

const (
	resizeN resizeDir = 1 << iota
	resizeS
	resizeE
	resizeW

	resizeNE = resizeN | resizeE
	resizeNW = resizeN | resizeW
	resizeSE = resizeS | resizeE
	resizeSW = resizeS | resizeW
)

func clampPt(v, minV, maxV core.Points) core.Points {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

func roundPt(v core.Points) core.Points {
	return core.Points(math.Round(float64(v)))
}

func initialPanelSize(savedW, savedH float32) (float32, float32) {
	w := float32(DefaultMainPanelWidth)
	if savedW > 0 {
		w = float32(clampPt(core.Points(savedW), MinMainPanelWidth, MaxMainPanelWidth))
	}
	h := float32(DefaultMainPanelHeight)
	if savedH > 0 {
		h = float32(clampPt(core.Points(savedH), MinMainPanelHeight, MaxMainPanelHeight))
	}
	return w, h
}

func isPanelSizeModified(w, h float32) bool {
	if w <= 0 || h <= 0 {
		return false
	}
	return float32(math.Abs(float64(w-DefaultMainPanelWidth))) > panelSizeEpsilon ||
		float32(math.Abs(float64(h-DefaultMainPanelHeight))) > panelSizeEpsilon
}

func isPanelPosModified(x, y, defX, defY float32, hasDefault bool) bool {
	if !hasDefault {
		return false
	}
	return float32(math.Abs(float64(x-defX))) > panelSizeEpsilon ||
		float32(math.Abs(float64(y-defY))) > panelSizeEpsilon
}

func computeResizedFrame(
	start core.WindowFrame,
	dir resizeDir,
	dx, dy core.Points,
	minW, minH, maxW, maxH core.Points,
) core.WindowFrame {
	x, y := start.X, start.Y
	w, h := start.Width, start.Height

	if dir&resizeE != 0 {
		w = clampPt(roundPt(start.Width+dx), minW, maxW)
	}
	if dir&resizeW != 0 {
		right := start.X + start.Width
		w = clampPt(roundPt(start.Width-dx), minW, maxW)
		if start.Move {
			x = right - w
		}
	}
	if dir&resizeS != 0 {
		h = clampPt(roundPt(start.Height+dy), minH, maxH)
	}
	if dir&resizeN != 0 {
		bottom := start.Y + start.Height
		h = clampPt(roundPt(start.Height-dy), minH, maxH)
		if start.Move {
			y = bottom - h
		}
	}

	if !start.Move {
		return core.WindowFrame{Width: w, Height: h, Move: false}
	}
	return core.WindowFrame{X: x, Y: y, Width: w, Height: h, Move: true}
}

func computeResetFrame(cur core.WindowFrame, area core.Bounds) core.WindowFrame {
	w := core.Points(DefaultMainPanelWidth)
	h := core.Points(DefaultMainPanelHeight)
	if !cur.Move {
		return core.WindowFrame{Width: w, Height: h, Move: false}
	}
	x := cur.X + (cur.Width-w)/2
	y := cur.Y + (cur.Height-h)/2
	if area.Size.Width > 0 && area.Size.Height > 0 {
		maxX := area.Origin.X + area.Size.Width - w
		maxY := area.Origin.Y + area.Size.Height - h
		if maxX < area.Origin.X {
			maxX = area.Origin.X
		}
		if maxY < area.Origin.Y {
			maxY = area.Origin.Y
		}
		x = clampPt(x, area.Origin.X, maxX)
		y = clampPt(y, area.Origin.Y, maxY)
	}
	return core.WindowFrame{X: roundPt(x), Y: roundPt(y), Width: w, Height: h, Move: true}
}

func activeDisplayArea(cx *core.Scope, frame core.WindowFrame) core.Bounds {
	env := cx.Env()
	if env == nil {
		return core.Bounds{}
	}
	displays := env.Displays()
	if len(displays) == 0 {
		d := env.Display()
		if d.VisibleFrame.Size.Width > 0 && d.VisibleFrame.Size.Height > 0 {
			return d.VisibleFrame
		}
		return d.Frame
	}
	center := core.Point{
		X: frame.X + frame.Width/2,
		Y: frame.Y + frame.Height/2,
	}
	chosen := displays[0]
	for _, d := range displays {
		if d.Frame.Contains(center) {
			chosen = d
			break
		}
	}
	if chosen.VisibleFrame.Size.Width > 0 && chosen.VisibleFrame.Size.Height > 0 {
		return chosen.VisibleFrame
	}
	return chosen.Frame
}

func (a *App) initPanelSize(cx *core.Scope, w, h float32, prefs clip.Settings) {
	a.panelWidth = core.NewSignal(cx, w)
	a.panelHeight = core.NewSignal(cx, h)
	a.panelMoved = core.NewSignal(cx, prefs.PanelMoved)
	a.panelDefaultPosSet = false
	a.panelDefaultX = 0
	a.panelDefaultY = 0
	a.panelRestoring = false
}

func (a *App) savePanelFrame(w, h, x, y float32, moved bool) {
	if a.settings != nil {
		cur := a.settings.prefs.GetUntracked()
		if cur.PanelWidth == w && cur.PanelHeight == h && cur.PanelX == x && cur.PanelY == y && cur.PanelMoved == moved {
			return
		}
		cur.PanelWidth = w
		cur.PanelHeight = h
		cur.PanelX = x
		cur.PanelY = y
		cur.PanelMoved = moved
		a.settings.prefs.Set(cur)
		a.persistSettingsAsync(cur)
		return
	}
	if a.settingsStore == nil {
		return
	}
	cur := clip.DefaultSettings(platform.DefaultHotKey(a.root.Env().OS()))
	cur.PanelWidth = w
	cur.PanelHeight = h
	cur.PanelX = x
	cur.PanelY = y
	cur.PanelMoved = moved
	a.persistSettingsAsync(cur)
}

func (a *App) savePanelSize(w, h float32) {
	var x, y float32
	moved := false
	if a.mainPanel != nil {
		f := a.mainPanel.Frame()
		if f.Move {
			x, y = float32(f.X), float32(f.Y)
			if a.panelDefaultPosSet {
				moved = isPanelPosModified(x, y, a.panelDefaultX, a.panelDefaultY, true)
			} else {
				moved = a.panelMoved != nil && a.panelMoved.GetUntracked()
			}
		}
	}
	if a.panelMoved != nil && a.panelMoved.GetUntracked() != moved {
		a.panelMoved.Set(moved)
	}
	a.savePanelFrame(w, h, x, y, moved)
}

func (a *App) restorePanelSize(cx *core.Scope) {
	var cur core.WindowFrame
	if a.mainPanel != nil {
		cur = a.mainPanel.Frame()
	}
	if cur.Width <= 0 || cur.Height <= 0 {
		cur.Width = core.Points(a.panelWidth.GetUntracked())
		cur.Height = core.Points(a.panelHeight.GetUntracked())
	}
	next := computeResetFrame(cur, activeDisplayArea(cx, cur))
	if a.panelDefaultPosSet && cur.Move {
		next.X = core.Points(a.panelDefaultX)
		next.Y = core.Points(a.panelDefaultY)
		next.Move = true
	} else if next.Move {
		a.panelDefaultX = float32(next.X)
		a.panelDefaultY = float32(next.Y)
		a.panelDefaultPosSet = true
	}
	a.panelRestoring = true
	a.panelWidth.Set(DefaultMainPanelWidth)
	a.panelHeight.Set(DefaultMainPanelHeight)
	if a.panelMoved != nil {
		a.panelMoved.Set(false)
	}
	if a.mainPanel != nil {
		a.mainPanel.SetFrame(next)
	}
	a.savePanelFrame(0, 0, 0, 0, false)
	if a.root != nil {
		a.root.Run(func() {
			a.root.AfterFunc(120*time.Millisecond, func() {
				a.panelRestoring = false
			})
		})
	} else {
		a.panelRestoring = false
	}
}

func (a *App) restoreSizeButton(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool {
			sizeMod := isPanelSizeModified(a.panelWidth.Get(), a.panelHeight.Get())
			posMod := a.panelMoved != nil && a.panelMoved.Get()
			return sizeMod || posMod
		},
		Then: func(cx *core.Scope) core.Node {
			return ui.Tooltip{
				Placement: core.PlaceTop,
				TextFunc:  func() string { return locales.RestoreSizeTooltip(cx) },
				Trigger: base.Button{
					TestID:    "restore-size-btn",
					LabelFunc: func() string { return locales.RestoreSizeTooltip(cx) },
					Desktop:   core.DesktopViewProps{WindowDrag: core.WindowDragOff},
					OnPress:   func(core.PressEvent) { a.restorePanelSize(cx) },
					Style: core.Style{
						Height:         core.Pt(24),
						Padding:        core.Symmetric(0, 6),
						CornerRadius:   6,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						FlexShrink:     core.NoShrink,
						Color:          colors.Muted(),
						Hover: &core.Style{
							Background: colors.Inset(),
							Color:      colors.Text(),
						},
						Active: &core.Style{
							Background: colors.Line(),
							Color:      colors.Text(),
						},
					},
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string { return locales.RestoreSize(cx) },
							MaxLines:    1,
							Style:       ui.TypeCaption,
						},
					},
				},
			}
		},
	}
}

type resizeHandleSpec struct {
	testID string
	dir    resizeDir
	cursor core.Cursor
	style  core.Style
}

func (a *App) resizeHandlesNode(_ *core.Scope) core.Node {
	edge := core.Pt(resizeEdgeThickness)
	corner := core.Pt(resizeCornerSize)

	specs := []resizeHandleSpec{
		{
			testID: "resize-handle-n",
			dir:    resizeN,
			cursor: core.CursorRowResize,
			style:  core.Style{Position: core.Absolute, Top: core.Pt(0), Left: corner, Right: corner, Height: edge, ZIndex: 1000},
		},
		{
			testID: "resize-handle-s",
			dir:    resizeS,
			cursor: core.CursorRowResize,
			style:  core.Style{Position: core.Absolute, Bottom: core.Pt(0), Left: corner, Right: corner, Height: edge, ZIndex: 1000},
		},
		{
			testID: "resize-handle-e",
			dir:    resizeE,
			cursor: core.CursorColResize,
			style:  core.Style{Position: core.Absolute, Right: core.Pt(0), Top: corner, Bottom: corner, Width: edge, ZIndex: 1000},
		},
		{
			testID: "resize-handle-w",
			dir:    resizeW,
			cursor: core.CursorColResize,
			style:  core.Style{Position: core.Absolute, Left: core.Pt(0), Top: corner, Bottom: corner, Width: edge, ZIndex: 1000},
		},
		{
			testID: "resize-handle-nw",
			dir:    resizeNW,
			cursor: core.CursorNwseResize,
			style:  core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Width: corner, Height: corner, ZIndex: 1001},
		},
		{
			testID: "resize-handle-se",
			dir:    resizeSE,
			cursor: core.CursorNwseResize,
			style:  core.Style{Position: core.Absolute, Bottom: core.Pt(0), Right: core.Pt(0), Width: corner, Height: corner, ZIndex: 1001},
		},
		{
			testID: "resize-handle-ne",
			dir:    resizeNE,
			cursor: core.CursorNeswResize,
			style:  core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Width: corner, Height: corner, ZIndex: 1001},
		},
		{
			testID: "resize-handle-sw",
			dir:    resizeSW,
			cursor: core.CursorNeswResize,
			style:  core.Style{Position: core.Absolute, Bottom: core.Pt(0), Left: core.Pt(0), Width: corner, Height: corner, ZIndex: 1001},
		},
	}

	handles := make([]core.Node, 0, len(specs))
	for _, spec := range specs {
		handles = append(handles, a.makeResizeHandle(spec))
	}

	return core.View{
		PointerEvents: core.PointerEventsBoxNone,
		Style: core.Style{
			Position: core.Absolute,
			Top:      core.Pt(0),
			Right:    core.Pt(0),
			Bottom:   core.Pt(0),
			Left:     core.Pt(0),
			ZIndex:   1000,
		},
		Children: handles,
	}
}

func (a *App) makeResizeHandle(spec resizeHandleSpec) core.Node {
	var (
		dragging    bool
		startFrame  core.WindowFrame
		startScreen core.Point
	)
	st := spec.style
	st.Cursor = spec.cursor
	st.Background = core.Transparent

	return core.View{
		TestID:        spec.testID,
		Desktop:       core.DesktopViewProps{WindowDrag: core.WindowDragOff},
		PanActivation: core.PanActivation{ActiveOffsetX: 1, ActiveOffsetY: 1},
		Style:         st,
		OnPan: func(ev core.PanEvent) {
			if a.mainPanel == nil {
				return
			}
			switch ev.Phase {
			case core.GestureBegan:
				dragging = true
				startFrame = a.mainPanel.Frame()
				if startFrame.Width <= 0 || startFrame.Height <= 0 {
					startFrame.Width = core.Points(a.panelWidth.GetUntracked())
					startFrame.Height = core.Points(a.panelHeight.GetUntracked())
				}
				// Subtract Translation so both native drags (slop-adjusted) and headless Pan (single translation) anchor accurately.
				startScreen = core.Point{
					X: ev.ScreenPosition.X - ev.Translation.X,
					Y: ev.ScreenPosition.Y - ev.Translation.Y,
				}
			case core.GestureChanged:
				if !dragging {
					return
				}
				dx := ev.ScreenPosition.X - startScreen.X
				dy := ev.ScreenPosition.Y - startScreen.Y
				next := computeResizedFrame(startFrame, spec.dir, dx, dy, core.Points(MinMainPanelWidth), core.Points(MinMainPanelHeight), core.Points(MaxMainPanelWidth), core.Points(MaxMainPanelHeight))
				a.panelWidth.Set(float32(next.Width))
				a.panelHeight.Set(float32(next.Height))
				a.mainPanel.SetFrame(next)
			case core.GestureEnded:
				if !dragging {
					return
				}
				dragging = false
				dx := ev.ScreenPosition.X - startScreen.X
				dy := ev.ScreenPosition.Y - startScreen.Y
				next := computeResizedFrame(startFrame, spec.dir, dx, dy, core.Points(MinMainPanelWidth), core.Points(MinMainPanelHeight), core.Points(MaxMainPanelWidth), core.Points(MaxMainPanelHeight))
				a.panelWidth.Set(float32(next.Width))
				a.panelHeight.Set(float32(next.Height))
				a.mainPanel.SetFrame(next)
				if isPanelSizeModified(float32(next.Width), float32(next.Height)) {
					a.savePanelSize(float32(next.Width), float32(next.Height))
				} else {
					a.savePanelSize(0, 0)
				}
			case core.GestureCancelled:
				if !dragging {
					return
				}
				dragging = false
				a.panelWidth.Set(float32(startFrame.Width))
				a.panelHeight.Set(float32(startFrame.Height))
				a.mainPanel.SetFrame(startFrame)
			}
		},
	}
}
