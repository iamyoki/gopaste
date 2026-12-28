package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

func TestClampZoomAndPanOffset(t *testing.T) {
	if got := clampZoom(10); got != imageZoomMin {
		t.Fatalf("clampZoom(10) = %d, want %d", got, imageZoomMin)
	}
	if got := clampZoom(900); got != imageZoomMax {
		t.Fatalf("clampZoom(900) = %d, want %d", got, imageZoomMax)
	}
	if got := clampZoom(150); got != 150 {
		t.Fatalf("clampZoom(150) = %d, want 150", got)
	}

	x, y := clampPanOffset(500, -500, 100)
	if x != 0 || y != 0 {
		t.Fatalf("clampPanOffset(500,-500,100) = (%v,%v), want (0,0)", x, y)
	}

	x, y = clampPanOffset(1000, -1000, 200)
	if x != core.Points(previewImageBaseW/2) || y != core.Points(-previewImageBaseH/2) {
		t.Fatalf("clampPanOffset(1000,-1000,200) = (%v,%v), want (%v,%v)",
			x, y, previewImageBaseW/2, -previewImageBaseH/2)
	}

	x, y = clampPanOffsetFor(300, -300, 150, 900, 500, 600, 400)
	if x != 150 || y != -50 {
		t.Fatalf("clampPanOffsetFor overflow = (%v,%v), want (150,-50)", x, y)
	}
}

func TestFittedPreviewImageSize(t *testing.T) {
	w, h := fittedPreviewImageSize(1600, 800, 720, 440)
	if w != 720 || h != 360 {
		t.Fatalf("fittedPreviewImageSize = (%v,%v), want (720,360)", w, h)
	}

	w, h = fittedPreviewImageSize(0, 0, 720, 440)
	if w != 720 || h != 440 {
		t.Fatalf("fittedPreviewImageSize(0,0) = (%v,%v), want (720,440)", w, h)
	}
}

func TestSliceUTF16WithSurrogatePair(t *testing.T) {
	s := "a😀b" // UTF-16: ['a', high, low, 'b']
	if got := sliceUTF16(s, 1, 3); got != "😀" {
		t.Fatalf("sliceUTF16(emoji) = %q, want 😀", got)
	}
	if got := sliceUTF16(s, -2, 10); got != s {
		t.Fatalf("sliceUTF16(clamped) = %q, want %q", got, s)
	}
	if got := sliceUTF16(s, 3, 2); got != "" {
		t.Fatalf("sliceUTF16(empty) = %q, want empty", got)
	}
}

func TestFormatPlaybackDuration(t *testing.T) {
	tests := []struct {
		in   time.Duration
		want string
	}{
		{-5 * time.Second, "0:00"},
		{9 * time.Second, "0:09"},
		{75 * time.Second, "1:15"},
		{3661 * time.Second, "1:01:01"},
	}
	for _, tc := range tests {
		if got := formatPlaybackDuration(tc.in); got != tc.want {
			t.Fatalf("formatPlaybackDuration(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
