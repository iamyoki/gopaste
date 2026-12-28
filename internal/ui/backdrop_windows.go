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

// TODO(nsgo#6653): Temporary workaround for NSGo v0.7.0 (see
// https://github.com/nsgo-dev/nsgo/issues/6504 and PR #6653).
// Once GoPaste upgrades to an NSGo release containing PR #6653:
//  1. Delete internal/ui/backdrop_windows.go
//  2. Delete internal/ui/backdrop_other.go
//  3. Remove the refreshMainPanelBackdrop(...) call in internal/ui/preview.go
//
// Windows 11 DWM leaves a WS_POPUP panel's Acrylic backdrop at its opaque
// fallback unless SetWindowPos places the window with both position and size
// (no SWP_NOMOVE or SWP_NOSIZE) without latching NSGo's panelFramed flag or
// flashing through WindowMaterialNone.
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

// focusMainPanelInPlace focuses Main Panel on Windows without routing through
// NSGo's Window.Focus() -> placePanel() path, which in v0.7.0 re-applies
// GetClientRect as outer height (shrinking the window each time) and drops
// WS_POPUP Acrylic to its opaque fallback. Returns true when handled natively.
func focusMainPanelInPlace(win *desktop.Window) bool {
	if win == nil || win.Closed() {
		return false
	}
	h, ok := win.NativeHandle()
	if !ok || h.Kind != core.NativeHandleWin32 || h.Handle == 0 {
		return false
	}
	previewSetForegroundWin.Call(h.Handle)
	refreshMainPanelBackdrop(win)
	return true
}
