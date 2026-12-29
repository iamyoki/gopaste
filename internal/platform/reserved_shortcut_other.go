//go:build !windows

package platform

import "gopaste/internal/domain/clip"

type stubReservedShortcutGrabber struct{}

var _ clip.ReservedShortcutGrabber = stubReservedShortcutGrabber{}

// NewReservedShortcutGrabber returns a no-op grabber on platforms without a
// reserved-shortcut takeover adapter; Grab always fails cleanly.
func NewReservedShortcutGrabber() clip.ReservedShortcutGrabber {
	return stubReservedShortcutGrabber{}
}

func (stubReservedShortcutGrabber) Grab(string, func()) bool { return false }

func (stubReservedShortcutGrabber) Release() {}
