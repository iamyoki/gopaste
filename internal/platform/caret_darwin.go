//go:build darwin

package platform

import (
	"context"
	"fmt"
	"math"
	"os"
	"structs"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"

	"gopaste/internal/domain/clip"
)

const (
	kCFStringEncodingUTF8  uint32 = 0x08000100
	kAXErrorSuccess        int32  = 0
	kAXValueTypeCGRect     int32  = 3
	kAXValueTypeCFRange    int32  = 4
	maxDarwinCaretHeight          = 160.0
	maxEmptyBoxCaretHeight        = 40.0
)

type axCFRange struct {
	_        structs.HostLayout
	Location int64
	Length   int64
}

type axCGPoint struct {
	_ structs.HostLayout
	X float64
	Y float64
}

type axCGSize struct {
	_      structs.HostLayout
	Width  float64
	Height float64
}

type axCGRect struct {
	_      structs.HostLayout
	Origin axCGPoint
	Size   axCGSize
}

var (
	darwinCaretOnce sync.Once
	darwinCaretErr  error

	axUIElementCreateSystemWide                func() uintptr
	axUIElementCopyAttributeValue              func(element, attribute uintptr, value *uintptr) int32
	axUIElementCopyParameterizedAttributeValue func(element, attribute, parameter uintptr, result *uintptr) int32
	axUIElementIsAttributeSettable             func(element, attribute uintptr, settable *bool) int32
	axUIElementGetPid                          func(element uintptr, pid *int32) int32
	axValueCreate                              func(theType int32, valuePtr unsafe.Pointer) uintptr
	axValueGetValue                            func(value uintptr, theType int32, valuePtr unsafe.Pointer) bool
	caretCFStringCreateWithCString             func(alloc uintptr, cStr *byte, encoding uint32) uintptr
	caretCFStringGetLength                     func(str uintptr) int64
	caretCFStringGetMaximumSizeForEncoding     func(length int64, encoding uint32) int64
	caretCFStringGetCString                    func(str uintptr, buf *byte, bufSize int64, encoding uint32) bool

	attrAXFocusedUIElement uintptr
	attrAXRole             uintptr
	attrAXValue            uintptr
	attrAXSelectedRange    uintptr
	attrAXBoundsForRange   uintptr
)

func loadDarwinCaretFuncs() error {
	if err := loadDarwinPasteFuncs(); err != nil {
		return err
	}
	darwinCaretOnce.Do(func() {
		asLib, err := purego.Dlopen(applicationServicesPath, purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			darwinCaretErr = fmt.Errorf("platform: load ApplicationServices: %w", err)
			return
		}
		cfLib, err := purego.Dlopen(coreFoundationFramework, purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			darwinCaretErr = fmt.Errorf("platform: load CoreFoundation: %w", err)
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
			{asLib, "AXUIElementCreateSystemWide", &axUIElementCreateSystemWide},
			{asLib, "AXUIElementCopyAttributeValue", &axUIElementCopyAttributeValue},
			{asLib, "AXUIElementCopyParameterizedAttributeValue", &axUIElementCopyParameterizedAttributeValue},
			{asLib, "AXUIElementIsAttributeSettable", &axUIElementIsAttributeSettable},
			{asLib, "AXUIElementGetPid", &axUIElementGetPid},
			{asLib, "AXValueCreate", &axValueCreate},
			{asLib, "AXValueGetValue", &axValueGetValue},
			{cfLib, "CFStringCreateWithCString", &caretCFStringCreateWithCString},
			{cfLib, "CFStringGetLength", &caretCFStringGetLength},
			{cfLib, "CFStringGetMaximumSizeForEncoding", &caretCFStringGetMaximumSizeForEncoding},
			{cfLib, "CFStringGetCString", &caretCFStringGetCString},
		} {
			if err := bind(entry.lib, entry.name, entry.fptr); err != nil {
				darwinCaretErr = err
				return
			}
		}

		makeCFString := func(s string) uintptr {
			b := append([]byte(s), 0)
			return caretCFStringCreateWithCString(0, &b[0], kCFStringEncodingUTF8)
		}
		attrAXFocusedUIElement = makeCFString("AXFocusedUIElement")
		attrAXRole = makeCFString("AXRole")
		attrAXValue = makeCFString("AXValue")
		attrAXSelectedRange = makeCFString("AXSelectedTextRange")
		attrAXBoundsForRange = makeCFString("AXBoundsForRange")
	})
	return darwinCaretErr
}

func isValidDarwinCaretRect(r clip.CaretRect) bool {
	if math.IsNaN(r.X) || math.IsNaN(r.Y) || math.IsNaN(r.Width) || math.IsNaN(r.Height) {
		return false
	}
	if math.IsInf(r.X, 0) || math.IsInf(r.Y, 0) || math.IsInf(r.Width, 0) || math.IsInf(r.Height, 0) {
		return false
	}
	return r.Height > 0 && r.Width >= 0
}

func isTightDarwinCaretRect(r clip.CaretRect) bool {
	return isValidDarwinCaretRect(r) && r.Height <= maxDarwinCaretHeight && r.Width <= max(12.0, r.Height*1.5)
}

func isTightDarwinCharRect(r clip.CaretRect) bool {
	return isValidDarwinCaretRect(r) && r.Height <= maxDarwinCaretHeight && r.Width <= max(64.0, r.Height*3.0)
}

func cfStringToGoString(cf uintptr) string {
	if cf == 0 || caretCFStringGetLength == nil || caretCFStringGetMaximumSizeForEncoding == nil || caretCFStringGetCString == nil {
		return ""
	}
	n := caretCFStringGetLength(cf)
	if n <= 0 {
		return ""
	}
	maxBytes := caretCFStringGetMaximumSizeForEncoding(n, kCFStringEncodingUTF8) + 1
	if maxBytes <= 1 {
		return ""
	}
	buf := make([]byte, maxBytes)
	if !caretCFStringGetCString(cf, &buf[0], maxBytes, kCFStringEncodingUTF8) {
		return ""
	}
	for i, b := range buf {
		if b == 0 {
			return string(buf[:i])
		}
	}
	return string(buf)
}

func isDarwinTextInputRole(role string) bool {
	switch role {
	case "AXTextField", "AXTextArea", "AXComboBox", "AXSearchField":
		return true
	default:
		return false
	}
}

type darwinCaretLocator struct {
	ownPID int32
}

var _ clip.CaretLocator = darwinCaretLocator{}

// NewCaretLocator returns the macOS read-only Accessibility CaretLocator.
// It never mutates AXEnhancedUserInterface on third-party applications.
func NewCaretLocator() clip.CaretLocator {
	return darwinCaretLocator{ownPID: int32(os.Getpid())}
}

func (l darwinCaretLocator) CaretBounds(ctx context.Context) (clip.CaretRect, bool) {
	if ctx != nil && ctx.Err() != nil {
		return clip.CaretRect{}, false
	}
	if err := loadDarwinCaretFuncs(); err != nil {
		return clip.CaretRect{}, false
	}
	if !axIsProcessTrusted() {
		return clip.CaretRect{}, false
	}
	if attrAXFocusedUIElement == 0 || attrAXSelectedRange == 0 || attrAXBoundsForRange == 0 {
		return clip.CaretRect{}, false
	}

	sysWide := axUIElementCreateSystemWide()
	if sysWide == 0 {
		return clip.CaretRect{}, false
	}
	defer cfRelease(sysWide)

	var focused uintptr
	if axUIElementCopyAttributeValue(sysWide, attrAXFocusedUIElement, &focused) != kAXErrorSuccess || focused == 0 {
		return clip.CaretRect{}, false
	}
	defer cfRelease(focused)

	var pid int32
	if axUIElementGetPid(focused, &pid) != kAXErrorSuccess || pid <= 0 || pid == l.ownPID {
		return clip.CaretRect{}, false
	}

	var role string
	if attrAXRole != 0 {
		var roleVal uintptr
		if axUIElementCopyAttributeValue(focused, attrAXRole, &roleVal) == kAXErrorSuccess && roleVal != 0 {
			role = cfStringToGoString(roleVal)
			cfRelease(roleVal)
		}
	}
	isTextInput := isDarwinTextInputRole(role)
	if !isTextInput {
		if role != "AXWebArea" {
			return clip.CaretRect{}, false
		}
		var settable bool
		if attrAXValue == 0 || axUIElementIsAttributeSettable == nil ||
			axUIElementIsAttributeSettable(focused, attrAXValue, &settable) != kAXErrorSuccess || !settable {
			return clip.CaretRect{}, false
		}
	}

	var rangeVal uintptr
	if axUIElementCopyAttributeValue(focused, attrAXSelectedRange, &rangeVal) != kAXErrorSuccess || rangeVal == 0 {
		return clip.CaretRect{}, false
	}
	defer cfRelease(rangeVal)

	var rng axCFRange
	if !axValueGetValue(rangeVal, kAXValueTypeCFRange, unsafe.Pointer(&rng)) {
		return clip.CaretRect{}, false
	}

	if rng.Length > 0 {
		r, ok := axBoundsForRange(focused, rangeVal)
		if !ok || r.Height > maxDarwinCaretHeight {
			return clip.CaretRect{}, false
		}
		return r, true
	}

	var wideFallback clip.CaretRect
	var hasWideFallback bool

	// 1. Direct caret range (accept only tight caret-sized rects).
	if r, ok := axBoundsForRange(focused, rangeVal); ok {
		if isTightDarwinCaretRect(r) {
			return clip.CaretRect{X: r.X, Y: r.Y, Width: 0, Height: r.Height}, true
		}
		wideFallback = r
		hasWideFallback = true
	}

	// 2. Character before caret (middle or end of text).
	var hasPrevChar bool
	if rng.Location > 0 {
		prev := axCFRange{Location: rng.Location - 1, Length: 1}
		prevVal := axValueCreate(kAXValueTypeCFRange, unsafe.Pointer(&prev))
		if prevVal != 0 {
			defer cfRelease(prevVal)
			if r, ok := axBoundsForRange(focused, prevVal); ok {
				hasPrevChar = true
				if isTightDarwinCharRect(r) {
					return clip.CaretRect{
						X:      r.X + r.Width,
						Y:      r.Y,
						Width:  0,
						Height: r.Height,
					}, true
				}
			}
		}
	}

	// 3. Character after caret (start of non-empty text).
	var hasNextChar bool
	next := axCFRange{Location: rng.Location, Length: 1}
	nextVal := axValueCreate(kAXValueTypeCFRange, unsafe.Pointer(&next))
	if nextVal != 0 {
		defer cfRelease(nextVal)
		if r, ok := axBoundsForRange(focused, nextVal); ok {
			hasNextChar = true
			if isTightDarwinCharRect(r) {
				return clip.CaretRect{
					X:      r.X,
					Y:      r.Y,
					Width:  0,
					Height: r.Height,
				}, true
			}
		}
	}

	// 4. Empty dedicated text input box only: anchor at its left edge instead of far right border.
	if isTextInput && rng.Location == 0 && !hasPrevChar && !hasNextChar && hasWideFallback {
		return clip.CaretRect{
			X:      wideFallback.X,
			Y:      wideFallback.Y,
			Width:  0,
			Height: min(wideFallback.Height, maxEmptyBoxCaretHeight),
		}, true
	}

	return clip.CaretRect{}, false
}

func axBoundsForRange(elem, rangeVal uintptr) (clip.CaretRect, bool) {
	var boundsVal uintptr
	if axUIElementCopyParameterizedAttributeValue(elem, attrAXBoundsForRange, rangeVal, &boundsVal) != kAXErrorSuccess || boundsVal == 0 {
		return clip.CaretRect{}, false
	}
	defer cfRelease(boundsVal)

	var rect axCGRect
	if !axValueGetValue(boundsVal, kAXValueTypeCGRect, unsafe.Pointer(&rect)) {
		return clip.CaretRect{}, false
	}
	r := clip.CaretRect{
		X:      rect.Origin.X,
		Y:      rect.Origin.Y,
		Width:  rect.Size.Width,
		Height: rect.Size.Height,
	}
	if !isValidDarwinCaretRect(r) {
		return clip.CaretRect{}, false
	}
	return r, true
}
