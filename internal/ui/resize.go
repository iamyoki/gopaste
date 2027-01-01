package ui

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"gopaste/internal/domain/clip"
	"gopaste/internal/locales"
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
	// DefaultSidebarWidth is the default sidebar width in points.
	DefaultSidebarWidth = 310
	// MinSidebarWidth is the minimum allowed sidebar width in points.
	MinSidebarWidth = 260
	// MaxSidebarWidth is the maximum allowed sidebar width in points.
	MaxSidebarWidth = 420

	resizeEdgeThickness core.Points = 4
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

func computeDefaultPanelFrame(display core.DisplayInfo, width, height core.Points) core.WindowFrame {
	screen := display.Frame
	work := display.VisibleFrame
	if screen.Size.Width <= 0 || screen.Size.Height <= 0 {
		screen = work
	}
	if work.Size.Width <= 0 || work.Size.Height <= 0 {
		work = screen
	}
	if screen.Size.Width <= 0 || screen.Size.Height <= 0 {
		return core.WindowFrame{Width: width, Height: height, Move: false}
	}
	x := screen.Origin.X + (screen.Size.Width-width)/2
	y := screen.Origin.Y + screen.Size.Height/3 - height/2
	maxX := work.Origin.X + work.Size.Width - width
	maxY := work.Origin.Y + work.Size.Height - height
	if maxX < work.Origin.X {
		maxX = work.Origin.X
	}
	if maxY < work.Origin.Y {
		maxY = work.Origin.Y
	}
	x = clampPt(x, work.Origin.X, maxX)
	y = clampPt(y, work.Origin.Y, maxY)
	return core.WindowFrame{X: roundPt(x), Y: roundPt(y), Width: width, Height: height, Move: true}
}

func computeResetFrame(cur core.WindowFrame, display core.DisplayInfo) core.WindowFrame {
	w := core.Points(DefaultMainPanelWidth)
	h := core.Points(DefaultMainPanelHeight)
	if def := computeDefaultPanelFrame(display, w, h); def.Move {
		return def
	}
	if !cur.Move {
		return core.WindowFrame{Width: w, Height: h, Move: false}
	}
	x := cur.X + (cur.Width-w)/2
	y := cur.Y + (cur.Height-h)/2
	return core.WindowFrame{X: roundPt(x), Y: roundPt(y), Width: w, Height: h, Move: true}
}

func activeDisplay(cx *core.Scope, frame core.WindowFrame) core.DisplayInfo {
	env := cx.Env()
	if env == nil {
		return core.DisplayInfo{}
	}
	displays := env.Displays()
	if len(displays) == 0 {
		return env.Display()
	}
	center := core.Point{
		X: frame.X + frame.Width/2,
		Y: frame.Y + frame.Height/2,
	}
	for _, d := range displays {
		if d.Frame.Contains(center) {
			return d
		}
	}
	return displays[0]
}

func displayAtPoint(cx *core.Scope, pt core.Point) (core.DisplayInfo, bool) {
	env := cx.Env()
	if env == nil {
		return core.DisplayInfo{}, false
	}
	displays := env.Displays()
	if len(displays) == 0 {
		d := env.Display()
		if d.Frame.Size.Width > 0 && d.Frame.Size.Height > 0 {
			return d, true
		}
		if d.VisibleFrame.Size.Width > 0 && d.VisibleFrame.Size.Height > 0 {
			return d, true
		}
		return core.DisplayInfo{}, false
	}
	for _, d := range displays {
		if d.Frame.Contains(pt) {
			return d, true
		}
	}
	return displays[0], true
}

func (a *App) beginPanelRestoreGuard() {
	if a.stopPanelRestore != nil {
		a.stopPanelRestore()
		a.stopPanelRestore = nil
	}
	a.panelRestoring = true
	if a.root != nil {
		a.root.Run(func() {
			a.stopPanelRestore = a.root.AfterFunc(120*time.Millisecond, func() {
				a.stopPanelRestore = nil
				a.panelRestoring = false
			})
		})
	} else {
		a.panelRestoring = false
	}
}

// WithPanelFrameFunc overrides how trackPanelFrameEffect reads the main panel's
// OS window frame. Headless tests use this because nsgotest overrides
// WindowFrame with the panel's cached placement after ShowAt.
func WithPanelFrameFunc(fn func(cx *core.Scope) core.WindowFrame) AppOption {
	return func(a *App) {
		a.panelFrameFn = fn
	}
}

func (a *App) panelFrame(cx *core.Scope) core.WindowFrame {
	if a.panelFrameFn != nil {
		return a.panelFrameFn(cx)
	}
	return desktop.Frame(cx)
}

type optionalPoint struct {
	set bool
	x   core.Points
	y   core.Points
}

func (p *optionalPoint) setTo(x, y core.Points) {
	p.set = true
	p.x = x
	p.y = y
}

func (p *optionalPoint) clear() {
	p.set = false
	p.x = 0
	p.y = 0
}

func panelAnchorBounds(x, y core.Points) core.Bounds {
	return core.Bounds{
		Origin: core.Point{
			X: x,
			Y: y - nsgoPanelGap,
		},
	}
}

func (a *App) syncPanelAnchor(x, y core.Points) {
	if a.mainPanel == nil {
		return
	}
	if a.panelAnchorPos.set && a.panelAnchorPos.x == x && a.panelAnchorPos.y == y {
		return
	}
	a.panelAnchorPos.setTo(x, y)
	_ = a.mainPanel.MoveTo(panelAnchorBounds(x, y), core.PlaceBottom, core.AlignStart)
}

// syncPanelAnchorBeforeFocus updates NSGo's cached ShowAt anchor right before
// refocusing Main Panel after Preview Panel closes. Never call MoveTo inside
// live frame tracking: MoveTo repositions a visible window immediately and
// fights the OS drag loop (causing severe move/resize flicker after Restore).
func (a *App) syncPanelAnchorBeforeFocus() {
	if !a.panelAnchorPos.set || a.panelMoved == nil || !a.panelMoved.GetUntracked() || !a.panelLastPos.set {
		return
	}
	if a.panelAnchorPos.x == a.panelLastPos.x && a.panelAnchorPos.y == a.panelLastPos.y {
		return
	}
	a.beginPanelRestoreGuard()
	a.syncPanelAnchor(a.panelLastPos.x, a.panelLastPos.y)
}

func (a *App) initPanelSize(cx *core.Scope, w, h float32) {
	a.panelWidth = core.NewSignal(cx, w)
	a.panelHeight = core.NewSignal(cx, h)
	a.panelMoved = core.NewSignal(cx, false)
	a.panelCaretActive = core.NewSignal(cx, false)
	a.panelDefaultPos.clear()
	a.panelLastPos.clear()
	a.panelAnchorPos.clear()
	a.panelTrayPos.clear()
	a.panelCaretPos.clear()
	a.panelFramedByApp = false
	a.panelRestoring = false
	a.stopPanelRestore = nil
}

const (
	nsgoPanelGap     core.Points = 6
	trayCornerMargin core.Points = 12
	caretPanelGap    core.Points = 12
)

func computeCaretPanelFrame(display core.DisplayInfo, caret clip.CaretRect, width, height core.Points) core.WindowFrame {
	work := display.VisibleFrame
	if work.Size.Width <= 0 || work.Size.Height <= 0 {
		work = display.Frame
	}
	if work.Size.Width <= 0 || work.Size.Height <= 0 {
		return core.WindowFrame{Width: width, Height: height, Move: false}
	}

	minX := work.Origin.X
	minY := work.Origin.Y
	workRight := work.Origin.X + work.Size.Width
	workBottom := work.Origin.Y + work.Size.Height
	maxX := max(minX, workRight-width)
	maxY := max(minY, workBottom-height)

	cLeft := core.Points(caret.X)
	cTop := core.Points(caret.Y)
	cWidth := core.Points(max(0, caret.Width))
	cRight := cLeft + cWidth
	cBottom := cTop + core.Points(caret.Height)
	centerX := (cLeft+cRight)/2 - width/2

	var x, y core.Points
	switch {
	case cRight+caretPanelGap >= minX && cRight+caretPanelGap+width <= workRight:
		// 1. Prefer right of caret.
		x = cRight + caretPanelGap
		y = clampPt(cTop, minY, maxY)
	case cLeft-caretPanelGap-width >= minX && cLeft-caretPanelGap <= workRight:
		// 2. Flip to left of caret.
		x = cLeft - caretPanelGap - width
		y = clampPt(cTop, minY, maxY)
	case cBottom+caretPanelGap >= minY && cBottom+caretPanelGap+height <= workBottom:
		// 3. Place below caret when neither side fits.
		x = clampPt(centerX, minX, maxX)
		y = cBottom + caretPanelGap
	case cTop-caretPanelGap-height >= minY && cTop-caretPanelGap <= workBottom:
		// 4. Place above caret when below also overflows.
		x = clampPt(centerX, minX, maxX)
		y = cTop - caretPanelGap - height
	default:
		// 5. Fallback: clamp inside the work area.
		x = clampPt(cRight+caretPanelGap, minX, maxX)
		y = clampPt(cTop, minY, maxY)
	}

	return core.WindowFrame{
		X:      roundPt(x),
		Y:      roundPt(y),
		Width:  width,
		Height: height,
		Move:   true,
	}
}

func (a *App) activePanelSize() (core.Points, core.Points) {
	if a.isMinimalMode() {
		return core.Points(MinimalPanelWindowWidth), core.Points(MinimalPanelWindowHeight)
	}
	return core.Points(a.panelWidth.GetUntracked()), core.Points(a.panelHeight.GetUntracked())
}

// computeCaretMinimalFrame aligns Minimal Mode's centered selected Clip row
// vertically with the caret midpoint and places the visible Clip column edge
// caretPanelGap away from the caret (compensating for minimalMarginX).
func computeCaretMinimalFrame(display core.DisplayInfo, caret clip.CaretRect, width, height core.Points) core.WindowFrame {
	work := display.VisibleFrame
	if work.Size.Width <= 0 || work.Size.Height <= 0 {
		work = display.Frame
	}
	if work.Size.Width <= 0 || work.Size.Height <= 0 {
		return core.WindowFrame{Width: width, Height: height, Move: false}
	}

	minX := work.Origin.X
	minY := work.Origin.Y
	workRight := work.Origin.X + work.Size.Width
	workBottom := work.Origin.Y + work.Size.Height
	maxX := max(minX, workRight-width)
	maxY := max(minY, workBottom-height)

	cLeft := core.Points(caret.X)
	cTop := core.Points(caret.Y)
	cWidth := core.Points(max(0, caret.Width))
	cRight := cLeft + cWidth
	cMidY := cTop + core.Points(max(0, caret.Height))/2

	// Align the dial's centered selected row directly with the caret midpoint.
	y := clampPt(cMidY-minimalSelectedCenterOffset, minY, maxY)

	// Position the visible Clip column edge (offset inward by minimalMarginX) beside the caret.
	colRightX := cRight + caretPanelGap - minimalMarginX
	colLeftX := cLeft - caretPanelGap - (width - minimalMarginX)
	var x core.Points
	switch {
	case colRightX+minimalMarginX >= minX && colRightX+width-minimalMarginX <= workRight:
		x = clampPt(colRightX, minX, maxX)
	case colLeftX+minimalMarginX >= minX && colLeftX+width-minimalMarginX <= workRight:
		x = clampPt(colLeftX, minX, maxX)
	default:
		x = clampPt(colRightX, minX, maxX)
	}

	return core.WindowFrame{
		X:      roundPt(x),
		Y:      roundPt(y),
		Width:  width,
		Height: height,
		Move:   true,
	}
}

func (a *App) showMainPanelAtCaret(caret clip.CaretRect, afterShow func()) {
	win := a.activeMainPanel()
	if win == nil {
		return
	}
	var disp core.DisplayInfo
	if a.root != nil {
		pt := core.Point{
			X: core.Points(caret.X + max(0, caret.Width)/2),
			Y: core.Points(caret.Y + caret.Height/2),
		}
		disp, _ = displayAtPoint(a.root, pt)
		if disp.Frame.Size.Width <= 0 && disp.VisibleFrame.Size.Width <= 0 {
			disp = activeDisplay(a.root, win.Frame())
		}
	}
	w, h := a.activePanelSize()
	if a.isMinimalMode() {
		f := computeCaretMinimalFrame(disp, caret, w, h)
		if !f.Move {
			a.showMainPanelWithFrame(afterShow)
			return
		}
		// Do not mutate Standard Mode's saved placement signals when positioning Minimal Mode.
		_ = win.ShowAt(panelAnchorBounds(f.X, f.Y), core.PlaceBottom, core.AlignStart)
		win.SetFrame(core.WindowFrame{Width: f.Width, Height: f.Height, Move: false})
		if afterShow != nil {
			afterShow()
		}
		return
	}
	f := computeCaretPanelFrame(disp, caret, w, h)
	if !f.Move {
		a.showMainPanelWithFrame(afterShow)
		return
	}
	def := computeDefaultPanelFrame(disp, w, h)
	caretModified := def.Move && isPanelPosModified(float32(f.X), float32(f.Y), float32(def.X), float32(def.Y), true)
	if !a.panelDefaultPos.set && def.Move {
		a.panelDefaultPos.setTo(def.X, def.Y)
	}

	if win == a.mainPanel {
		configureMainPanelWindow(win)
	}
	a.beginPanelRestoreGuard()
	a.panelTrayPos.clear()
	a.panelCaretPos.setTo(f.X, f.Y)
	a.panelAnchorPos.setTo(f.X, f.Y)
	if a.panelCaretActive != nil {
		a.panelCaretActive.Set(caretModified)
	}
	_ = win.ShowAt(panelAnchorBounds(f.X, f.Y), core.PlaceBottom, core.AlignStart)
	if win != a.mainPanel || !isWin32Window(win) || isPanelSizeModified(float32(f.Width), float32(f.Height)) {
		win.SetFrame(core.WindowFrame{Width: f.Width, Height: f.Height, Move: false})
	}
	a.panelFramedByApp = true
	if afterShow != nil {
		afterShow()
	}
}

func computeBottomRightPanelFrame(display core.DisplayInfo, width, height core.Points) core.WindowFrame {
	work := display.VisibleFrame
	if work.Size.Width <= 0 || work.Size.Height <= 0 {
		work = display.Frame
	}
	if work.Size.Width <= 0 || work.Size.Height <= 0 {
		return core.WindowFrame{Width: width, Height: height, Move: false}
	}
	x := work.Origin.X + work.Size.Width - width - trayCornerMargin
	y := work.Origin.Y + work.Size.Height - height - trayCornerMargin
	if x < work.Origin.X {
		x = work.Origin.X
	}
	if y < work.Origin.Y {
		y = work.Origin.Y
	}
	return core.WindowFrame{X: roundPt(x), Y: roundPt(y), Width: width, Height: height, Move: true}
}

func (a *App) showMainPanelAtBottomRight() {
	win := a.activeMainPanel()
	if win == nil {
		return
	}
	if win == a.mainPanel {
		configureMainPanelWindow(win)
	}
	if a.focusRestorer != nil {
		a.focusRestorer.Capture()
	}
	a.panelBlurHiddenAt = 0
	showAtFrame := func(disp core.DisplayInfo) {
		curWin := a.activeMainPanel()
		if curWin == nil {
			return
		}
		w, h := a.activePanelSize()
		f := computeBottomRightPanelFrame(disp, w, h)
		// Guard frame tracking so tray placement does not overwrite the user's
		// remembered hotkey position.
		a.beginPanelRestoreGuard()
		if f.Move {
			a.panelCaretPos.clear()
			if a.panelCaretActive != nil {
				a.panelCaretActive.Set(false)
			}
			a.panelTrayPos.setTo(f.X, f.Y)
			a.panelAnchorPos.setTo(f.X, f.Y)
			_ = curWin.ShowAt(panelAnchorBounds(f.X, f.Y), core.PlaceBottom, core.AlignStart)
			if curWin != a.mainPanel || !isWin32Window(curWin) || isPanelSizeModified(float32(f.Width), float32(f.Height)) {
				curWin.SetFrame(core.WindowFrame{Width: f.Width, Height: f.Height, Move: false})
			}
		} else {
			a.panelTrayPos.clear()
			curWin.Show()
		}
		if curWin != a.mainPanel || !isWin32Window(curWin) {
			curWin.Focus()
		}
		// No search-input focus on show: Space opens Preview Panel and
		// FocusOnTyping gives the first typed key to the active search field.
		a.blurSearchToPanel()
	}
	if a.root == nil {
		showAtFrame(core.DisplayInfo{})
		return
	}
	desktop.CursorPoint(a.root, func(pt core.Point, available bool) {
		curWin := a.activeMainPanel()
		if curWin == nil || a.root == nil || a.root.Disposed() {
			return
		}
		var disp core.DisplayInfo
		if available {
			disp, _ = displayAtPoint(a.root, pt)
		}
		if disp.Frame.Size.Width <= 0 && disp.VisibleFrame.Size.Width <= 0 {
			disp = activeDisplay(a.root, curWin.Frame())
		}
		showAtFrame(disp)
	})
}

func (a *App) showMainPanelWithFrame(afterShow func()) {
	win := a.activeMainPanel()
	if win == nil {
		return
	}
	if win == a.mainPanel {
		configureMainPanelWindow(win)
	}
	finish := func() {
		if afterShow != nil {
			afterShow()
		}
	}
	a.panelTrayPos.clear()
	a.panelCaretPos.clear()
	if a.panelCaretActive != nil {
		a.panelCaretActive.Set(false)
	}
	wPt, hPt := a.activePanelSize()
	if a.isMinimalMode() {
		// Minimal Mode always uses the same upper-third center placement as
		// Standard Mode's default frame, independent of Standard Mode's drag offset.
		var disp core.DisplayInfo
		if a.root != nil {
			disp = activeDisplay(a.root, win.Frame())
		}
		f := computeDefaultPanelFrame(disp, wPt, hPt)
		if f.Move {
			_ = win.ShowAt(panelAnchorBounds(f.X, f.Y), core.PlaceBottom, core.AlignStart)
			win.SetFrame(core.WindowFrame{Width: f.Width, Height: f.Height, Move: false})
		} else {
			win.Show()
		}
		finish()
		if a.root != nil {
			desktop.CursorPoint(a.root, func(pt core.Point, available bool) {
				if !available || a.root == nil || a.root.Disposed() || !a.isMinimalMode() {
					return
				}
				curWin := a.minimalPanel
				if curWin == nil || !core.Untracked(a.root, curWin.Visible) {
					return
				}
				cdisp, ok := displayAtPoint(a.root, pt)
				if !ok {
					return
				}
				next := computeDefaultPanelFrame(cdisp, wPt, hPt)
				if !next.Move {
					return
				}
				cur := curWin.Frame()
				if !cur.Move || isPanelPosModified(float32(cur.X), float32(cur.Y), float32(next.X), float32(next.Y), true) {
					_ = curWin.ShowAt(panelAnchorBounds(next.X, next.Y), core.PlaceBottom, core.AlignStart)
					curWin.SetFrame(core.WindowFrame{Width: next.Width, Height: next.Height, Move: false})
				}
			})
		}
		return
	}
	w, h := float32(wPt), float32(hPt)
	moved := a.panelMoved != nil && a.panelMoved.GetUntracked()
	if moved && a.panelLastPos.set {
		// Use ShowAt so NSGo keeps panelFramed=false and runs SetWindowPos on
		// Show, keeping Windows 11 Acrylic live with zero polling. Only send a
		// follow-up size-only SetFrame when the user actually resized the panel
		// (avoiding a 2px GetClientRect <-> outer-rect bounce on every Show).
		a.beginPanelRestoreGuard()
		x, y := a.panelLastPos.x, a.panelLastPos.y
		a.panelAnchorPos.setTo(x, y)
		_ = win.ShowAt(panelAnchorBounds(x, y), core.PlaceBottom, core.AlignStart)
		if win != a.mainPanel || !isWin32Window(win) || isPanelSizeModified(w, h) {
			win.SetFrame(core.WindowFrame{
				Width:  wPt,
				Height: hPt,
				Move:   false,
			})
		}
		a.panelFramedByApp = true
		finish()
		return
	}
	// If a previous open (e.g. from the system tray) cached a non-default
	// ShowAt anchor, do NOT call bare Show() first—NSGo would flash the panel
	// at the stale bottom-right corner before relocating it to center-top.
	if a.panelAnchorPos.set {
		if a.panelDefaultPos.set {
			a.beginPanelRestoreGuard()
			x, y := a.panelDefaultPos.x, a.panelDefaultPos.y
			a.panelAnchorPos.setTo(x, y)
			_ = win.ShowAt(panelAnchorBounds(x, y), core.PlaceBottom, core.AlignStart)
			if win != a.mainPanel || !isWin32Window(win) || isPanelSizeModified(w, h) {
				win.SetFrame(core.WindowFrame{
					Width:  wPt,
					Height: hPt,
					Move:   false,
				})
			}
			a.panelFramedByApp = true
			finish()
			return
		}
		if a.root != nil {
			showDefault := func(disp core.DisplayInfo) {
				curWin := a.activeMainPanel()
				if curWin == nil {
					return
				}
				cw, ch := a.activePanelSize()
				next := computeDefaultPanelFrame(disp, cw, ch)
				if next.Move {
					a.beginPanelRestoreGuard()
					a.panelDefaultPos.setTo(next.X, next.Y)
					a.panelAnchorPos.setTo(next.X, next.Y)
					_ = curWin.ShowAt(panelAnchorBounds(next.X, next.Y), core.PlaceBottom, core.AlignStart)
					curWin.SetFrame(core.WindowFrame{Width: next.Width, Height: next.Height, Move: false})
					a.panelFramedByApp = true
				} else {
					curWin.Show()
				}
				finish()
			}
			desktop.CursorPoint(a.root, func(pt core.Point, available bool) {
				curWin := a.activeMainPanel()
				if curWin == nil || a.root == nil || a.root.Disposed() {
					return
				}
				var disp core.DisplayInfo
				if available {
					disp, _ = displayAtPoint(a.root, pt)
				}
				if disp.Frame.Size.Width <= 0 && disp.VisibleFrame.Size.Width <= 0 {
					disp = activeDisplay(a.root, curWin.Frame())
				}
				showDefault(disp)
			})
			return
		}
	}
	win.Show()
	finish()
	if !a.panelFramedByApp || a.root == nil {
		return
	}
	desktop.CursorPoint(a.root, func(pt core.Point, available bool) {
		curWin := a.activeMainPanel()
		if !available || curWin == nil || a.root == nil || a.root.Disposed() {
			return
		}
		if !core.Untracked(a.root, curWin.Visible) {
			return
		}
		if a.panelMoved != nil && a.panelMoved.GetUntracked() {
			return
		}
		disp, ok := displayAtPoint(a.root, pt)
		if !ok {
			return
		}
		cw, ch := a.activePanelSize()
		next := computeDefaultPanelFrame(disp, cw, ch)
		if !next.Move {
			return
		}
		cur := curWin.Frame()
		sizeMod := curWin == a.mainPanel && isPanelSizeModified(float32(cur.Width), float32(cur.Height))
		if !cur.Move || isPanelPosModified(float32(cur.X), float32(cur.Y), float32(next.X), float32(next.Y), true) || sizeMod {
			a.beginPanelRestoreGuard()
			a.panelDefaultPos.setTo(next.X, next.Y)
			a.panelAnchorPos.setTo(next.X, next.Y)
			_ = curWin.ShowAt(panelAnchorBounds(next.X, next.Y), core.PlaceBottom, core.AlignStart)
			curWin.SetFrame(core.WindowFrame{Width: next.Width, Height: next.Height, Move: false})
		}
	})
}

func (a *App) trackPanelFrameEffect(cx *core.Scope) {
	wasFrameVisible := false
	cx.Effect(func() {
		vis := a.mainPanel != nil && a.mainPanel.Visible()
		f := a.panelFrame(cx)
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
		if a.panelTrayPos.set {
			if !isPanelPosModified(fx, fy, float32(a.panelTrayPos.x), float32(a.panelTrayPos.y), true) {
				prevMoved := a.panelMoved != nil && a.panelMoved.GetUntracked()
				var saveX, saveY float32
				if prevMoved && a.panelLastPos.set {
					saveX, saveY = float32(a.panelLastPos.x), float32(a.panelLastPos.y)
				}
				if isPanelSizeModified(fw, fh) {
					a.savePanelFrame(fw, fh, saveX, saveY, prevMoved)
				} else {
					a.savePanelFrame(0, 0, saveX, saveY, prevMoved)
				}
				return
			}
			a.panelTrayPos.clear()
			justShown = false
			if !a.panelDefaultPos.set {
				disp := activeDisplay(cx, f)
				if def := computeDefaultPanelFrame(disp, f.Width, f.Height); def.Move {
					a.panelDefaultPos.setTo(def.X, def.Y)
				}
			}
		}
		if a.panelCaretPos.set {
			if !isPanelPosModified(fx, fy, float32(a.panelCaretPos.x), float32(a.panelCaretPos.y), true) {
				return
			}
			a.panelCaretPos.clear()
			if a.panelCaretActive != nil {
				a.panelCaretActive.Set(false)
			}
			justShown = false
			if !a.panelDefaultPos.set {
				disp := activeDisplay(cx, f)
				if def := computeDefaultPanelFrame(disp, f.Width, f.Height); def.Move {
					a.panelDefaultPos.setTo(def.X, def.Y)
				}
			}
		}
		isMovedFlag := a.panelMoved != nil && a.panelMoved.GetUntracked()
		if justShown && !isMovedFlag {
			// On the very first Show of a fresh HWND, desktop.Frame(cx) can
			// briefly report (0, 0) before NSGo's presentFirst()/placePanel()
			// moves the panel to center-top. Skip latching (0, 0) so the real
			// default position isn't misread as user movement (restore-size-btn).
			if f.X != 0 || f.Y != 0 {
				a.panelDefaultPos.setTo(f.X, f.Y)
			}
			return
		}
		if !a.panelDefaultPos.set {
			if isMovedFlag {
				a.panelLastPos.setTo(f.X, f.Y)
				a.savePanelFrame(fw, fh, fx, fy, true)
				return
			}
			if f.X != 0 || f.Y != 0 {
				a.panelDefaultPos.setTo(f.X, f.Y)
			}
			return
		}
		moved := isPanelPosModified(fx, fy, float32(a.panelDefaultPos.x), float32(a.panelDefaultPos.y), true)
		if a.panelMoved != nil && a.panelMoved.GetUntracked() != moved {
			a.panelMoved.Set(moved)
		}
		if moved {
			a.panelLastPos.setTo(f.X, f.Y)
		} else {
			a.panelLastPos.clear()
		}
		if moved || isPanelSizeModified(fw, fh) {
			a.savePanelFrame(fw, fh, fx, fy, moved)
		} else {
			a.savePanelFrame(0, 0, 0, 0, false)
		}
	})
}

// savePanelFrame is intentionally a no-op: Main Panel size and position are
// kept strictly in runtime memory so every fresh launch starts cleanly at the
// canonical default geometry without stale OS frame drift persisted to disk.
func (a *App) savePanelFrame(_, _, _, _ float32, _ bool) {}

func isSidebarWidthModified(w core.Points) bool {
	return math.Abs(float64(w-core.Points(DefaultSidebarWidth))) > panelSizeEpsilon
}

// setSidebarWidth applies a sidebar width change in memory only, like Main
// Panel position and size; every launch starts from DefaultSidebarWidth.
func (a *App) setSidebarWidth(w core.Points) {
	w = clampPt(roundPt(w), core.Points(MinSidebarWidth), core.Points(MaxSidebarWidth))
	if a.sidebarWidth != nil {
		a.sidebarWidth.Set(w)
	}
}

func (a *App) savePanelSize(w, h float32) {
	var x, y float32
	moved := false
	if a.panelTrayPos.set {
		moved = a.panelMoved != nil && a.panelMoved.GetUntracked()
		if moved && a.panelLastPos.set {
			x, y = float32(a.panelLastPos.x), float32(a.panelLastPos.y)
		}
		a.savePanelFrame(w, h, x, y, moved)
		return
	}
	if a.mainPanel != nil {
		f := a.mainPanel.Frame()
		if f.Move {
			x, y = float32(f.X), float32(f.Y)
			if a.panelDefaultPos.set {
				moved = isPanelPosModified(x, y, float32(a.panelDefaultPos.x), float32(a.panelDefaultPos.y), true)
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
	disp := activeDisplay(cx, cur)
	next := computeResetFrame(cur, disp)
	hasDisplay := disp.Frame.Size.Width > 0 && disp.Frame.Size.Height > 0 || disp.VisibleFrame.Size.Width > 0 && disp.VisibleFrame.Size.Height > 0
	if !hasDisplay && a.panelDefaultPos.set && cur.Move {
		next.X = a.panelDefaultPos.x
		next.Y = a.panelDefaultPos.y
		next.Move = true
	}
	a.beginPanelRestoreGuard()
	if next.Move {
		a.panelDefaultPos.setTo(next.X, next.Y)
	}
	prevW, prevH := a.panelWidth.GetUntracked(), a.panelHeight.GetUntracked()
	a.panelWidth.Set(DefaultMainPanelWidth)
	a.panelHeight.Set(DefaultMainPanelHeight)
	a.setSidebarWidth(core.Points(DefaultSidebarWidth))
	if a.panelMoved != nil {
		a.panelMoved.Set(false)
	}
	a.panelLastPos.clear()
	a.panelAnchorPos.clear()
	a.panelTrayPos.clear()
	a.panelCaretPos.clear()
	if a.panelCaretActive != nil {
		a.panelCaretActive.Set(false)
	}
	if a.mainPanel != nil {
		configureMainPanelWindow(a.mainPanel)
		a.mainPanel.SetFrame(next)
		if next.Move {
			a.panelFramedByApp = true
		}
		if !isPanelSizeModified(prevW, prevH) {
			refreshMainPanelBackdrop(a.mainPanel)
		}
	}
	a.savePanelFrame(0, 0, 0, 0, false)
}

func (a *App) restoreSizeButton(cx *core.Scope) core.Node {
	return core.Show{
		When: func() bool {
			sizeMod := isPanelSizeModified(a.panelWidth.Get(), a.panelHeight.Get())
			posMod := a.panelMoved != nil && a.panelMoved.Get()
			caretMod := a.panelCaretActive != nil && a.panelCaretActive.Get()
			sidebarMod := a.sidebarWidth != nil && isSidebarWidthModified(a.sidebarWidth.Get())
			return sizeMod || posMod || caretMod || sidebarMod
		},
		Then: func(cx *core.Scope) core.Node {
			return ui.IconButton{
				TestID:    "restore-size-btn",
				Icon:      lucide.RotateCcwSquare,
				Size:      26,
				IconSize:  14,
				LabelFunc: func() string { return locales.RestoreSizeTooltip(cx) },
				Tooltip:   func() string { return locales.RestoreSizeTooltip(cx) },
				OnPress:   func() { a.restorePanelSize(cx) },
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
				if next.Move {
					a.panelFramedByApp = true
				}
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
				if next.Move && !a.panelTrayPos.set {
					a.panelFramedByApp = true
					if a.panelDefaultPos.set && isPanelPosModified(float32(next.X), float32(next.Y), float32(a.panelDefaultPos.x), float32(a.panelDefaultPos.y), true) {
						a.panelLastPos.setTo(next.X, next.Y)
					}
				}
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
