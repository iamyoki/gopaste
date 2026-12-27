//go:build windows

package platform

import (
	"os"
	"sync"
	"unsafe"

	"gopaste/internal/domain/clip"
)

var (
	procGetForegroundWindow      = user32DLL.NewProc("GetForegroundWindow")
	procGetWindowThreadProcessId = user32DLL.NewProc("GetWindowThreadProcessId")
	procIsWindow                 = user32DLL.NewProc("IsWindow")
	procSetForegroundWindow      = user32DLL.NewProc("SetForegroundWindow")
)

type windowsFocusRestorer struct {
	mu            sync.Mutex
	hwnd          uintptr
	ownPID        uint32
	getForeground func() uintptr
	windowPID     func(hwnd uintptr) uint32
	isWindow      func(hwnd uintptr) bool
	setForeground func(hwnd uintptr) bool
}

var _ clip.FocusRestorer = (*windowsFocusRestorer)(nil)

// NewFocusRestorer returns the Windows focus-capture/restore adapter backed by
// Win32 GetForegroundWindow and SetForegroundWindow.
func NewFocusRestorer() clip.FocusRestorer {
	return &windowsFocusRestorer{
		ownPID: uint32(os.Getpid()),
		getForeground: func() uintptr {
			if procGetForegroundWindow.Find() != nil {
				return 0
			}
			hwnd, _, _ := procGetForegroundWindow.Call()
			return hwnd
		},
		windowPID: func(hwnd uintptr) uint32 {
			if procGetWindowThreadProcessId.Find() != nil || hwnd == 0 {
				return 0
			}
			var pid uint32
			_, _, _ = procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
			return pid
		},
		isWindow: func(hwnd uintptr) bool {
			if procIsWindow.Find() != nil || hwnd == 0 {
				return false
			}
			ok, _, _ := procIsWindow.Call(hwnd)
			return ok != 0
		},
		setForeground: func(hwnd uintptr) bool {
			if procSetForegroundWindow.Find() != nil || hwnd == 0 {
				return false
			}
			ok, _, _ := procSetForegroundWindow.Call(hwnd)
			return ok != 0
		},
	}
}

func (f *windowsFocusRestorer) Capture() {
	if f == nil || f.getForeground == nil || f.windowPID == nil {
		return
	}
	hwnd := f.getForeground()
	if hwnd == 0 {
		return
	}
	pid := f.windowPID(hwnd)
	if pid == 0 || pid == f.ownPID {
		return
	}
	f.mu.Lock()
	f.hwnd = hwnd
	f.mu.Unlock()
}

func (f *windowsFocusRestorer) Restore() bool {
	if f == nil || f.isWindow == nil || f.setForeground == nil || f.getForeground == nil {
		return false
	}
	f.mu.Lock()
	hwnd := f.hwnd
	f.mu.Unlock()
	if hwnd == 0 || !f.isWindow(hwnd) {
		return false
	}
	if !f.setForeground(hwnd) {
		return false
	}
	return f.getForeground() == hwnd
}
