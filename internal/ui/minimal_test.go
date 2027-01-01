package ui

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"gopaste/internal/domain/clip"
)

func TestMinimalLayoutTokensAndDialGeometry(t *testing.T) {
	// Vertical padding and gap step down one semantic tier from Standard Mode's spaceSM (8pt) to spaceXS (4pt).
	if minimalRowPadY != spaceXS || minimalRowGap != spaceXS {
		t.Fatalf("expected minimalRowPadY=%v and minimalRowGap=%v == spaceXS (%v)", minimalRowPadY, minimalRowGap, spaceXS)
	}
	if minimalRowPadX != spaceSM {
		t.Fatalf("expected minimalRowPadX=%v == spaceSM (%v)", minimalRowPadX, spaceSM)
	}
	if MinimalPanelWindowWidth != minimalColumnWidth+2*minimalMarginX {
		t.Fatalf("window width mismatch: %v != %v + 2*%v", MinimalPanelWindowWidth, minimalColumnWidth, minimalMarginX)
	}
	if MinimalPanelWindowHeight != 376 {
		t.Fatalf("expected compact window height 376, got %v", MinimalPanelWindowHeight)
	}
	if minimalDialPadY != 122 || minimalSelectedCenterOffset != 224 {
		t.Fatalf("expected minimalDialPadY=122 and minimalSelectedCenterOffset=224, got %v and %v", minimalDialPadY, minimalSelectedCenterOffset)
	}
}

func TestMinimalWheelStepDirection(t *testing.T) {
	// Windows WM_MOUSEWHEEL reports negative Delta.Y when scrolling down.
	if got := minimalWheelStep(-33); got != 1 {
		t.Fatalf("expected scroll down (-33) -> +1, got %d", got)
	}
	if got := minimalWheelStep(33); got != -1 {
		t.Fatalf("expected scroll up (+33) -> -1, got %d", got)
	}
	if got := minimalWheelStep(0); got != 0 {
		t.Fatalf("expected zero delta -> 0, got %d", got)
	}
}

func TestMinimalDialScrollMaskStops(t *testing.T) {
	mask := minimalDialScrollMask()
	if mask == nil || mask.Kind != core.GradientLinear || mask.Angle != 180 {
		t.Fatalf("expected vertical linear gradient mask, got %+v", mask)
	}
	wantStops := []core.ColorStop{
		{Color: core.RGBA(0, 0), At: core.Pct(0)},
		{Color: core.RGBA(0, 1), At: core.Pct(22)},
		{Color: core.RGBA(0, 1), At: core.Pct(78)},
		{Color: core.RGBA(0, 0), At: core.Pct(100)},
	}
	if len(mask.Stops) != len(wantStops) {
		t.Fatalf("expected %d stops, got %d", len(wantStops), len(mask.Stops))
	}
	for i, want := range wantStops {
		if mask.Stops[i] != want {
			t.Fatalf("stop[%d]: got %+v, want %+v", i, mask.Stops[i], want)
		}
	}
}

func TestResolveMinimalAccent(t *testing.T) {
	// Windows 11 Light Bloom muted auto-accent (#526472, chroma=32) falls back to Electric Utility Blue.
	if got := resolveMinimalAccent(core.RGB(0x526472), false); got != core.DefaultTheme().Light.Accent {
		t.Fatalf("muted light accent got %08x, want %08x", got, core.DefaultTheme().Light.Accent)
	}
	if got := resolveMinimalAccent(core.RGB(0x526472), true); got != core.DefaultTheme().Dark.Accent {
		t.Fatalf("muted dark accent got %08x, want %08x", got, core.DefaultTheme().Dark.Accent)
	}
	if got := resolveMinimalAccent(0, false); got != core.DefaultTheme().Light.Accent {
		t.Fatalf("zero accent got %08x, want %08x", got, core.DefaultTheme().Light.Accent)
	}
	// Vibrant OS accent (#0078d4) is preserved.
	if got := resolveMinimalAccent(core.RGB(0x0078d4), false); got != core.RGB(0x0078d4) {
		t.Fatalf("vibrant accent got %08x, want %08x", got, core.RGB(0x0078d4))
	}
}

func TestMinimalCardStyleAccentBorderAndMacGlass(t *testing.T) {
	// Non-macOS light mode with muted OS accent falls back to #007aff with no shadows.
	selLight := ((*App)(nil)).minimalCardStyle(0, false, false, core.RGB(0x526472))
	if selLight.Background != ui.ColorRaised.Faded(0.80) {
		t.Fatalf("expected selected background ColorRaised.Faded(0.80), got %v", selLight.Background)
	}
	if selLight.BorderWidth != 1 || selLight.BorderColor != core.DefaultTheme().Light.Accent {
		t.Fatalf("expected vivid light accent border, got width=%v color=%08x", selLight.BorderWidth, selLight.BorderColor)
	}
	if selLight.Shadows != nil {
		t.Fatalf("expected no shadows on selected card, got %+v", selLight.Shadows)
	}
	if len(selLight.BackdropFilters) == 0 {
		t.Fatal("expected backdrop blur on selected card")
	}
	if selLight.BackdropMaterial != 0 {
		t.Fatalf("expected no macOS BackdropMaterial when macOS=false, got %v", selLight.BackdropMaterial)
	}

	// macOS uses BackdropRegular on selected card and BackdropThin on unselected cards with glass tint alphas.
	macSel := ((*App)(nil)).minimalCardStyle(0, true, true, core.RGB(0x0a84ff))
	if macSel.BackdropMaterial != core.BackdropRegular {
		t.Fatalf("expected BackdropRegular on macOS selected card, got %v", macSel.BackdropMaterial)
	}
	if macSel.Background != ui.ColorRaised.Faded(0.55) {
		t.Fatalf("expected macOS selected glass tint 0.55, got %v", macSel.Background)
	}
	macIdle := ((*App)(nil)).minimalCardStyle(1, true, true, core.RGB(0x0a84ff))
	if macIdle.BackdropMaterial != core.BackdropThin {
		t.Fatalf("expected BackdropThin on macOS unselected card, got %v", macIdle.BackdropMaterial)
	}
	if macIdle.Background != core.ColorBackground.Faded(0.38) {
		t.Fatalf("expected macOS unselected glass tint 0.38, got %v", macIdle.Background)
	}
	if macIdle.Shadows != nil || macIdle.BorderWidth != core.Zero {
		t.Fatalf("expected borderless shadow-free macOS unselected card, got %+v", macIdle)
	}

	wantAlphas := []struct {
		dist  int
		alpha float32
		hover float32
	}{
		{1, 0.60, 0.72},
		{2, 0.42, 0.56},
		{3, 0.26, 0.40},
		{5, 0.26, 0.40},
	}
	prev := float32(0.80)
	for _, tc := range wantAlphas {
		st := ((*App)(nil)).minimalCardStyle(tc.dist, true, false, core.RGB(0x0a84ff))
		if st.Background != core.ColorBackground.Faded(tc.alpha) {
			t.Fatalf("dist=%d: expected background ColorBackground.Faded(%v), got %v", tc.dist, tc.alpha, st.Background)
		}
		if st.BorderWidth != core.Zero || st.BorderColor != core.Transparent || st.Shadows != nil {
			t.Fatalf("dist=%d: expected borderless shadow-free unselected card, got width=%v color=%v shadows=%v", tc.dist, st.BorderWidth, st.BorderColor, st.Shadows)
		}
		if st.Hover == nil || st.Hover.Background != core.ColorSurface.Faded(tc.hover) {
			t.Fatalf("dist=%d: expected hover ColorSurface.Faded(%v), got %+v", tc.dist, tc.hover, st.Hover)
		}
		if tc.alpha > prev {
			t.Fatalf("dist=%d: expected non-increasing opacity %v <= %v", tc.dist, tc.alpha, prev)
		}
		prev = tc.alpha
	}
}

func TestComputeCaretMinimalFrameAlignsCenteredSelectedRow(t *testing.T) {
	disp := core.DisplayInfo{
		Frame:        core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 1440, Height: 900}},
		VisibleFrame: core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 1440, Height: 860}},
	}
	caret := clip.CaretRect{X: 200, Y: 390, Width: 2, Height: 20}
	f := computeCaretMinimalFrame(disp, caret, MinimalPanelWindowWidth, MinimalPanelWindowHeight)
	if !f.Move {
		t.Fatal("expected Move=true")
	}
	selectedCenterY := f.Y + minimalSelectedCenterOffset
	if math.Abs(float64(selectedCenterY-400)) > 1 {
		t.Fatalf("expected centered selected row aligned to caret midY=400, got %v (frame=%+v)", selectedCenterY, f)
	}
	wantRightX := core.Points(202) + caretPanelGap - minimalMarginX
	if math.Abs(float64(f.X-wantRightX)) > 1 {
		t.Fatalf("expected Clip column edge caretPanelGap right of caret (x=%v), got x=%v", wantRightX, f.X)
	}

	rightCaret := clip.CaretRect{X: 1320, Y: 400, Width: 2, Height: 20}
	rf := computeCaretMinimalFrame(disp, rightCaret, MinimalPanelWindowWidth, MinimalPanelWindowHeight)
	columnRightEdge := rf.X + rf.Width - minimalMarginX
	if columnRightEdge > 1320 {
		t.Fatalf("expected Clip column flipped left of caret x=1320, got columnRightEdge=%v", columnRightEdge)
	}
}
