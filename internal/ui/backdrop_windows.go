//go:build windows

package ui

import (
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

var (
	backdropUser32                = syscall.NewLazyDLL("user32.dll")
	backdropGetWindowRect         = backdropUser32.NewProc("GetWindowRect")
	backdropSetWindowPos          = backdropUser32.NewProc("SetWindowPos")
	backdropIsIconic              = backdropUser32.NewProc("IsIconic")
	backdropIsWindowVisible       = backdropUser32.NewProc("IsWindowVisible")
	backdropPostMessageW          = backdropUser32.NewProc("PostMessageW")
	backdropRegisterWindowMessage = backdropUser32.NewProc("RegisterWindowMessageW")
	wmAppRefreshAcrylic           = registerBackdropMessage()

	mainPanelSubclassesMu sync.RWMutex
	mainPanelSubclasses   = make(map[uintptr]uintptr)
	mainPanelSubclassCB   = syscall.NewCallback(mainPanelWndProc)
	mainPanelRefreshing   atomic.Bool
)

type winRect struct {
	Left, Top, Right, Bottom int32
}

type winWindowPos struct {
	hwnd            uintptr
	hwndInsertAfter uintptr
	x, y, cx, cy    int32
	flags           uint32
}

const (
	gwlStyle           = ^uintptr(15) // GWL_STYLE (-16)
	hwndTopmost        = ^uintptr(0)  // HWND_TOPMOST (-1)
	wsPopup            = 0x80000000
	wmNcCalcSize       = 0x0083
	wmWindowPosChanged = 0x0047
	swpNoSize          = 0x0001
	swpNoMove          = 0x0002
	swpNoZOrder        = 0x0004
	swpNoActivate      = 0x0010
	swpFrameChanged    = 0x0020
	swpShowWindow      = 0x0040
)

func registerBackdropMessage() uintptr {
	name, err := syscall.UTF16PtrFromString("GoPaste.RefreshAcrylic")
	if err != nil {
		return 0
	}
	id, _, _ := backdropRegisterWindowMessage.Call(uintptr(unsafe.Pointer(name)))
	return id
}

func isWin32Window(win *desktop.Window) bool {
	return win32HandleOf(win) != 0
}

// TODO(nsgo#6653): Temporary workaround for NSGo v0.7.0/v0.8.0 (see
// https://github.com/nsgo-dev/nsgo/issues/6504 and PR #6653).
// Verified still required on v0.8.0: panelPixels() and ncCalcSize() are
// unchanged and both upstream items remain open.
// Once GoPaste upgrades to an NSGo release containing PR #6653 (and fixes
// panelPixels() reading GetClientRect instead of GetWindowRect on WS_POPUP
// panels with TitleBarHidden):
//  1. Delete internal/ui/backdrop_windows.go
//  2. Delete internal/ui/backdrop_other.go
//  3. Remove configureMainPanelWindow / refreshMainPanelBackdrop /
//     focusMainPanelInPlace call sites.
//
// configureMainPanelWindow installs a lightweight Win32 subclass on Main Panel
// (WS_POPUP) to fix two NSGo v0.7.0 / Windows 11 Build 26200 bugs at the root:
//
//  1. WM_NCCALCSIZE: NSGo's hidden-title-bar handler adds topBorder() (2px at
//     144 DPI) even on WS_POPUP panels, while panelPixels() reads GetClientRect
//     and passes it as outer height to SetWindowPos—shaving 2px off the panel
//     on every Show/ShowAt/OrderFront. Returning 0 keeps client == window rect
//     (zero shrink, zero jitter) while preserving DWM rounded corners and top
//     border rendering.
//  2. WM_WINDOWPOSCHANGED (SWP_SHOWWINDOW): On Windows 11 Build 26200, a
//     WS_POPUP + WS_EX_NOREDIRECTIONBITMAP panel drops Acrylic to its opaque
//     fallback across Hide/Show, ShowAt, and SetFrame(Move: true). Same-rect
//     SetWindowPos (with or without SWP_FRAMECHANGED) and X/Y nudges do NOT
//     rebuild the DWM surface; only a real +1px size bounce while visible
//     forces DWM to re-bind live Acrylic (without SWP_NOREDRAW, which leaves
//     Acrylic stuck at its opaque #545454 fallback).
func configureMainPanelWindow(win *desktop.Window) {
	hwnd := win32HandleOf(win)
	if hwnd == 0 {
		return
	}
	style, _, _ := previewGetWindowLongPtrW.Call(hwnd, gwlStyle)
	if style&wsPopup == 0 {
		return
	}
	mainPanelSubclassesMu.Lock()
	if _, ok := mainPanelSubclasses[hwnd]; ok {
		mainPanelSubclassesMu.Unlock()
		return
	}
	orig, _, _ := previewSetWindowLongPtrW.Call(hwnd, prevGwlpWndProc, mainPanelSubclassCB)
	if orig == 0 {
		mainPanelSubclassesMu.Unlock()
		return
	}
	mainPanelSubclasses[hwnd] = orig
	mainPanelSubclassesMu.Unlock()
	// Recompute client rect immediately in case TitleBarHidden already applied topBorder() before we attached.
	backdropSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoZOrder|swpNoActivate|swpFrameChanged)
}

func mainPanelWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	mainPanelSubclassesMu.RLock()
	orig := mainPanelSubclasses[hwnd]
	mainPanelSubclassesMu.RUnlock()
	if orig == 0 {
		ret, _, _ := previewDefWindowProcW.Call(hwnd, msg, wParam, lParam)
		return ret
	}
	if msg == wmNcCalcSize && wParam != 0 {
		return 0
	}
	if wmAppRefreshAcrylic != 0 && msg == wmAppRefreshAcrylic {
		bounceMainPanelBackdrop(hwnd)
		return 0
	}
	ret, _, _ := previewCallWindowProcW.Call(orig, hwnd, msg, wParam, lParam)
	if msg == wmWindowPosChanged && lParam != 0 {
		// lParam points to a Win32-owned WINDOWPOS struct outside the Go heap.
		var wp *winWindowPos
		*(*uintptr)(unsafe.Pointer(&wp)) = lParam
		if wp.flags&swpShowWindow != 0 && wmAppRefreshAcrylic != 0 {
			// Defer the Acrylic bounce onto the message loop so it runs after
			// NSGo finishes ShowWindow, placement, and DirectComposition commit
			// (covers fresh launch, tray open, and tray -> Alt+V transitions).
			backdropPostMessageW.Call(hwnd, wmAppRefreshAcrylic, 0, 0)
		}
	}
	if msg == prevWmNcDestroy {
		mainPanelSubclassesMu.Lock()
		delete(mainPanelSubclasses, hwnd)
		mainPanelSubclassesMu.Unlock()
	}
	return ret
}

func bounceMainPanelBackdrop(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	if !mainPanelRefreshing.CompareAndSwap(false, true) {
		return
	}
	defer mainPanelRefreshing.Store(false)

	if r, _, _ := backdropIsWindowVisible.Call(hwnd); r == 0 {
		return
	}
	if r, _, _ := backdropIsIconic.Call(hwnd); r != 0 {
		return
	}
	var rect winRect
	if ok, _, _ := backdropGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rect))); ok == 0 {
		return
	}
	w := rect.Right - rect.Left
	ht := rect.Bottom - rect.Top
	if w <= 0 || ht <= 0 {
		return
	}
	// Do NOT set SWP_NOREDRAW: on Windows 11 Build 26200, SWP_NOREDRAW leaves
	// WS_POPUP Acrylic stuck at its opaque #545454 fallback.
	const flags = swpNoZOrder | swpNoActivate
	backdropSetWindowPos.Call(hwnd, 0, uintptr(rect.Left), uintptr(rect.Top), uintptr(w), uintptr(ht+1), flags)
	backdropSetWindowPos.Call(hwnd, 0, uintptr(rect.Left), uintptr(rect.Top), uintptr(w), uintptr(ht), flags)
}

func refreshMainPanelBackdrop(win *desktop.Window) {
	configureMainPanelWindow(win)
	bounceMainPanelBackdrop(win32HandleOf(win))
}

// focusMainPanelInPlace focuses Main Panel on Windows without routing through
// NSGo's Window.Focus() -> placePanel() path, which in v0.7.0 re-applies
// GetClientRect as outer height and drops WS_POPUP Acrylic to its opaque
// fallback. Returns true when handled natively.
func focusMainPanelInPlace(win *desktop.Window) bool {
	if win == nil || win.Closed() {
		return false
	}
	configureMainPanelWindow(win)
	h, ok := win.NativeHandle()
	if !ok || h.Kind != core.NativeHandleWin32 || h.Handle == 0 {
		return false
	}
	previewSetForegroundWin.Call(h.Handle)
	bounceMainPanelBackdrop(h.Handle)
	return true
}

// raiseMainPanelTopmost synchronously moves Main Panel to HWND_TOPMOST before
// KeepFocusOnApply temporarily hands keyboard focus to the target app, so the
// target window cannot occlude Main Panel (causing a hide-and-reappear flash)
// before SetWindowLevel's reactive effect runs.
func raiseMainPanelTopmost(win *desktop.Window) {
	hwnd := win32HandleOf(win)
	if hwnd == 0 {
		return
	}
	backdropSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
}
