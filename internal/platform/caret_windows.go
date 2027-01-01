//go:build windows

package platform

import (
	"context"
	"math"
	"os"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"gopaste/internal/domain/clip"
)

const (
	defaultCaretProbeTimeout = 80 * time.Millisecond

	coinitMultithreaded uint32 = 0x0
	clsctxInprocServer  uint32 = 0x1

	uiaValuePatternID   int32 = 10002
	uiaTextPatternID    int32 = 10014
	uiaTextPattern2ID   int32 = 10024
	uiaIsReadOnlyAttrID int32 = 40015

	uiaComboBoxControlTypeID int32 = 50003
	uiaEditControlTypeID     int32 = 50004
	uiaCustomControlTypeID   int32 = 50025
	uiaDocumentControlTypeID int32 = 50030

	textUnitCharacter int32 = 0
	textEndpointStart int32 = 0
	textEndpointEnd   int32 = 1

	maxCaretHeight         = 160.0
	maxEmptyBoxCaretHeight = 40.0

	objidCaret uint32 = 0xFFFFFFF8
	vtI4       uint16 = 3
	vtBool     uint16 = 11

	monitorFlagPrimary uint32 = 1
	monitorDefaultNear uint32 = 2
	mdtEffectiveDPI    uint32 = 0

	// COM vtable slot indices verified against Windows SDK 10.0.26100.0 headers.
	vtblIUIAutomationGetFocusedElement          = 8
	vtblIUIAutomationElemGetCurrentPattern      = 14
	vtblIUIAutomationElemGetProcessID           = 20
	vtblIUIAutomationElemGetControlType         = 21
	vtblIUIAutomationElemGetHasKeyboardFocus    = 26
	vtblIUIAutomationElemGetIsEnabled           = 28
	vtblIUIAutomationElemGetBoundingRect        = 43
	vtblIUIAutomationValuePatGetIsReadOnly      = 5
	vtblIUIAutomationTextPatGetSelection        = 5
	vtblIUIAutomationTextPat2GetCaretRange      = 10
	vtblIUIAutomationRangeArrGetLength          = 3
	vtblIUIAutomationRangeArrGetElement         = 4
	vtblIUIAutomationTextRangeClone             = 3
	vtblIUIAutomationTextRangeCompareEndpoints  = 5
	vtblIUIAutomationTextRangeExpand            = 6
	vtblIUIAutomationTextRangeGetAttributeValue = 9
	vtblIUIAutomationTextRangeBoundingRect      = 10
	vtblIUIAutomationTextRangeMoveEndpoint      = 14
	vtblIAccessibleAccLocation                  = 22
)

var (
	oleaccDLL   = windows.NewLazySystemDLL("oleacc.dll")
	oleaut32DLL = windows.NewLazySystemDLL("oleaut32.dll")

	procClientToScreen             = user32DLL.NewProc("ClientToScreen")
	procEnumDisplayMonitors        = user32DLL.NewProc("EnumDisplayMonitors")
	procGetMonitorInfoW            = user32DLL.NewProc("GetMonitorInfoW")
	procMonitorFromRect            = user32DLL.NewProc("MonitorFromRect")
	procGetDpiForMonitor           = shcoreDLL.NewProc("GetDpiForMonitor")
	procCoCreateInstance           = ole32DLL.NewProc("CoCreateInstance")
	procAccessibleObjectFromWindow = oleaccDLL.NewProc("AccessibleObjectFromWindow")
	procSafeArrayGetLBound         = oleaut32DLL.NewProc("SafeArrayGetLBound")
	procSafeArrayGetUBound         = oleaut32DLL.NewProc("SafeArrayGetUBound")
	procSafeArrayAccessData        = oleaut32DLL.NewProc("SafeArrayAccessData")
	procSafeArrayUnaccessData      = oleaut32DLL.NewProc("SafeArrayUnaccessData")
	procSafeArrayDestroy           = oleaut32DLL.NewProc("SafeArrayDestroy")
	procVariantClear               = oleaut32DLL.NewProc("VariantClear")

	clsidCUIAutomation          = mustGUID("{ff48dba4-60ef-4201-aa87-54103eef594e}")
	iidIUIAutomation            = mustGUID("{30cbe57d-d9d0-452a-ab13-7ac5ac4825ee}")
	iidIUIAutomationElement     = mustGUID("{d22108aa-8ac5-49a5-837b-37bbb3d7591e}")
	iidIUIAutomationValuePat    = mustGUID("{a94cd8b1-0844-4cd6-9d2d-640537ab39e9}")
	iidIUIAutomationTextPattern = mustGUID("{32eba289-3583-42c9-9c59-3b6d9a1e9b6a}")
	iidIUIAutomationTextPat2    = mustGUID("{506a921a-fcc9-409f-b23b-37eb74106872}")
	iidIAccessible              = mustGUID("{618736e0-3c3d-11cf-810c-00aa00389b71}")

	caretMonitors struct {
		mu  sync.Mutex
		all []caretFoundMonitor
	}
	caretMonitorEnumCallback = syscall.NewCallback(func(monitor, _, _, _ uintptr) uintptr {
		var info caretMonitorInfoEx
		info.cbSize = uint32(unsafe.Sizeof(info))
		if ok, _, _ := procGetMonitorInfoW.Call(monitor, uintptr(unsafe.Pointer(&info))); ok != 0 {
			caretMonitors.all = append(caretMonitors.all, caretFoundMonitor{
				monitor: monitor,
				info:    info,
			})
		}
		return 1
	})
)

type winPoint struct {
	X int32
	Y int32
}

type caretMonitorInfoEx struct {
	cbSize    uint32
	rcMonitor guiThreadRect
	rcWork    guiThreadRect
	dwFlags   uint32
	szDevice  [32]uint16
}

type caretFoundMonitor struct {
	monitor uintptr
	info    caretMonitorInfoEx
}

type monitorRectLayout struct {
	monitor uintptr
	pixel   guiThreadRect
	scale   float64
	originX float64
	originY float64
	primary bool
}

// variantI4 matches the 24-byte x64 Windows VARIANT layout for VT_I4.
type variantI4 struct {
	vt         uint16
	wReserved1 uint16
	wReserved2 uint16
	wReserved3 uint16
	lVal       int32
	pad        int32
	pad2       uintptr
}

// variantRaw matches the 24-byte x64 Windows VARIANT layout for out-parameters.
type variantRaw struct {
	vt         uint16
	wReserved1 uint16
	wReserved2 uint16
	wReserved3 uint16
	data       [16]byte
}

type caretProbeResult struct {
	rect clip.CaretRect
	ok   bool
}

type windowsCaretLocator struct {
	ownPID        uint32
	timeout       time.Duration
	getForeground func() uintptr
	windowPID     func(hwnd uintptr) uint32
	probeWin32    func(fgHWND uintptr) (phys clip.CaretRect, caretHWND, focusHWND uintptr, ok bool)
	probeSlow     func(fgHWND, caretHWND, focusHWND uintptr) (phys clip.CaretRect, ok bool)
	toLogical     func(phys clip.CaretRect) (clip.CaretRect, bool)
}

var _ clip.CaretLocator = (*windowsCaretLocator)(nil)

// NewCaretLocator returns the Windows CaretLocator adapter using a 3-tier
// probe chain: Win32 GetGUIThreadInfo, UI Automation (TextPattern2/TextPattern),
// and MSAA OBJID_CARET, bounded by an 80ms timeout for the slow COM tiers.
func NewCaretLocator() clip.CaretLocator {
	ownPID := uint32(os.Getpid())
	return &windowsCaretLocator{
		ownPID:  ownPID,
		timeout: defaultCaretProbeTimeout,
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
		probeWin32: queryWin32Caret,
		probeSlow: func(fgHWND, caretHWND, focusHWND uintptr) (clip.CaretRect, bool) {
			if r, ok := queryUIACaret(ownPID); ok {
				return r, true
			}
			if r, ok := queryMSAACaret(fgHWND, caretHWND, focusHWND); ok {
				return r, true
			}
			return clip.CaretRect{}, false
		},
		toLogical: physicalRectToLogicalOS,
	}
}

func (l *windowsCaretLocator) CaretBounds(ctx context.Context) (clip.CaretRect, bool) {
	if l == nil || l.getForeground == nil || l.windowPID == nil {
		return clip.CaretRect{}, false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return clip.CaretRect{}, false
	}

	fgHWND := l.getForeground()
	if fgHWND == 0 {
		return clip.CaretRect{}, false
	}
	pid := l.windowPID(fgHWND)
	if pid == 0 || pid == l.ownPID {
		return clip.CaretRect{}, false
	}

	var caretHWND, focusHWND uintptr
	if l.probeWin32 != nil {
		if phys, chwnd, fhwnd, ok := l.probeWin32(fgHWND); ok {
			if isValidCaretRect(phys) {
				if l.toLogical != nil {
					if logical, lok := l.toLogical(phys); lok && isValidCaretRect(logical) {
						return logical, true
					}
				} else {
					return phys, true
				}
			}
		} else {
			caretHWND = chwnd
			focusHWND = fhwnd
		}
	}

	if l.probeSlow == nil {
		return clip.CaretRect{}, false
	}

	timeout := l.timeout
	if timeout <= 0 {
		timeout = defaultCaretProbeTimeout
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	ch := make(chan caretProbeResult, 1)
	go func() {
		phys, ok := l.probeSlow(fgHWND, caretHWND, focusHWND)
		ch <- caretProbeResult{rect: phys, ok: ok}
	}()

	select {
	case res := <-ch:
		if !res.ok || !isValidCaretRect(res.rect) {
			return clip.CaretRect{}, false
		}
		if l.toLogical != nil {
			logical, lok := l.toLogical(res.rect)
			if !lok || !isValidCaretRect(logical) {
				return clip.CaretRect{}, false
			}
			return logical, true
		}
		return res.rect, true
	case <-probeCtx.Done():
		return clip.CaretRect{}, false
	}
}

func isValidCaretRect(r clip.CaretRect) bool {
	if math.IsNaN(r.X) || math.IsNaN(r.Y) || math.IsNaN(r.Width) || math.IsNaN(r.Height) {
		return false
	}
	if math.IsInf(r.X, 0) || math.IsInf(r.Y, 0) || math.IsInf(r.Width, 0) || math.IsInf(r.Height, 0) {
		return false
	}
	return r.Height > 0 && r.Width >= 0
}

func isEditableCaretControlType(controlType int32) bool {
	switch controlType {
	case uiaEditControlTypeID, uiaComboBoxControlTypeID, uiaDocumentControlTypeID, uiaCustomControlTypeID:
		return true
	default:
		return false
	}
}

func allowEmptyBoxCaretFallback(controlType int32) bool {
	return controlType == uiaEditControlTypeID || controlType == uiaComboBoxControlTypeID
}

func isTightCaretRect(r, elemBox clip.CaretRect, hasElemBox bool) bool {
	if !isValidCaretRect(r) || r.Height > maxCaretHeight {
		return false
	}
	if r.Width > max(12.0, r.Height*1.5) {
		return false
	}
	if hasElemBox && elemBox.Width > 80 && r.Width >= elemBox.Width*0.75 {
		return false
	}
	return true
}

func isTightCharRect(r, elemBox clip.CaretRect, hasElemBox bool) bool {
	if !isValidCaretRect(r) || r.Height > maxCaretHeight {
		return false
	}
	if r.Width > max(64.0, r.Height*3.0) {
		return false
	}
	if hasElemBox && elemBox.Width > 120 && r.Width >= elemBox.Width*0.75 {
		return false
	}
	return true
}

func collapseEmptyBoxCaret(box clip.CaretRect) clip.CaretRect {
	return clip.CaretRect{
		X:      box.X,
		Y:      box.Y,
		Width:  0,
		Height: min(box.Height, maxEmptyBoxCaretHeight),
	}
}

func queryWin32Caret(fgHWND uintptr) (clip.CaretRect, uintptr, uintptr, bool) {
	if fgHWND == 0 ||
		procGetWindowThreadProcessId.Find() != nil ||
		procGetGUIThreadInfo.Find() != nil ||
		procClientToScreen.Find() != nil {
		return clip.CaretRect{}, 0, 0, false
	}
	tid, _, _ := procGetWindowThreadProcessId.Call(fgHWND, 0)
	if tid == 0 {
		return clip.CaretRect{}, 0, 0, false
	}
	var info guiThreadInfo
	info.cbSize = uint32(unsafe.Sizeof(info))
	ok, _, _ := procGetGUIThreadInfo.Call(tid, uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return clip.CaretRect{}, 0, 0, false
	}
	if info.hwndCaret != 0 && info.rcCaret.Bottom > info.rcCaret.Top && info.rcCaret.Right >= info.rcCaret.Left {
		tl := winPoint{X: info.rcCaret.Left, Y: info.rcCaret.Top}
		br := winPoint{X: info.rcCaret.Right, Y: info.rcCaret.Bottom}
		okTL, _, _ := procClientToScreen.Call(info.hwndCaret, uintptr(unsafe.Pointer(&tl)))
		okBR, _, _ := procClientToScreen.Call(info.hwndCaret, uintptr(unsafe.Pointer(&br)))
		if okTL != 0 && okBR != 0 {
			r := clip.CaretRect{
				X:      float64(tl.X),
				Y:      float64(tl.Y),
				Width:  float64(br.X - tl.X),
				Height: float64(br.Y - tl.Y),
			}
			if isTightCaretRect(r, clip.CaretRect{}, false) {
				return r, info.hwndCaret, info.hwndFocus, true
			}
		}
	}
	return clip.CaretRect{}, info.hwndCaret, info.hwndFocus, false
}

type caretCOMObj struct {
	vtbl *[64]uintptr
}

func caretCOMCall(obj *caretCOMObj, slot int, args ...uintptr) uintptr {
	fn := obj.vtbl[slot]
	full := make([]uintptr, 1+len(args))
	full[0] = uintptr(unsafe.Pointer(obj))
	copy(full[1:], args)
	r, _, _ := syscall.SyscallN(fn, full...)
	return r
}

func caretCOMRelease(obj *caretCOMObj) {
	if obj == nil || obj.vtbl == nil {
		return
	}
	_ = caretCOMCall(obj, vtblRelease)
}

func queryUIACaret(ownPID uint32) (clip.CaretRect, bool) {
	if procCoInitializeEx.Find() != nil || procCoCreateInstance.Find() != nil {
		return clip.CaretRect{}, false
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hrInit, _, _ := procCoInitializeEx.Call(0, uintptr(coinitMultithreaded))
	initCode := uint32(hrInit)
	switch initCode {
	case comSOK, comSFalse:
		defer func() {
			if procCoUninitialize.Find() == nil {
				_, _, _ = procCoUninitialize.Call()
			}
		}()
	case comRPCChangedMode:
		// Thread already initialized with another COM apartment; do not uninitialize.
	default:
		return clip.CaretRect{}, false
	}

	var auto *caretCOMObj
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidCUIAutomation)),
		0,
		uintptr(clsctxInprocServer),
		uintptr(unsafe.Pointer(&iidIUIAutomation)),
		uintptr(unsafe.Pointer(&auto)),
	)
	if uint32(hr) != comSOK || auto == nil {
		return clip.CaretRect{}, false
	}
	defer caretCOMRelease(auto)

	var elem *caretCOMObj
	hr = caretCOMCall(auto, vtblIUIAutomationGetFocusedElement, uintptr(unsafe.Pointer(&elem)))
	if uint32(hr) != comSOK || elem == nil {
		return clip.CaretRect{}, false
	}
	defer caretCOMRelease(elem)

	var elemPID int32
	if hr = caretCOMCall(elem, vtblIUIAutomationElemGetProcessID, uintptr(unsafe.Pointer(&elemPID))); uint32(hr) != comSOK || elemPID <= 0 || uint32(elemPID) == ownPID {
		return clip.CaretRect{}, false
	}

	var controlType int32
	if hr = caretCOMCall(elem, vtblIUIAutomationElemGetControlType, uintptr(unsafe.Pointer(&controlType))); uint32(hr) != comSOK || !isEditableCaretControlType(controlType) {
		return clip.CaretRect{}, false
	}

	var hasFocus int32
	if hr = caretCOMCall(elem, vtblIUIAutomationElemGetHasKeyboardFocus, uintptr(unsafe.Pointer(&hasFocus))); uint32(hr) == comSOK && hasFocus == 0 {
		return clip.CaretRect{}, false
	}

	var isEnabled int32
	if hr = caretCOMCall(elem, vtblIUIAutomationElemGetIsEnabled, uintptr(unsafe.Pointer(&isEnabled))); uint32(hr) == comSOK && isEnabled == 0 {
		return clip.CaretRect{}, false
	}

	var valueEditable bool
	var vp *caretCOMObj
	hr = caretCOMCall(
		elem,
		vtblIUIAutomationElemGetCurrentPattern,
		uintptr(uiaValuePatternID),
		uintptr(unsafe.Pointer(&iidIUIAutomationValuePat)),
		uintptr(unsafe.Pointer(&vp)),
	)
	if uint32(hr) == comSOK && vp != nil {
		defer caretCOMRelease(vp)
		var isReadOnly int32
		if roHR := caretCOMCall(vp, vtblIUIAutomationValuePatGetIsReadOnly, uintptr(unsafe.Pointer(&isReadOnly))); uint32(roHR) == comSOK {
			if isReadOnly != 0 {
				return clip.CaretRect{}, false
			}
			valueEditable = true
		}
	}

	var elemBox clip.CaretRect
	var hasElemBox bool
	var elemRECT guiThreadRect
	if hr = caretCOMCall(elem, vtblIUIAutomationElemGetBoundingRect, uintptr(unsafe.Pointer(&elemRECT))); uint32(hr) == comSOK {
		cand := clip.CaretRect{
			X:      float64(elemRECT.Left),
			Y:      float64(elemRECT.Top),
			Width:  float64(elemRECT.Right - elemRECT.Left),
			Height: float64(elemRECT.Bottom - elemRECT.Top),
		}
		if isValidCaretRect(cand) && cand.Width > 0 {
			elemBox = cand
			hasElemBox = true
		}
	}

	allowEmptyBox := allowEmptyBoxCaretFallback(controlType)

	// Prefer IUIAutomationTextPattern2::GetCaretRange. If it succeeds and
	// reports no active caret, return false immediately rather than falling
	// through to GetSelection (which can anchor on stale outer containers).
	var tp2 *caretCOMObj
	hr = caretCOMCall(
		elem,
		vtblIUIAutomationElemGetCurrentPattern,
		uintptr(uiaTextPattern2ID),
		uintptr(unsafe.Pointer(&iidIUIAutomationTextPat2)),
		uintptr(unsafe.Pointer(&tp2)),
	)
	if uint32(hr) == comSOK && tp2 != nil {
		defer caretCOMRelease(tp2)
		var isActive int32
		var rng *caretCOMObj
		hr = caretCOMCall(tp2, vtblIUIAutomationTextPat2GetCaretRange, uintptr(unsafe.Pointer(&isActive)), uintptr(unsafe.Pointer(&rng)))
		if uint32(hr) == comSOK {
			if isActive == 0 || rng == nil {
				return clip.CaretRect{}, false
			}
			defer caretCOMRelease(rng)
			if ro, roKnown := textRangeReadOnlyState(rng); roKnown && ro {
				return clip.CaretRect{}, false
			}
			return boundingRectFromTextRange(rng, elemBox, hasElemBox, true, allowEmptyBox)
		}
	}

	// Fall back to IUIAutomationTextPattern::GetSelection only when TextPattern2
	// is unavailable or GetCaretRange itself failed.
	var tp *caretCOMObj
	hr = caretCOMCall(
		elem,
		vtblIUIAutomationElemGetCurrentPattern,
		uintptr(uiaTextPatternID),
		uintptr(unsafe.Pointer(&iidIUIAutomationTextPattern)),
		uintptr(unsafe.Pointer(&tp)),
	)
	if uint32(hr) == comSOK && tp != nil {
		defer caretCOMRelease(tp)
		var arr *caretCOMObj
		hr = caretCOMCall(tp, vtblIUIAutomationTextPatGetSelection, uintptr(unsafe.Pointer(&arr)))
		if uint32(hr) == comSOK && arr != nil {
			defer caretCOMRelease(arr)
			var length int32
			if hr = caretCOMCall(arr, vtblIUIAutomationRangeArrGetLength, uintptr(unsafe.Pointer(&length))); uint32(hr) == comSOK && length > 0 {
				var rng *caretCOMObj
				if hr = caretCOMCall(arr, vtblIUIAutomationRangeArrGetElement, uintptr(length-1), uintptr(unsafe.Pointer(&rng))); uint32(hr) == comSOK && rng != nil {
					defer caretCOMRelease(rng)
					ro, roKnown := textRangeReadOnlyState(rng)
					if roKnown && ro {
						return clip.CaretRect{}, false
					}
					if (controlType == uiaDocumentControlTypeID || controlType == uiaCustomControlTypeID) && !valueEditable && !(roKnown && !ro) {
						return clip.CaretRect{}, false
					}
					if rect, ok := boundingRectFromTextRange(rng, elemBox, hasElemBox, false, allowEmptyBox); ok {
						return rect, true
					}
				}
			}
		}
	}

	return clip.CaretRect{}, false
}

func textRangeReadOnlyState(rng *caretCOMObj) (bool, bool) {
	var v variantRaw
	hr := caretCOMCall(
		rng,
		vtblIUIAutomationTextRangeGetAttributeValue,
		uintptr(uiaIsReadOnlyAttrID),
		uintptr(unsafe.Pointer(&v)),
	)
	if uint32(hr) != comSOK {
		return false, false
	}
	if procVariantClear.Find() == nil {
		defer func() {
			_, _, _ = procVariantClear.Call(uintptr(unsafe.Pointer(&v)))
		}()
	}
	if v.vt != vtBool {
		return false, false
	}
	vb := int16(uint16(v.data[0]) | uint16(v.data[1])<<8)
	return vb != 0, true
}

type degenerateCaretProbes struct {
	directRect    func() (clip.CaretRect, bool)
	prevCharRect  func() (rect clip.CaretRect, moved bool, ok bool)
	nextCharRect  func() (rect clip.CaretRect, moved bool, ok bool)
	expandBoxRect func() (clip.CaretRect, bool)
}

func resolveDegenerateCaretRect(elemBox clip.CaretRect, hasElemBox, allowEmptyBox bool, p degenerateCaretProbes) (clip.CaretRect, bool) {
	var wideFallback clip.CaretRect
	var hasWideFallback bool

	if p.directRect != nil {
		if rect, ok := p.directRect(); ok {
			if isTightCaretRect(rect, elemBox, hasElemBox) {
				return clip.CaretRect{X: rect.X, Y: rect.Y, Width: 0, Height: rect.Height}, true
			}
			wideFallback = rect
			hasWideFallback = true
		}
	}

	var movedPrev, movedNext bool
	if p.prevCharRect != nil {
		rect, moved, ok := p.prevCharRect()
		movedPrev = moved
		if moved && ok && isTightCharRect(rect, elemBox, hasElemBox) {
			return clip.CaretRect{
				X:      rect.X + rect.Width,
				Y:      rect.Y,
				Width:  0,
				Height: rect.Height,
			}, true
		}
	}

	if p.nextCharRect != nil {
		rect, moved, ok := p.nextCharRect()
		movedNext = moved
		if moved && ok && isTightCharRect(rect, elemBox, hasElemBox) {
			return clip.CaretRect{
				X:      rect.X,
				Y:      rect.Y,
				Width:  0,
				Height: rect.Height,
			}, true
		}
	}

	// Empty dedicated text input (Edit/ComboBox only): anchor at left edge
	// instead of far right border. Never collapse Document/Custom containers.
	if allowEmptyBox && !movedPrev && !movedNext {
		if !hasWideFallback && p.expandBoxRect != nil {
			if box, ok := p.expandBoxRect(); ok && isValidCaretRect(box) {
				wideFallback = box
				hasWideFallback = true
			}
		}
		if !hasWideFallback && hasElemBox && isValidCaretRect(elemBox) {
			wideFallback = elemBox
			hasWideFallback = true
		}
		if hasWideFallback {
			return collapseEmptyBoxCaret(wideFallback), true
		}
	}

	// Fall back to caller / cursor position instead of anchoring to a container border.
	return clip.CaretRect{}, false
}

func boundingRectFromTextRange(rng *caretCOMObj, elemBox clip.CaretRect, hasElemBox, assumeDegenerate, allowEmptyBox bool) (clip.CaretRect, bool) {
	degenerate := assumeDegenerate
	var cmp int32
	if hr := caretCOMCall(
		rng,
		vtblIUIAutomationTextRangeCompareEndpoints,
		uintptr(textEndpointStart),
		uintptr(unsafe.Pointer(rng)),
		uintptr(textEndpointEnd),
		uintptr(unsafe.Pointer(&cmp)),
	); uint32(hr) == comSOK {
		degenerate = cmp == 0
	}

	if !degenerate {
		rect, ok := readLastSafeArrayRect(rng)
		if !ok || rect.Height > maxCaretHeight {
			return clip.CaretRect{}, false
		}
		if hasElemBox && elemBox.Width > 120 && rect.Width >= elemBox.Width*0.85 && rect.Height >= elemBox.Height*0.85 {
			return clip.CaretRect{}, false
		}
		return rect, true
	}

	return resolveDegenerateCaretRect(elemBox, hasElemBox, allowEmptyBox, degenerateCaretProbes{
		directRect: func() (clip.CaretRect, bool) {
			return readLastSafeArrayRect(rng)
		},
		prevCharRect: func() (clip.CaretRect, bool, bool) {
			var prev *caretCOMObj
			if hr := caretCOMCall(rng, vtblIUIAutomationTextRangeClone, uintptr(unsafe.Pointer(&prev))); uint32(hr) != comSOK || prev == nil {
				return clip.CaretRect{}, false, false
			}
			defer caretCOMRelease(prev)
			var moved int32
			hr := caretCOMCall(
				prev,
				vtblIUIAutomationTextRangeMoveEndpoint,
				uintptr(textEndpointStart),
				uintptr(textUnitCharacter),
				^uintptr(0), // -1
				uintptr(unsafe.Pointer(&moved)),
			)
			if uint32(hr) != comSOK || moved == 0 {
				return clip.CaretRect{}, false, false
			}
			rect, ok := readLastSafeArrayRect(prev)
			return rect, true, ok
		},
		nextCharRect: func() (clip.CaretRect, bool, bool) {
			var next *caretCOMObj
			if hr := caretCOMCall(rng, vtblIUIAutomationTextRangeClone, uintptr(unsafe.Pointer(&next))); uint32(hr) != comSOK || next == nil {
				return clip.CaretRect{}, false, false
			}
			defer caretCOMRelease(next)
			var moved int32
			hr := caretCOMCall(
				next,
				vtblIUIAutomationTextRangeMoveEndpoint,
				uintptr(textEndpointEnd),
				uintptr(textUnitCharacter),
				1,
				uintptr(unsafe.Pointer(&moved)),
			)
			if uint32(hr) != comSOK || moved == 0 {
				return clip.CaretRect{}, false, false
			}
			rect, ok := readLastSafeArrayRect(next)
			return rect, true, ok
		},
		expandBoxRect: func() (clip.CaretRect, bool) {
			var expanded *caretCOMObj
			if hr := caretCOMCall(rng, vtblIUIAutomationTextRangeClone, uintptr(unsafe.Pointer(&expanded))); uint32(hr) != comSOK || expanded == nil {
				return clip.CaretRect{}, false
			}
			defer caretCOMRelease(expanded)
			_ = caretCOMCall(expanded, vtblIUIAutomationTextRangeExpand, uintptr(textUnitCharacter))
			return readLastSafeArrayRect(expanded)
		},
	})
}

func readLastSafeArrayRect(rng *caretCOMObj) (clip.CaretRect, bool) {
	if procSafeArrayGetLBound.Find() != nil ||
		procSafeArrayGetUBound.Find() != nil ||
		procSafeArrayAccessData.Find() != nil ||
		procSafeArrayUnaccessData.Find() != nil ||
		procSafeArrayDestroy.Find() != nil {
		return clip.CaretRect{}, false
	}
	var psa uintptr
	hr := caretCOMCall(rng, vtblIUIAutomationTextRangeBoundingRect, uintptr(unsafe.Pointer(&psa)))
	if uint32(hr) != comSOK || psa == 0 {
		return clip.CaretRect{}, false
	}
	defer func() {
		_, _, _ = procSafeArrayDestroy.Call(psa)
	}()

	var lbound, ubound int32
	if r, _, _ := procSafeArrayGetLBound.Call(psa, 1, uintptr(unsafe.Pointer(&lbound))); uint32(r) != comSOK {
		return clip.CaretRect{}, false
	}
	if r, _, _ := procSafeArrayGetUBound.Call(psa, 1, uintptr(unsafe.Pointer(&ubound))); uint32(r) != comSOK {
		return clip.CaretRect{}, false
	}
	count := int(ubound - lbound + 1)
	if count < 4 {
		return clip.CaretRect{}, false
	}

	var dataPtr *float64
	if r, _, _ := procSafeArrayAccessData.Call(psa, uintptr(unsafe.Pointer(&dataPtr))); uint32(r) != comSOK || dataPtr == nil {
		return clip.CaretRect{}, false
	}
	defer func() {
		_, _, _ = procSafeArrayUnaccessData.Call(psa)
	}()

	vals := unsafe.Slice(dataPtr, count)
	for i := (count / 4) - 1; i >= 0; i-- {
		base := i * 4
		cand := clip.CaretRect{
			X:      vals[base],
			Y:      vals[base+1],
			Width:  vals[base+2],
			Height: vals[base+3],
		}
		if isValidCaretRect(cand) {
			return cand, true
		}
	}
	return clip.CaretRect{}, false
}

func queryMSAACaret(fgHWND, caretHWND, focusHWND uintptr) (clip.CaretRect, bool) {
	if procAccessibleObjectFromWindow.Find() != nil {
		return clip.CaretRect{}, false
	}
	targets := [3]uintptr{caretHWND, focusHWND, fgHWND}
	for i, hwnd := range targets {
		if hwnd == 0 {
			continue
		}
		dup := false
		for j := range i {
			if targets[j] == hwnd {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		var acc *caretCOMObj
		hr, _, _ := procAccessibleObjectFromWindow.Call(
			hwnd,
			uintptr(objidCaret),
			uintptr(unsafe.Pointer(&iidIAccessible)),
			uintptr(unsafe.Pointer(&acc)),
		)
		if uint32(hr) != comSOK || acc == nil {
			continue
		}
		var x, y, w, h int32
		child := variantI4{vt: vtI4, lVal: 0}
		callHR := caretCOMCall(
			acc,
			vtblIAccessibleAccLocation,
			uintptr(unsafe.Pointer(&x)),
			uintptr(unsafe.Pointer(&y)),
			uintptr(unsafe.Pointer(&w)),
			uintptr(unsafe.Pointer(&h)),
			uintptr(unsafe.Pointer(&child)),
		)
		caretCOMRelease(acc)
		if uint32(callHR) == comSOK {
			r := clip.CaretRect{
				X:      float64(x),
				Y:      float64(y),
				Width:  float64(w),
				Height: float64(h),
			}
			if isTightCaretRect(r, clip.CaretRect{}, false) {
				return r, true
			}
		}
	}
	return clip.CaretRect{}, false
}

// layoutMonitorRects mirrors NSGo v0.8.0's internal layoutMonitors so physical
// pixel coordinates map into the exact same logical point space as Env.Displays
// and Window.ShowAt.
func layoutMonitorRects(found []caretFoundMonitor, scales []float64) []monitorRectLayout {
	if len(found) == 0 || len(found) != len(scales) {
		return nil
	}
	primaryIdx := 0
	for i := range found {
		if found[i].info.dwFlags&monitorFlagPrimary != 0 {
			primaryIdx = i
			break
		}
	}
	base := found[primaryIdx].info.rcMonitor
	least := scales[0]
	for _, s := range scales {
		if s > 0 && (least <= 0 || s < least) {
			least = s
		}
	}
	if least <= 0 {
		least = 1
	}

	out := make([]monitorRectLayout, 0, len(found))
	for i, item := range found {
		scale := scales[i]
		if scale <= 0 {
			scale = 1
		}
		out = append(out, monitorRectLayout{
			monitor: item.monitor,
			pixel:   item.info.rcMonitor,
			scale:   scale,
			originX: float64(item.info.rcMonitor.Left-base.Left) / least,
			originY: float64(item.info.rcMonitor.Top-base.Top) / least,
			primary: item.info.dwFlags&monitorFlagPrimary != 0,
		})
	}
	return out
}

func physicalRectToLogical(phys clip.CaretRect, layouts []monitorRectLayout, targetMonitor uintptr) (clip.CaretRect, bool) {
	if !isValidCaretRect(phys) || len(layouts) == 0 {
		return clip.CaretRect{}, false
	}
	var chosen *monitorRectLayout
	if targetMonitor != 0 {
		for i := range layouts {
			if layouts[i].monitor == targetMonitor {
				chosen = &layouts[i]
				break
			}
		}
	}
	if chosen == nil {
		px := int32(math.Round(phys.X))
		py := int32(math.Round(phys.Y))
		for i := range layouts {
			r := layouts[i].pixel
			if px >= r.Left && px < r.Right && py >= r.Top && py < r.Bottom {
				chosen = &layouts[i]
				break
			}
		}
	}
	if chosen == nil {
		chosen = &layouts[0]
	}
	logical := clip.CaretRect{
		X:      chosen.originX + (phys.X-float64(chosen.pixel.Left))/chosen.scale,
		Y:      chosen.originY + (phys.Y-float64(chosen.pixel.Top))/chosen.scale,
		Width:  phys.Width / chosen.scale,
		Height: phys.Height / chosen.scale,
	}
	if !isValidCaretRect(logical) {
		return clip.CaretRect{}, false
	}
	return logical, true
}

func physicalRectToLogicalOS(phys clip.CaretRect) (clip.CaretRect, bool) {
	if procEnumDisplayMonitors.Find() != nil || procGetMonitorInfoW.Find() != nil {
		return clip.CaretRect{}, false
	}
	caretMonitors.mu.Lock()
	caretMonitors.all = nil
	_, _, _ = procEnumDisplayMonitors.Call(0, 0, caretMonitorEnumCallback, 0)
	found := make([]caretFoundMonitor, len(caretMonitors.all))
	copy(found, caretMonitors.all)
	caretMonitors.all = nil
	caretMonitors.mu.Unlock()

	if len(found) == 0 {
		return clip.CaretRect{}, false
	}

	scales := make([]float64, len(found))
	for i, item := range found {
		scales[i] = 1
		if procGetDpiForMonitor.Find() == nil {
			var dpiX, dpiY uint32
			if r, _, _ := procGetDpiForMonitor.Call(
				item.monitor,
				uintptr(mdtEffectiveDPI),
				uintptr(unsafe.Pointer(&dpiX)),
				uintptr(unsafe.Pointer(&dpiY)),
			); r == 0 && dpiX > 0 {
				scales[i] = float64(dpiX) / 96.0
			}
		}
	}

	var targetMonitor uintptr
	if procMonitorFromRect.Find() == nil {
		px := int32(math.Round(phys.X))
		py := int32(math.Round(phys.Y))
		bounds := guiThreadRect{Left: px, Top: py, Right: px + 1, Bottom: py + 1}
		targetMonitor, _, _ = procMonitorFromRect.Call(uintptr(unsafe.Pointer(&bounds)), uintptr(monitorDefaultNear))
	}

	return physicalRectToLogical(phys, layoutMonitorRects(found, scales), targetMonitor)
}
