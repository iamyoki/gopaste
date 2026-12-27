//go:build darwin

package platform

import (
	"os"
	"sync"

	"github.com/ebitengine/purego/objc"
	"github.com/nsgo-dev/nsgo/apple"

	"gopaste/internal/domain/clip"
)

// NSApplicationActivateIgnoringOtherApps (1 << 1) restores focus to the target
// application on macOS 12–13; on macOS 14+ it is accepted and treated as
// cooperative activation.
const nsApplicationActivateIgnoringOtherApps uintptr = 1 << 1

type darwinFocusRestorer struct {
	mu     sync.Mutex
	pid    int32
	ownPID int32
}

var _ clip.FocusRestorer = (*darwinFocusRestorer)(nil)

// NewFocusRestorer returns the macOS focus-capture/restore adapter backed by
// NSWorkspace and NSRunningApplication via purego/objc (zero cgo).
func NewFocusRestorer() clip.FocusRestorer {
	return &darwinFocusRestorer{ownPID: int32(os.Getpid())}
}

func (f *darwinFocusRestorer) Capture() {
	if f == nil || loadDarwinAppKit() != nil {
		return
	}
	var captured int32
	apple.WithAutoreleasePool(func() {
		wsCls := objc.GetClass("NSWorkspace")
		if wsCls == 0 {
			return
		}
		ws := objc.ID(wsCls).Send(objc.RegisterName("sharedWorkspace"))
		if ws == 0 {
			return
		}
		app := ws.Send(objc.RegisterName("frontmostApplication"))
		if app == 0 {
			return
		}
		pid := objc.Send[int32](app, objc.RegisterName("processIdentifier"))
		if pid <= 0 || pid == f.ownPID {
			return
		}
		captured = pid
	})
	if captured == 0 {
		return
	}
	f.mu.Lock()
	f.pid = captured
	f.mu.Unlock()
}

func (f *darwinFocusRestorer) Restore() bool {
	if f == nil || loadDarwinAppKit() != nil {
		return false
	}
	f.mu.Lock()
	pid := f.pid
	f.mu.Unlock()
	if pid <= 0 || pid == f.ownPID {
		return false
	}
	var ok bool
	apple.WithAutoreleasePool(func() {
		cls := objc.GetClass("NSRunningApplication")
		if cls == 0 {
			return
		}
		app := objc.Send[objc.ID](objc.ID(cls), objc.RegisterName("runningApplicationWithProcessIdentifier:"), pid)
		if app == 0 {
			return
		}
		if objc.Send[bool](app, objc.RegisterName("isTerminated")) {
			return
		}
		ok = objc.Send[bool](app, objc.RegisterName("activateWithOptions:"), nsApplicationActivateIgnoringOtherApps)
	})
	return ok
}
