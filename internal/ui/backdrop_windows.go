//go:build windows

package ui

import (
	"syscall"
	"unsafe"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

var (
	backdropUser32        = syscall.NewLazyDLL("user32.dll")
	backdropGetWindowRect = backdropUser32.NewProc("GetWindowRect")
	backdropSetWindowPos  = backdropUser32.NewProc("SetWindowPos")
	backdropIsIconic      = backdropUser32.NewProc("IsIconic")
)

type winRect struct {
	Left, Top, Right, Bottom int32
}

const (
	swpNoZOrder   = 0x0004
	swpNoActivate = 0x0010
)

// refreshMainPanelBackdrop mirrors nsgo-dev/nsgo#6653 on v0.7.0: Windows 11
// DWM leaves a WS_POPUP panel's Acrylic backdrop at its opaque fallback unless
// SetWindowPos places the window with both position and size (no SWP_NOMOVE or
// SWP_NOSIZE) without latching NSGo's panelFramed flag or flashing through
// WindowMaterialNone. Remove once upgraded past the #6653 merge.
func refreshMainPanelBackdrop(win *desktop.Window) {
	if win == nil || win.Closed() {
		return
	}
	h, ok := win.NativeHandle()
	if !ok || h.Kind != core.NativeHandleWin32 || h.Handle == 0 {
		return
	}
	if r, _, _ := backdropIsIconic.Call(h.Handle); r != 0 {
		return
	}
	var rect winRect
	if ok, _, _ := backdropGetWindowRect.Call(h.Handle, uintptr(unsafe.Pointer(&rect))); ok == 0 {
		return
	}
	w := rect.Right - rect.Left
	ht := rect.Bottom - rect.Top
	if w <= 0 || ht <= 0 {
		return
	}
	backdropSetWindowPos.Call(
		h.Handle,
		0,
		uintptr(rect.Left),
		uintptr(rect.Top),
		uintptr(w),
		uintptr(ht),
		swpNoZOrder|swpNoActivate,
	)
}
