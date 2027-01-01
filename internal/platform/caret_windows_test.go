//go:build windows

package platform

import (
	"context"
	"math"
	"testing"
	"time"

	"gopaste/internal/domain/clip"
)

func almostEqual(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func TestPhysicalRectToLogical(t *testing.T) {
	t.Run("single 100 percent monitor", func(t *testing.T) {
		found := []caretFoundMonitor{
			{monitor: 1, info: caretMonitorInfoEx{rcMonitor: guiThreadRect{0, 0, 1920, 1080}, dwFlags: monitorFlagPrimary}},
		}
		layouts := layoutMonitorRects(found, []float64{1.0})
		got, ok := physicalRectToLogical(clip.CaretRect{X: 300, Y: 200, Width: 2, Height: 20}, layouts, 1)
		if !ok {
			t.Fatal("expected ok")
		}
		if got != (clip.CaretRect{X: 300, Y: 200, Width: 2, Height: 20}) {
			t.Fatalf("got %+v", got)
		}
	})

	t.Run("single 150 percent monitor", func(t *testing.T) {
		found := []caretFoundMonitor{
			{monitor: 1, info: caretMonitorInfoEx{rcMonitor: guiThreadRect{0, 0, 2880, 1800}, dwFlags: monitorFlagPrimary}},
		}
		layouts := layoutMonitorRects(found, []float64{1.5})
		got, ok := physicalRectToLogical(clip.CaretRect{X: 450, Y: 300, Width: 0, Height: 30}, layouts, 1)
		if !ok {
			t.Fatal("expected ok")
		}
		if !almostEqual(got.X, 300, 0.01) || !almostEqual(got.Y, 200, 0.01) || got.Width != 0 || !almostEqual(got.Height, 20, 0.01) {
			t.Fatalf("got %+v, want {X:300 Y:200 W:0 H:20}", got)
		}
	})

	t.Run("mixed DPI dual monitors 100 percent and 200 percent", func(t *testing.T) {
		found := []caretFoundMonitor{
			{monitor: 1, info: caretMonitorInfoEx{rcMonitor: guiThreadRect{0, 0, 1920, 1080}, dwFlags: monitorFlagPrimary}},
			{monitor: 2, info: caretMonitorInfoEx{rcMonitor: guiThreadRect{1920, 0, 5760, 2160}, dwFlags: 0}},
		}
		layouts := layoutMonitorRects(found, []float64{1.0, 2.0})
		// Secondary origin in logical points uses least scale (1.0): X=1920, Y=0.
		// Point (2320, 400) is (+400, +400) px inside monitor 2 -> (+200, +200) pt.
		got, ok := physicalRectToLogical(clip.CaretRect{X: 2320, Y: 400, Width: 4, Height: 40}, layouts, 2)
		if !ok {
			t.Fatal("expected ok")
		}
		if !almostEqual(got.X, 2120, 0.01) || !almostEqual(got.Y, 200, 0.01) || !almostEqual(got.Width, 2, 0.01) || !almostEqual(got.Height, 20, 0.01) {
			t.Fatalf("got %+v, want {X:2120 Y:200 W:2 H:20}", got)
		}
	})

	t.Run("secondary monitor left of primary with negative coords", func(t *testing.T) {
		found := []caretFoundMonitor{
			{monitor: 1, info: caretMonitorInfoEx{rcMonitor: guiThreadRect{0, 0, 2560, 1440}, dwFlags: monitorFlagPrimary}},
			{monitor: 2, info: caretMonitorInfoEx{rcMonitor: guiThreadRect{-1920, 0, 0, 1080}, dwFlags: 0}},
		}
		layouts := layoutMonitorRects(found, []float64{1.5, 1.0})
		// least scale is 1.0 -> secondary origin is (-1920, 0).
		got, ok := physicalRectToLogical(clip.CaretRect{X: -1000, Y: 250, Width: 2, Height: 18}, layouts, 2)
		if !ok {
			t.Fatal("expected ok")
		}
		if !almostEqual(got.X, -1000, 0.01) || !almostEqual(got.Y, 250, 0.01) || !almostEqual(got.Width, 2, 0.01) || !almostEqual(got.Height, 18, 0.01) {
			t.Fatalf("got %+v, want {X:-1000 Y:250 W:2 H:18}", got)
		}
	})
}

func TestIsValidCaretRect(t *testing.T) {
	cases := []struct {
		name string
		r    clip.CaretRect
		want bool
	}{
		{"zero-width vertical caret", clip.CaretRect{X: 100, Y: 200, Width: 0, Height: 18}, true},
		{"selection rect", clip.CaretRect{X: 100, Y: 200, Width: 120, Height: 18}, true},
		{"zero height rejected", clip.CaretRect{X: 100, Y: 200, Width: 2, Height: 0}, false},
		{"negative height rejected", clip.CaretRect{X: 100, Y: 200, Width: 2, Height: -10}, false},
		{"negative width rejected", clip.CaretRect{X: 100, Y: 200, Width: -5, Height: 18}, false},
		{"NaN rejected", clip.CaretRect{X: math.NaN(), Y: 200, Width: 2, Height: 18}, false},
		{"Inf rejected", clip.CaretRect{X: 100, Y: math.Inf(1), Width: 2, Height: 18}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isValidCaretRect(tc.r); got != tc.want {
				t.Fatalf("isValidCaretRect(%+v) = %v, want %v", tc.r, got, tc.want)
			}
		})
	}
}

func TestWindowsCaretLocatorTimeoutAndOwnPIDGuard(t *testing.T) {
	t.Run("own PID returns false immediately", func(t *testing.T) {
		slowCalled := false
		loc := &windowsCaretLocator{
			ownPID:        42,
			timeout:       50 * time.Millisecond,
			getForeground: func() uintptr { return 1001 },
			windowPID:     func(uintptr) uint32 { return 42 },
			probeWin32: func(uintptr) (clip.CaretRect, uintptr, uintptr, bool) {
				t.Fatal("probeWin32 should not run for own PID")
				return clip.CaretRect{}, 0, 0, false
			},
			probeSlow: func(uintptr, uintptr, uintptr) (clip.CaretRect, bool) {
				slowCalled = true
				return clip.CaretRect{}, false
			},
		}
		if _, ok := loc.CaretBounds(context.Background()); ok || slowCalled {
			t.Fatal("expected own PID guard to return false without probing")
		}
	})

	t.Run("slow probe times out within budget", func(t *testing.T) {
		release := make(chan struct{})
		defer close(release)
		loc := &windowsCaretLocator{
			ownPID:        42,
			timeout:       25 * time.Millisecond,
			getForeground: func() uintptr { return 1001 },
			windowPID:     func(uintptr) uint32 { return 99 },
			probeWin32:    func(uintptr) (clip.CaretRect, uintptr, uintptr, bool) { return clip.CaretRect{}, 0, 0, false },
			probeSlow: func(uintptr, uintptr, uintptr) (clip.CaretRect, bool) {
				<-release
				return clip.CaretRect{X: 10, Y: 20, Width: 2, Height: 18}, true
			},
		}
		start := time.Now()
		if _, ok := loc.CaretBounds(context.Background()); ok {
			t.Fatal("expected timeout to return ok=false")
		}
		if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
			t.Fatalf("timeout took too long: %v", elapsed)
		}
	})
}

func TestTightCaretAndCharRectGuards(t *testing.T) {
	elemBox := clip.CaretRect{X: 100, Y: 200, Width: 800, Height: 36}

	t.Run("isTightCaretRect", func(t *testing.T) {
		cases := []struct {
			name string
			r    clip.CaretRect
			want bool
		}{
			{"thin blinking caret", clip.CaretRect{X: 150, Y: 208, Width: 0, Height: 20}, true},
			{"2px caret bar", clip.CaretRect{X: 150, Y: 208, Width: 2, Height: 20}, true},
			{"block cursor", clip.CaretRect{X: 150, Y: 208, Width: 12, Height: 20}, true},
			{"full wide input box rejected", clip.CaretRect{X: 100, Y: 200, Width: 800, Height: 36}, false},
			{"multi-char wide rect rejected", clip.CaretRect{X: 100, Y: 208, Width: 120, Height: 20}, false},
			{"tall pane rect rejected", clip.CaretRect{X: 100, Y: 200, Width: 10, Height: 600}, false},
			{"75% of narrow wide element rejected", clip.CaretRect{X: 100, Y: 200, Width: 75, Height: 60}, false},
		}
		narrowElem := clip.CaretRect{X: 100, Y: 200, Width: 100, Height: 60}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				box := elemBox
				if tc.name == "75% of narrow wide element rejected" {
					box = narrowElem
				}
				if got := isTightCaretRect(tc.r, box, true); got != tc.want {
					t.Fatalf("isTightCaretRect(%+v, %+v) = %v, want %v", tc.r, box, got, tc.want)
				}
			})
		}
	})

	t.Run("isTightCharRect", func(t *testing.T) {
		cases := []struct {
			name string
			r    clip.CaretRect
			want bool
		}{
			{"narrow ASCII char", clip.CaretRect{X: 150, Y: 208, Width: 10, Height: 20}, true},
			{"CJK wide char", clip.CaretRect{X: 150, Y: 208, Width: 28, Height: 24}, true},
			{"large font single char", clip.CaretRect{X: 150, Y: 208, Width: 60, Height: 28}, true},
			{"full wide input box rejected", clip.CaretRect{X: 100, Y: 200, Width: 800, Height: 36}, false},
			{"75% of elemBox rejected", clip.CaretRect{X: 100, Y: 200, Width: 610, Height: 36}, false},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := isTightCharRect(tc.r, elemBox, true); got != tc.want {
					t.Fatalf("isTightCharRect(%+v, %+v) = %v, want %v", tc.r, elemBox, got, tc.want)
				}
			})
		}
	})

	t.Run("collapseEmptyBoxCaret", func(t *testing.T) {
		single := collapseEmptyBoxCaret(clip.CaretRect{X: 100, Y: 200, Width: 800, Height: 36})
		if single != (clip.CaretRect{X: 100, Y: 200, Width: 0, Height: 36}) {
			t.Fatalf("single-line collapse = %+v", single)
		}
		multi := collapseEmptyBoxCaret(clip.CaretRect{X: 100, Y: 200, Width: 800, Height: 300})
		if multi != (clip.CaretRect{X: 100, Y: 200, Width: 0, Height: maxEmptyBoxCaretHeight}) {
			t.Fatalf("multiline collapse = %+v", multi)
		}
	})
}

func TestCaretControlTypeGuards(t *testing.T) {
	for _, ct := range []int32{uiaEditControlTypeID, uiaComboBoxControlTypeID, uiaDocumentControlTypeID, uiaCustomControlTypeID} {
		if !isEditableCaretControlType(ct) {
			t.Fatalf("expected controlType %d editable", ct)
		}
	}
	for _, ct := range []int32{50032 /*Window*/, 50033 /*Pane*/, 50020 /*Text*/, 50000 /*Button*/} {
		if isEditableCaretControlType(ct) {
			t.Fatalf("expected controlType %d rejected", ct)
		}
	}
	if !allowEmptyBoxCaretFallback(uiaEditControlTypeID) || !allowEmptyBoxCaretFallback(uiaComboBoxControlTypeID) {
		t.Fatal("expected Edit and ComboBox to allow empty-box fallback")
	}
	if allowEmptyBoxCaretFallback(uiaDocumentControlTypeID) || allowEmptyBoxCaretFallback(uiaCustomControlTypeID) {
		t.Fatal("expected Document and Custom NOT to collapse empty outer bounds")
	}
}

func TestResolveDegenerateCaretRect(t *testing.T) {
	elemBox := clip.CaretRect{X: 100, Y: 200, Width: 800, Height: 36}

	t.Run("direct tight caret returns zero-width rect", func(t *testing.T) {
		got, ok := resolveDegenerateCaretRect(elemBox, true, true, degenerateCaretProbes{
			directRect: func() (clip.CaretRect, bool) {
				return clip.CaretRect{X: 240, Y: 208, Width: 2, Height: 20}, true
			},
			prevCharRect: func() (clip.CaretRect, bool, bool) {
				t.Fatal("prevCharRect should not run when direct caret is tight")
				return clip.CaretRect{}, false, false
			},
		})
		if !ok || got != (clip.CaretRect{X: 240, Y: 208, Width: 0, Height: 20}) {
			t.Fatalf("got (%+v, %v)", got, ok)
		}
	})

	t.Run("wide direct rect falls back to previous char right edge", func(t *testing.T) {
		got, ok := resolveDegenerateCaretRect(elemBox, true, true, degenerateCaretProbes{
			directRect: func() (clip.CaretRect, bool) {
				return elemBox, true
			},
			prevCharRect: func() (clip.CaretRect, bool, bool) {
				return clip.CaretRect{X: 220, Y: 208, Width: 11, Height: 20}, true, true
			},
		})
		if !ok || got != (clip.CaretRect{X: 231, Y: 208, Width: 0, Height: 20}) {
			t.Fatalf("got (%+v, %v), want right edge of prev char X=231", got, ok)
		}
	})

	t.Run("start of non-empty text falls back to next char left edge", func(t *testing.T) {
		got, ok := resolveDegenerateCaretRect(elemBox, true, true, degenerateCaretProbes{
			directRect: func() (clip.CaretRect, bool) {
				return clip.CaretRect{}, false
			},
			prevCharRect: func() (clip.CaretRect, bool, bool) {
				return clip.CaretRect{}, false, false
			},
			nextCharRect: func() (clip.CaretRect, bool, bool) {
				return clip.CaretRect{X: 112, Y: 208, Width: 10, Height: 20}, true, true
			},
		})
		if !ok || got != (clip.CaretRect{X: 112, Y: 208, Width: 0, Height: 20}) {
			t.Fatalf("got (%+v, %v), want left edge of next char X=112", got, ok)
		}
	})

	t.Run("empty wide input box collapses to left edge", func(t *testing.T) {
		tallBox := clip.CaretRect{X: 100, Y: 200, Width: 800, Height: 240}
		got, ok := resolveDegenerateCaretRect(tallBox, true, true, degenerateCaretProbes{
			directRect: func() (clip.CaretRect, bool) {
				return tallBox, true
			},
			prevCharRect: func() (clip.CaretRect, bool, bool) {
				return clip.CaretRect{}, false, false
			},
			nextCharRect: func() (clip.CaretRect, bool, bool) {
				return clip.CaretRect{}, false, false
			},
		})
		if !ok || got != (clip.CaretRect{X: 100, Y: 200, Width: 0, Height: maxEmptyBoxCaretHeight}) {
			t.Fatalf("got (%+v, %v), want left edge collapsed box", got, ok)
		}
	})

	t.Run("empty document container without allowEmptyBox returns false", func(t *testing.T) {
		tallDoc := clip.CaretRect{X: 100, Y: 200, Width: 1200, Height: 700}
		if got, ok := resolveDegenerateCaretRect(tallDoc, true, false, degenerateCaretProbes{
			directRect: func() (clip.CaretRect, bool) {
				return tallDoc, true
			},
			prevCharRect: func() (clip.CaretRect, bool, bool) {
				return clip.CaretRect{}, false, false
			},
			nextCharRect: func() (clip.CaretRect, bool, bool) {
				return clip.CaretRect{}, false, false
			},
		}); ok {
			t.Fatalf("expected ok=false for empty Document box so caller falls back to cursor, got %+v", got)
		}
	})

	t.Run("non-empty wide box where char probe also returns wide box returns false", func(t *testing.T) {
		if got, ok := resolveDegenerateCaretRect(elemBox, true, true, degenerateCaretProbes{
			directRect: func() (clip.CaretRect, bool) {
				return elemBox, true
			},
			prevCharRect: func() (clip.CaretRect, bool, bool) {
				return elemBox, true, true
			},
			nextCharRect: func() (clip.CaretRect, bool, bool) {
				return elemBox, true, true
			},
		}); ok {
			t.Fatalf("expected ok=false to fall back instead of anchoring to box border, got %+v", got)
		}
	})
}
