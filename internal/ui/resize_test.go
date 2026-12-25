package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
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
	area := core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 1440, Height: 900}}
	cur := core.WindowFrame{X: 100, Y: 100, Width: 980, Height: 720, Move: true}
	got := computeResetFrame(cur, area)
	want := core.WindowFrame{X: 200, Y: 200, Width: DefaultMainPanelWidth, Height: DefaultMainPanelHeight, Move: true}
	if got != want {
		t.Fatalf("centered reset = %+v, want %+v", got, want)
	}

	offscreen := core.WindowFrame{X: -100, Y: -50, Width: 640, Height: 420, Move: true}
	got = computeResetFrame(offscreen, area)
	want = core.WindowFrame{X: 0, Y: 0, Width: DefaultMainPanelWidth, Height: DefaultMainPanelHeight, Move: true}
	if got != want {
		t.Fatalf("clamped reset = %+v, want %+v", got, want)
	}

	unmoved := core.WindowFrame{Width: 980, Height: 720, Move: false}
	got = computeResetFrame(unmoved, area)
	want = core.WindowFrame{Width: DefaultMainPanelWidth, Height: DefaultMainPanelHeight, Move: false}
	if got != want {
		t.Fatalf("unmoved reset = %+v, want %+v", got, want)
	}
}
