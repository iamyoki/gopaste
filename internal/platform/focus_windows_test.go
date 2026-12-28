//go:build windows

package platform

import (
	"testing"

	"gopaste/internal/domain/clip"
)

type fakeWinFocusAPI struct {
	ownPID        uint32
	foreground    uintptr
	pids          map[uintptr]uint32
	validWindows  map[uintptr]bool
	setForeground func(hwnd uintptr) bool
	setCalls      []uintptr
}

func (f *fakeWinFocusAPI) getForeground() uintptr { return f.foreground }

func (f *fakeWinFocusAPI) windowPID(hwnd uintptr) uint32 { return f.pids[hwnd] }

func (f *fakeWinFocusAPI) isWindow(hwnd uintptr) bool { return f.validWindows[hwnd] }

func (f *fakeWinFocusAPI) setForegroundWin(hwnd uintptr) bool {
	f.setCalls = append(f.setCalls, hwnd)
	if f.setForeground != nil {
		return f.setForeground(hwnd)
	}
	return false
}

func newFakeWindowsFocus(api *fakeWinFocusAPI) *windowsFocusRestorer {
	return &windowsFocusRestorer{
		ownPID:        api.ownPID,
		getForeground: api.getForeground,
		windowPID:     api.windowPID,
		isWindow:      api.isWindow,
		setForeground: api.setForegroundWin,
	}
}

func TestWindowsFocusRestorerImplementsPort(t *testing.T) {
	fr := NewFocusRestorer()
	var _ clip.FocusRestorer = fr
	var _ clip.ElevationChecker = fr.(clip.ElevationChecker)
	var _ clip.FocusTracker = fr.(clip.FocusTracker)
}

func TestWindowsFocusCaptureIgnoresZeroAndOwnPID(t *testing.T) {
	api := &fakeWinFocusAPI{
		ownPID:       42,
		foreground:   0,
		pids:         map[uintptr]uint32{0x100: 99, 0x200: 42},
		validWindows: map[uintptr]bool{0x100: true, 0x200: true},
	}
	fr := newFakeWindowsFocus(api)

	// Nothing captured initially.
	fr.Capture()
	if fr.Restore() {
		t.Fatal("Restore() = true with zero foreground window, want false")
	}

	// External window captured.
	api.foreground = 0x100
	fr.Capture()

	// Own window must NOT overwrite the external window.
	api.foreground = 0x200
	fr.Capture()

	// Zero hwnd must NOT overwrite the external window.
	api.foreground = 0
	fr.Capture()

	api.setForeground = func(hwnd uintptr) bool {
		api.foreground = hwnd
		return true
	}
	if !fr.Restore() {
		t.Fatal("Restore() = false, want true for preserved external hwnd")
	}
	if len(api.setCalls) != 1 || api.setCalls[0] != 0x100 {
		t.Fatalf("setForeground calls = %#x, want [0x100]", api.setCalls)
	}
}

func TestWindowsFocusRestoreValidation(t *testing.T) {
	t.Run("returns false when window destroyed", func(t *testing.T) {
		var api *fakeWinFocusAPI
		api = &fakeWinFocusAPI{
			ownPID:       42,
			foreground:   0x100,
			pids:         map[uintptr]uint32{0x100: 99},
			validWindows: map[uintptr]bool{0x100: true},
			setForeground: func(hwnd uintptr) bool {
				api.foreground = hwnd
				return true
			},
		}
		fr := newFakeWindowsFocus(api)
		fr.Capture()

		api.validWindows[0x100] = false
		if fr.Restore() {
			t.Fatal("Restore() = true for destroyed window, want false")
		}
		if len(api.setCalls) != 0 {
			t.Fatalf("expected no SetForegroundWindow call for invalid hwnd, got %#x", api.setCalls)
		}
	})

	t.Run("returns false when SetForegroundWindow fails", func(t *testing.T) {
		api := &fakeWinFocusAPI{
			ownPID:       42,
			foreground:   0x100,
			pids:         map[uintptr]uint32{0x100: 99},
			validWindows: map[uintptr]bool{0x100: true},
			setForeground: func(uintptr) bool {
				return false
			},
		}
		fr := newFakeWindowsFocus(api)
		fr.Capture()
		api.foreground = 0x200 // simulate GoPaste taking focus before Restore

		if fr.Restore() {
			t.Fatal("Restore() = true when SetForegroundWindow returned false, want false")
		}
	})

	t.Run("returns false when foreground window did not switch to target", func(t *testing.T) {
		var api *fakeWinFocusAPI
		api = &fakeWinFocusAPI{
			ownPID:       42,
			foreground:   0x100,
			pids:         map[uintptr]uint32{0x100: 99, 0x200: 42},
			validWindows: map[uintptr]bool{0x100: true, 0x200: true},
			setForeground: func(uintptr) bool {
				// Pretend SetForegroundWindow returned TRUE but OS kept GoPaste focused.
				api.foreground = 0x200
				return true
			},
		}
		fr := newFakeWindowsFocus(api)
		fr.Capture()
		api.foreground = 0x200 // simulate GoPaste taking focus before Restore

		if fr.Restore() {
			t.Fatal("Restore() = true when foreground stayed on own window, want false")
		}
	})
}

func TestWindowsFocusRestoresChildControlAndChecksElevation(t *testing.T) {
	api := &fakeWinFocusAPI{
		ownPID:       42,
		foreground:   0x100,
		pids:         map[uintptr]uint32{0x100: 99},
		validWindows: map[uintptr]bool{0x100: true, 0x111: true},
	}
	var setFocusCalls []uintptr
	var attached []bool
	elevated := true

	fr := newFakeWindowsFocus(api)
	fr.ownElevated = false
	fr.ownElevatedRead = true
	fr.currentThread = func() uint32 { return 1 }
	fr.windowThread = func(hwnd uintptr) uint32 { return 2 }
	fr.focusedControl = func(root uintptr) uintptr {
		if root == 0x100 {
			return 0x111
		}
		return 0
	}
	fr.isChildOf = func(child, root uintptr) bool { return child == 0x111 && root == 0x100 }
	fr.attachInput = func(from, to uint32, attach bool) {
		if from == 1 && to == 2 {
			attached = append(attached, attach)
		}
	}
	fr.setFocus = func(hwnd uintptr) { setFocusCalls = append(setFocusCalls, hwnd) }
	fr.checkElevated = func(pid uint32) (bool, bool) {
		if pid == 99 {
			return elevated, true
		}
		return false, false
	}
	api.setForeground = func(hwnd uintptr) bool {
		api.foreground = hwnd
		return true
	}

	fr.Capture()
	if !fr.IsTargetElevated() {
		t.Fatal("IsTargetElevated() = false, want true when target is elevated and self is not")
	}
	fr.ownElevated = true
	if fr.IsTargetElevated() {
		t.Fatal("IsTargetElevated() = true, want false when self is also elevated")
	}
	fr.ownElevated = false
	elevated = false
	if fr.IsTargetElevated() {
		t.Fatal("IsTargetElevated() = true, want false for non-elevated target")
	}

	api.foreground = 0x200
	if !fr.Restore() {
		t.Fatal("Restore() = false, want true")
	}
	if len(setFocusCalls) != 1 || setFocusCalls[0] != 0x111 {
		t.Fatalf("setFocus calls = %#x, want [0x111]", setFocusCalls)
	}
	if len(attached) < 2 || !attached[0] || attached[len(attached)-1] {
		t.Fatalf("expected balanced AttachThreadInput calls, got %v", attached)
	}
}
