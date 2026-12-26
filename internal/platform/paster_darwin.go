//go:build darwin

package platform

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/ebitengine/purego"

	"gopaste/internal/domain/clip"
)

const (
	kvkANSIV                 uint16 = 0x09
	kCGEventFlagMaskCommand  uint64 = 1 << 20
	kCGHIDEventTap           uint32 = 0
	applicationServicesPath         = "/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices"
	coreGraphicsFramework           = "/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics"
	coreFoundationFramework         = "/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation"
)

var (
	darwinPasteOnce sync.Once
	darwinPasteErr  error

	axIsProcessTrusted         func() bool
	cgEventCreateKeyboardEvent func(source uintptr, virtualKey uint16, keyDown bool) uintptr
	cgEventSetFlags            func(event uintptr, flags uint64)
	cgEventPost                func(tap uint32, event uintptr)
	cfRelease                  func(cf uintptr)
)

func loadDarwinPasteFuncs() error {
	darwinPasteOnce.Do(func() {
		asLib, err := purego.Dlopen(applicationServicesPath, purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			darwinPasteErr = fmt.Errorf("platform: load ApplicationServices: %w", err)
			return
		}
		cgLib, err := purego.Dlopen(coreGraphicsFramework, purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			darwinPasteErr = fmt.Errorf("platform: load CoreGraphics: %w", err)
			return
		}
		cfLib, err := purego.Dlopen(coreFoundationFramework, purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			darwinPasteErr = fmt.Errorf("platform: load CoreFoundation: %w", err)
			return
		}

		bind := func(lib uintptr, name string, fptr any) error {
			sym, err := purego.Dlsym(lib, name)
			if err != nil || sym == 0 {
				return fmt.Errorf("platform: missing symbol %s: %w", name, err)
			}
			purego.RegisterFunc(fptr, sym)
			return nil
		}

		for _, entry := range []struct {
			lib  uintptr
			name string
			fptr any
		}{
			{asLib, "AXIsProcessTrusted", &axIsProcessTrusted},
			{cgLib, "CGEventCreateKeyboardEvent", &cgEventCreateKeyboardEvent},
			{cgLib, "CGEventSetFlags", &cgEventSetFlags},
			{cgLib, "CGEventPost", &cgEventPost},
			{cfLib, "CFRelease", &cfRelease},
		} {
			if err := bind(entry.lib, entry.name, entry.fptr); err != nil {
				darwinPasteErr = err
				return
			}
		}
	})
	return darwinPasteErr
}

type darwinPaster struct{}

var _ clip.Paster = darwinPaster{}

// NewPaster returns the macOS Auto-Paste adapter using CGEvent (Cmd+V).
func NewPaster() clip.Paster { return darwinPaster{} }

func (darwinPaster) Paste(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := loadDarwinPasteFuncs(); err != nil {
		return err
	}
	if !axIsProcessTrusted() {
		return ErrAccessibilityDenied
	}

	keyDown := cgEventCreateKeyboardEvent(0, kvkANSIV, true)
	if keyDown == 0 {
		return errors.New("platform: CGEventCreateKeyboardEvent keyDown returned nil")
	}
	defer cfRelease(keyDown)

	keyUp := cgEventCreateKeyboardEvent(0, kvkANSIV, false)
	if keyUp == 0 {
		return errors.New("platform: CGEventCreateKeyboardEvent keyUp returned nil")
	}
	defer cfRelease(keyUp)

	cgEventSetFlags(keyDown, kCGEventFlagMaskCommand)
	cgEventSetFlags(keyUp, kCGEventFlagMaskCommand)

	cgEventPost(kCGHIDEventTap, keyDown)
	cgEventPost(kCGHIDEventTap, keyUp)
	return nil
}
