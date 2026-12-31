package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"

	"gopaste/internal/domain/clip"
)

func TestComputeResizedFrameAllEightDirections(t *testing.T) {
	start := core.WindowFrame{X: 200, Y: 150, Width: 780, Height: 520, Move: true}
	tests := []struct {
		name string
		dir  resizeDir
		dx   core.Points
		dy   core.Points
		want core.WindowFrame
	}{
		{
			name: "E grows width keeps origin",
			dir:  resizeE, dx: 120, dy: 40,
			want: core.WindowFrame{X: 200, Y: 150, Width: 900, Height: 520, Move: true},
		},
		{
			name: "W grows width pins right edge",
			dir:  resizeW, dx: -100, dy: 40,
			want: core.WindowFrame{X: 100, Y: 150, Width: 880, Height: 520, Move: true},
		},
		{
			name: "S grows height keeps origin",
			dir:  resizeS, dx: 40, dy: 80,
			want: core.WindowFrame{X: 200, Y: 150, Width: 780, Height: 600, Move: true},
		},
		{
			name: "N grows height pins bottom edge",
			dir:  resizeN, dx: 40, dy: -60,
			want: core.WindowFrame{X: 200, Y: 90, Width: 780, Height: 580, Move: true},
		},
		{
			name: "SE grows both keeps origin",
			dir:  resizeSE, dx: 120, dy: 80,
			want: core.WindowFrame{X: 200, Y: 150, Width: 900, Height: 600, Move: true},
		},
		{
			name: "NE grows width and height upward pins bottom-left",
			dir:  resizeNE, dx: 120, dy: -60,
			want: core.WindowFrame{X: 200, Y: 90, Width: 900, Height: 580, Move: true},
		},
		{
			name: "SW grows width leftward and height downward pins top-right",
			dir:  resizeSW, dx: -100, dy: 80,
			want: core.WindowFrame{X: 100, Y: 150, Width: 880, Height: 600, Move: true},
		},
		{
			name: "NW grows both pins bottom-right",
			dir:  resizeNW, dx: -100, dy: -60,
			want: core.WindowFrame{X: 100, Y: 90, Width: 880, Height: 580, Move: true},
		},
		{
			name: "SE clamps to min size",
			dir:  resizeSE, dx: -500, dy: -500,
			want: core.WindowFrame{X: 200, Y: 150, Width: MinMainPanelWidth, Height: MinMainPanelHeight, Move: true},
		},
		{
			name: "NW clamps to min size pinning bottom-right",
			dir:  resizeNW, dx: 500, dy: 500,
			want: core.WindowFrame{
				X: 200 + 780 - MinMainPanelWidth, Y: 150 + 520 - MinMainPanelHeight,
				Width: MinMainPanelWidth, Height: MinMainPanelHeight, Move: true,
			},
		},
		{
			name: "SE clamps to max size",
			dir:  resizeSE, dx: 2000, dy: 2000,
			want: core.WindowFrame{X: 200, Y: 150, Width: MaxMainPanelWidth, Height: MaxMainPanelHeight, Move: true},
		},
		{
			name: "NW clamps to max size pinning bottom-right",
			dir:  resizeNW, dx: -2000, dy: -2000,
			want: core.WindowFrame{
				X: 200 + 780 - MaxMainPanelWidth, Y: 150 + 520 - MaxMainPanelHeight,
				Width: MaxMainPanelWidth, Height: MaxMainPanelHeight, Move: true,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := computeResizedFrame(start, tc.dir, tc.dx, tc.dy, MinMainPanelWidth, MinMainPanelHeight, MaxMainPanelWidth, MaxMainPanelHeight)
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestComputeResizedFramePreservesUnmoved(t *testing.T) {
	start := core.WindowFrame{Width: 780, Height: 520, Move: false}
	got := computeResizedFrame(start, resizeNW, -100, -80, MinMainPanelWidth, MinMainPanelHeight, MaxMainPanelWidth, MaxMainPanelHeight)
	want := core.WindowFrame{Width: 880, Height: 600, Move: false}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestPanelSizeModifiedAndInitialClamp(t *testing.T) {
	for _, tc := range []struct {
		w, h float32
		want bool
	}{
		{0, 0, false},
		{DefaultMainPanelWidth, DefaultMainPanelHeight, false},
		{DefaultMainPanelWidth + 0.5, DefaultMainPanelHeight - 0.5, false},
		{DefaultMainPanelWidth + 2, DefaultMainPanelHeight, true},
		{DefaultMainPanelWidth, DefaultMainPanelHeight - 2, true},
		{940, 640, true},
	} {
		if got := isPanelSizeModified(tc.w, tc.h); got != tc.want {
			t.Fatalf("isPanelSizeModified(%v, %v) = %v, want %v", tc.w, tc.h, got, tc.want)
		}
	}

	if w, h := initialPanelSize(0, 0); w != DefaultMainPanelWidth || h != DefaultMainPanelHeight {
		t.Fatalf("initialPanelSize(0,0) = (%v,%v)", w, h)
	}
	if w, h := initialPanelSize(300, 200); w != MinMainPanelWidth || h != MinMainPanelHeight {
		t.Fatalf("initialPanelSize(300,200) = (%v,%v)", w, h)
	}
	if w, h := initialPanelSize(3000, 2000); w != MaxMainPanelWidth || h != MaxMainPanelHeight {
		t.Fatalf("initialPanelSize(3000,2000) = (%v,%v)", w, h)
	}
	if w, h := initialPanelSize(940, 640); w != 940 || h != 640 {
		t.Fatalf("initialPanelSize(940,640) = (%v,%v)", w, h)
	}
}

func TestComputeResetFrameCentersAndClamps(t *testing.T) {
	primary := core.DisplayInfo{
		Frame:        core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 1440, Height: 900}},
		VisibleFrame: core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 1440, Height: 860}},
	}
	moved := core.WindowFrame{X: 60, Y: 500, Width: 980, Height: 720, Move: true}
	got := computeResetFrame(moved, primary)
	// Horizontal center: (1440-780)/2 = 330; vertical upper 1/3: 900/3 - 520/2 = 40.
	want := core.WindowFrame{X: 330, Y: 40, Width: DefaultMainPanelWidth, Height: DefaultMainPanelHeight, Move: true}
	if got != want {
		t.Fatalf("primary reset = %+v, want %+v", got, want)
	}

	secondary := core.DisplayInfo{
		Frame:        core.Bounds{Origin: core.Point{X: 1440, Y: 100}, Size: core.Size{Width: 1200, Height: 800}},
		VisibleFrame: core.Bounds{Origin: core.Point{X: 1440, Y: 140}, Size: core.Size{Width: 1200, Height: 740}},
	}
	got = computeResetFrame(core.WindowFrame{X: 1500, Y: 500, Width: 800, Height: 600, Move: true}, secondary)
	// X: 1440 + (1200-780)/2 = 1650; Y: 100 + 800/3 - 260 ≈ 106.7, clamped to VisibleFrame top 140.
	want = core.WindowFrame{X: 1650, Y: 140, Width: DefaultMainPanelWidth, Height: DefaultMainPanelHeight, Move: true}
	if got != want {
		t.Fatalf("secondary clamped reset = %+v, want %+v", got, want)
	}

	noDisplay := core.DisplayInfo{}
	unmoved := core.WindowFrame{Width: 980, Height: 720, Move: false}
	got = computeResetFrame(unmoved, noDisplay)
	want = core.WindowFrame{Width: DefaultMainPanelWidth, Height: DefaultMainPanelHeight, Move: false}
	if got != want {
		t.Fatalf("unmoved reset without display = %+v, want %+v", got, want)
	}
	fallbackMoved := core.WindowFrame{X: 100, Y: 100, Width: 980, Height: 720, Move: true}
	got = computeResetFrame(fallbackMoved, noDisplay)
	want = core.WindowFrame{X: 200, Y: 200, Width: DefaultMainPanelWidth, Height: DefaultMainPanelHeight, Move: true}
	if got != want {
		t.Fatalf("moved fallback reset without display = %+v, want %+v", got, want)
	}
}

func TestComputeCaretPanelFrameAvoidanceAndCustomSize(t *testing.T) {
	display := core.DisplayInfo{
		Frame:        core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 1440, Height: 900}},
		VisibleFrame: core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 1440, Height: 860}},
	}

	tests := []struct {
		name  string
		disp  core.DisplayInfo
		caret clip.CaretRect
		w, h  core.Points
		want  core.WindowFrame
	}{
		{
			name:  "prefers right of caret",
			disp:  display,
			caret: clip.CaretRect{X: 100, Y: 120, Width: 2, Height: 20},
			w:     DefaultMainPanelWidth, h: DefaultMainPanelHeight,
			want: core.WindowFrame{X: 114, Y: 120, Width: 780, Height: 520, Move: true},
		},
		{
			name:  "selection anchors from right edge",
			disp:  display,
			caret: clip.CaretRect{X: 100, Y: 120, Width: 80, Height: 20},
			w:     DefaultMainPanelWidth, h: DefaultMainPanelHeight,
			want: core.WindowFrame{X: 192, Y: 120, Width: 780, Height: 520, Move: true},
		},
		{
			name:  "clamps vertically to VisibleFrame bottom",
			disp:  display,
			caret: clip.CaretRect{X: 100, Y: 700, Width: 2, Height: 20},
			w:     DefaultMainPanelWidth, h: DefaultMainPanelHeight,
			want: core.WindowFrame{X: 114, Y: 340, Width: 780, Height: 520, Move: true},
		},
		{
			name:  "flips to left when right overflows",
			disp:  display,
			caret: clip.CaretRect{X: 900, Y: 120, Width: 2, Height: 20},
			w:     DefaultMainPanelWidth, h: DefaultMainPanelHeight,
			want: core.WindowFrame{X: 108, Y: 120, Width: 780, Height: 520, Move: true},
		},
		{
			name:  "places below when neither right nor left fits",
			disp:  display,
			caret: clip.CaretRect{X: 700, Y: 100, Width: 2, Height: 20},
			w:     DefaultMainPanelWidth, h: DefaultMainPanelHeight,
			want: core.WindowFrame{X: 311, Y: 132, Width: 780, Height: 520, Move: true},
		},
		{
			name:  "places above when right left and below overflow",
			disp:  display,
			caret: clip.CaretRect{X: 700, Y: 700, Width: 2, Height: 20},
			w:     DefaultMainPanelWidth, h: DefaultMainPanelHeight,
			want: core.WindowFrame{X: 311, Y: 168, Width: 780, Height: 520, Move: true},
		},
		{
			name: "clamps inside work area on very small display",
			disp: core.DisplayInfo{
				Frame:        core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 900, Height: 600}},
				VisibleFrame: core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 900, Height: 560}},
			},
			caret: clip.CaretRect{X: 450, Y: 280, Width: 2, Height: 20},
			w:     DefaultMainPanelWidth, h: DefaultMainPanelHeight,
			want: core.WindowFrame{X: 120, Y: 40, Width: 780, Height: 520, Move: true},
		},
		{
			name:  "user-resized wider panel flips left earlier than default",
			disp:  display,
			caret: clip.CaretRect{X: 600, Y: 120, Width: 2, Height: 20},
			w:     1000, h: 680,
			// Right: 614 + 1000 = 1614 > 1440 (overflows); Left: 600 - 12 - 1000 = -412 < 0 (overflows)
			// Below: 140 + 680 = 820 <= 860 (fits!). Centered X: 601 - 500 = 101.
			want: core.WindowFrame{X: 101, Y: 152, Width: 1000, Height: 680, Move: true},
		},
		{
			name:  "user-resized wider panel flips left when left still fits",
			disp:  display,
			caret: clip.CaretRect{X: 1100, Y: 100, Width: 2, Height: 20},
			w:     1000, h: 680,
			// Right overflows, Left: 1100 - 12 - 1000 = 88 >= 0 (fits!).
			want: core.WindowFrame{X: 88, Y: 100, Width: 1000, Height: 680, Move: true},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := computeCaretPanelFrame(tc.disp, tc.caret, tc.w, tc.h)
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}
