//go:build windows

package ui

import (
	"sync"
	"syscall"
	"unsafe"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

var (
	previewGetWindowLongPtrW  = backdropUser32.NewProc("GetWindowLongPtrW")
	previewSetWindowLongPtrW  = backdropUser32.NewProc("SetWindowLongPtrW")
	previewCallWindowProcW    = backdropUser32.NewProc("CallWindowProcW")
	previewDefWindowProcW     = backdropUser32.NewProc("DefWindowProcW")
	previewGetForegroundWin   = backdropUser32.NewProc("GetForegroundWindow")
	previewSetForegroundWin   = backdropUser32.NewProc("SetForegroundWindow")
	previewSetCapture         = backdropUser32.NewProc("SetCapture")
	previewReleaseCapture     = backdropUser32.NewProc("ReleaseCapture")
	previewGetCursorPos       = backdropUser32.NewProc("GetCursorPos")
	previewIsZoomed           = backdropUser32.NewProc("IsZoomed")
	previewShowWindow         = backdropUser32.NewProc("ShowWindow")
	previewSubclassCallback   = syscall.NewCallback(previewWndProc)
	previewSubclassesMu       sync.RWMutex
	previewSubclasses         = make(map[uintptr]*previewSubclassState)
)

const (
	prevGwlpWndProc        = ^uintptr(3)  // GWLP_WNDPROC (-4)
	prevGwlpHwndParent     = ^uintptr(7)  // GWLP_HWNDPARENT (-8)
	prevGwlExStyle         = ^uintptr(19) // GWL_EXSTYLE (-20)
	prevWsExNoActivate     = 0x08000000
	prevMaNoActivate       = 3
	prevHtCaption          = 2
	prevWmMouseActivate    = 0x0021
	prevWmNcDestroy        = 0x0082
	prevWmNcLButtonDown    = 0x00A1
	prevWmNcLButtonUp      = 0x00A2
	prevWmNcLButtonDblClk  = 0x00A3
	prevWmMouseMove        = 0x0200
	prevWmLButtonUp        = 0x0202
	prevWmCaptureChanged   = 0x0215
	prevSwpNoSize          = 0x0001
	prevSwpNoMove          = 0x0002
	prevSwpNoSendChange    = 0x0400
	prevHwndTopmost        = ^uintptr(0)
	prevSwMaximize         = 3
	prevSwRestore          = 9
)

type previewCursorPoint struct {
	X, Y int32
}

type previewSubclassState struct {
	orig        uintptr
	owner       uintptr
	dragging    bool
	dragOffsetX int32
	dragOffsetY int32
}

func win32HandleOf(win *desktop.Window) uintptr {
	if win == nil || win.Closed() {
		return 0
	}
	h, ok := win.NativeHandle()
	if !ok || h.Kind != core.NativeHandleWin32 || h.Handle == 0 {
		return 0
	}
	return h.Handle
}

// configurePreviewPanelWindow marks Preview Panel non-activating
// (WS_EX_NOACTIVATE + MA_NOACTIVATE), attaches it as an owned popup of Main
// Panel (GWLP_HWNDPARENT) so it always stays above Main Panel even when pinned
// topmost, and handles caption dragging manually to avoid activating move loops.
// Still required on NSGo v0.8.0: PanelOptions.NoActivate/Floating only cover
// borderless OpenPanel windows, not the resizable OpenWindow Preview Panel.
func configurePreviewPanelWindow(mainWin, previewWin *desktop.Window) bool {
	previewHWND := win32HandleOf(previewWin)
	if previewHWND == 0 {
		return false
	}
	mainHWND := win32HandleOf(mainWin)

	exStyle, _, _ := previewGetWindowLongPtrW.Call(previewHWND, prevGwlExStyle)
	if exStyle&prevWsExNoActivate == 0 {
		previewSetWindowLongPtrW.Call(previewHWND, prevGwlExStyle, exStyle|prevWsExNoActivate)
	}
	if mainHWND != 0 {
		curOwner, _, _ := previewGetWindowLongPtrW.Call(previewHWND, prevGwlpHwndParent)
		if curOwner != mainHWND {
			previewSetWindowLongPtrW.Call(previewHWND, prevGwlpHwndParent, mainHWND)
		}
	}

	previewSubclassesMu.Lock()
	if sub, ok := previewSubclasses[previewHWND]; ok {
		sub.owner = mainHWND
		previewSubclassesMu.Unlock()
		return true
	}
	orig, _, _ := previewSetWindowLongPtrW.Call(previewHWND, prevGwlpWndProc, previewSubclassCallback)
	if orig == 0 {
		previewSubclassesMu.Unlock()
		return false
	}
	previewSubclasses[previewHWND] = &previewSubclassState{
		orig:  orig,
		owner: mainHWND,
	}
	previewSubclassesMu.Unlock()
	return true
}

// afterPreviewPanelShow keeps keyboard focus on Main Panel (and Preview Panel
// ordered above it) when NSGo's OpenWindow.Show attempts to activate it.
func afterPreviewPanelShow(mainWin, previewWin *desktop.Window, floating bool) {
	previewHWND := win32HandleOf(previewWin)
	if previewHWND == 0 {
		return
	}
	mainHWND := win32HandleOf(mainWin)
	if floating {
		backdropSetWindowPos.Call(
			previewHWND,
			prevHwndTopmost,
			0, 0, 0, 0,
			prevSwpNoMove|prevSwpNoSize|swpNoActivate,
		)
	}
	if mainHWND != 0 {
		if fg, _, _ := previewGetForegroundWin.Call(); fg == previewHWND {
			previewSetForegroundWin.Call(mainHWND)
		}
	}
}

func previewWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	previewSubclassesMu.RLock()
	sub := previewSubclasses[hwnd]
	previewSubclassesMu.RUnlock()
	if sub == nil {
		ret, _, _ := previewDefWindowProcW.Call(hwnd, msg, wParam, lParam)
		return ret
	}
	switch msg {
	case prevWmMouseActivate:
		return prevMaNoActivate
	case prevWmCaptureChanged:
		sub.dragging = false
	case prevWmNcLButtonDblClk:
		if wParam == prevHtCaption {
			zoomed, _, _ := previewIsZoomed.Call(hwnd)
			cmd := uintptr(prevSwMaximize)
			if zoomed != 0 {
				cmd = prevSwRestore
			}
			previewShowWindow.Call(hwnd, cmd)
			if sub.owner != 0 {
				if fg, _, _ := previewGetForegroundWin.Call(); fg == hwnd {
					previewSetForegroundWin.Call(sub.owner)
				}
			}
			return 0
		}
	case prevWmNcLButtonDown:
		if wParam == prevHtCaption && !sub.dragging {
			var pt previewCursorPoint
			var rect winRect
			if ok, _, _ := previewGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); ok != 0 {
				if ok, _, _ := backdropGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rect))); ok != 0 {
					sub.dragging = true
					sub.dragOffsetX = rect.Left - pt.X
					sub.dragOffsetY = rect.Top - pt.Y
					previewSetCapture.Call(hwnd)
					return 0
				}
			}
		}
	case prevWmMouseMove:
		if sub.dragging {
			var pt previewCursorPoint
			if ok, _, _ := previewGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); ok != 0 {
				backdropSetWindowPos.Call(
					hwnd,
					0,
					uintptr(pt.X+sub.dragOffsetX),
					uintptr(pt.Y+sub.dragOffsetY),
					0, 0,
					prevSwpNoSize|swpNoZOrder|swpNoActivate|prevSwpNoSendChange,
				)
				return 0
			}
		}
	case prevWmLButtonUp, prevWmNcLButtonUp:
		if sub.dragging {
			sub.dragging = false
			previewReleaseCapture.Call()
			return 0
		}
	}
	ret, _, _ := previewCallWindowProcW.Call(sub.orig, hwnd, msg, wParam, lParam)
	if msg == prevWmNcDestroy {
		previewSubclassesMu.Lock()
		delete(previewSubclasses, hwnd)
		previewSubclassesMu.Unlock()
	}
	return ret
}
