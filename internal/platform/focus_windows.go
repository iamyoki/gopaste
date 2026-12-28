//go:build windows

package platform

import (
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"gopaste/internal/domain/clip"
)

var (
	kernel32DLL = windows.NewLazySystemDLL("kernel32.dll")

	procGetForegroundWindow      = user32DLL.NewProc("GetForegroundWindow")
	procGetWindowThreadProcessId = user32DLL.NewProc("GetWindowThreadProcessId")
	procGetGUIThreadInfo         = user32DLL.NewProc("GetGUIThreadInfo")
	procGetAncestor              = user32DLL.NewProc("GetAncestor")
	procAttachThreadInput        = user32DLL.NewProc("AttachThreadInput")
	procIsWindow                 = user32DLL.NewProc("IsWindow")
	procSetForegroundWindow      = user32DLL.NewProc("SetForegroundWindow")
	procBringWindowToTop         = user32DLL.NewProc("BringWindowToTop")
	procSetFocus                 = user32DLL.NewProc("SetFocus")
	procSetWinEventHook          = user32DLL.NewProc("SetWinEventHook")
	procUnhookWinEvent           = user32DLL.NewProc("UnhookWinEvent")
	procGetMessageW              = user32DLL.NewProc("GetMessageW")
	procPeekMessageW             = user32DLL.NewProc("PeekMessageW")
	procPostThreadMessageW       = user32DLL.NewProc("PostThreadMessageW")
	procGetCurrentThreadId       = kernel32DLL.NewProc("GetCurrentThreadId")

	fgEventHookCallback = syscall.NewCallback(winForegroundEventProc)
	activeFocusTracker  atomic.Pointer[windowsFocusRestorer]
)

const (
	gaRoot                    = 2
	eventSystemForeground     = 0x0003
	winEventOutOfContext      = 0x0000
	winEventSkipOwnProcess    = 0x0002
	wmQuitMsg                 = 0x0012
)

type guiThreadRect struct {
	Left, Top, Right, Bottom int32
}

type guiThreadInfo struct {
	cbSize        uint32
	flags         uint32
	hwndActive    uintptr
	hwndFocus     uintptr
	hwndCapture   uintptr
	hwndMenuOwner uintptr
	hwndMoveSize  uintptr
	hwndCaret     uintptr
	rcCaret       guiThreadRect
}

type windowsFocusRestorer struct {
	mu              sync.Mutex
	hwnd            uintptr
	focusHWND       uintptr
	ownPID          uint32
	getForeground   func() uintptr
	windowPID       func(hwnd uintptr) uint32
	windowThread    func(hwnd uintptr) uint32
	currentThread   func() uint32
	focusedControl  func(root uintptr) uintptr
	isWindow        func(hwnd uintptr) bool
	isChildOf       func(child, root uintptr) bool
	attachInput     func(from, to uint32, attach bool)
	setForeground   func(hwnd uintptr) bool
	setFocus        func(hwnd uintptr)
	checkElevated   func(pid uint32) (elevated, ok bool)
	ownElevated     bool
	ownElevatedRead bool

	trackMu       sync.Mutex
	tracking      bool
	trackThreadID uint32
	trackDone     chan struct{}
}

var (
	_ clip.FocusRestorer    = (*windowsFocusRestorer)(nil)
	_ clip.ElevationChecker = (*windowsFocusRestorer)(nil)
	_ clip.FocusTracker     = (*windowsFocusRestorer)(nil)
)

// NewFocusRestorer returns the Windows focus-capture/restore adapter backed by
// Win32 GetForegroundWindow, GetGUIThreadInfo, AttachThreadInput,
// SetForegroundWindow, SetFocus, and TokenElevation checks for UIPI.
func NewFocusRestorer() clip.FocusRestorer {
	ownElevated, _ := queryProcessElevated(uint32(os.Getpid()))
	return &windowsFocusRestorer{
		ownPID:          uint32(os.Getpid()),
		ownElevated:     ownElevated,
		ownElevatedRead: true,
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
		windowThread: func(hwnd uintptr) uint32 {
			if procGetWindowThreadProcessId.Find() != nil || hwnd == 0 {
				return 0
			}
			tid, _, _ := procGetWindowThreadProcessId.Call(hwnd, 0)
			return uint32(tid)
		},
		currentThread: func() uint32 {
			if procGetCurrentThreadId.Find() != nil {
				return 0
			}
			tid, _, _ := procGetCurrentThreadId.Call()
			return uint32(tid)
		},
		focusedControl: queryFocusedControl,
		isWindow: func(hwnd uintptr) bool {
			if procIsWindow.Find() != nil || hwnd == 0 {
				return false
			}
			ok, _, _ := procIsWindow.Call(hwnd)
			return ok != 0
		},
		isChildOf: func(child, root uintptr) bool {
			if procGetAncestor.Find() != nil || child == 0 || root == 0 {
				return false
			}
			anc, _, _ := procGetAncestor.Call(child, gaRoot)
			return anc == root
		},
		attachInput: func(from, to uint32, attach bool) {
			if procAttachThreadInput.Find() != nil || from == 0 || to == 0 || from == to {
				return
			}
			flag := uintptr(0)
			if attach {
				flag = 1
			}
			_, _, _ = procAttachThreadInput.Call(uintptr(from), uintptr(to), flag)
		},
		setForeground: func(hwnd uintptr) bool {
			if procSetForegroundWindow.Find() != nil || hwnd == 0 {
				return false
			}
			if procBringWindowToTop.Find() == nil {
				_, _, _ = procBringWindowToTop.Call(hwnd)
			}
			ok, _, _ := procSetForegroundWindow.Call(hwnd)
			return ok != 0
		},
		setFocus: func(hwnd uintptr) {
			if procSetFocus.Find() != nil || hwnd == 0 {
				return
			}
			_, _, _ = procSetFocus.Call(hwnd)
		},
		checkElevated: queryProcessElevated,
	}
}

func queryFocusedControl(root uintptr) uintptr {
	if root == 0 || procGetWindowThreadProcessId.Find() != nil || procGetGUIThreadInfo.Find() != nil {
		return 0
	}
	tid, _, _ := procGetWindowThreadProcessId.Call(root, 0)
	if tid == 0 {
		return 0
	}
	var info guiThreadInfo
	info.cbSize = uint32(unsafe.Sizeof(info))
	ok, _, _ := procGetGUIThreadInfo.Call(tid, uintptr(unsafe.Pointer(&info)))
	if ok == 0 || info.hwndFocus == 0 || info.hwndFocus == root {
		return 0
	}
	if procGetAncestor.Find() == nil {
		anc, _, _ := procGetAncestor.Call(info.hwndFocus, gaRoot)
		if anc != root {
			return 0
		}
	}
	return info.hwndFocus
}

func queryProcessElevated(pid uint32) (bool, bool) {
	if pid == 0 {
		return false, false
	}
	hProc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false, false
	}
	defer func() { _ = windows.CloseHandle(hProc) }()
	var tok windows.Token
	if err := windows.OpenProcessToken(hProc, windows.TOKEN_QUERY, &tok); err != nil {
		return false, false
	}
	defer func() { _ = tok.Close() }()
	return tok.IsElevated(), true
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
	var focusHWND uintptr
	if f.focusedControl != nil {
		focusHWND = f.focusedControl(hwnd)
	}
	f.mu.Lock()
	f.hwnd = hwnd
	f.focusHWND = focusHWND
	f.mu.Unlock()
}

func (f *windowsFocusRestorer) Restore() bool {
	if f == nil || f.isWindow == nil || f.setForeground == nil || f.getForeground == nil {
		return false
	}
	f.mu.Lock()
	hwnd := f.hwnd
	focusHWND := f.focusHWND
	f.mu.Unlock()
	if hwnd == 0 || !f.isWindow(hwnd) {
		return false
	}
	if f.getForeground() != hwnd {
		var curTID, fgTID, targetTID uint32
		if f.currentThread != nil {
			curTID = f.currentThread()
		}
		if f.windowThread != nil {
			if fg := f.getForeground(); fg != 0 && fg != hwnd {
				fgTID = f.windowThread(fg)
			}
			targetTID = f.windowThread(hwnd)
		}
		if f.attachInput != nil {
			if fgTID != 0 && fgTID != curTID {
				f.attachInput(curTID, fgTID, true)
				defer f.attachInput(curTID, fgTID, false)
			}
			if targetTID != 0 && targetTID != curTID && targetTID != fgTID {
				f.attachInput(curTID, targetTID, true)
				defer f.attachInput(curTID, targetTID, false)
			}
		}
		_ = f.setForeground(hwnd)
		if f.getForeground() != hwnd {
			return false
		}
	}
	f.restoreFocusControl(hwnd, focusHWND)
	return true
}

func (f *windowsFocusRestorer) restoreFocusControl(root, focusHWND uintptr) {
	if focusHWND == 0 || f.setFocus == nil || !f.isWindow(focusHWND) {
		return
	}
	if f.isChildOf != nil && !f.isChildOf(focusHWND, root) {
		return
	}
	var curTID, targetTID uint32
	if f.currentThread != nil {
		curTID = f.currentThread()
	}
	if f.windowThread != nil {
		targetTID = f.windowThread(root)
	}
	if f.attachInput != nil && targetTID != 0 && targetTID != curTID {
		f.attachInput(curTID, targetTID, true)
		defer f.attachInput(curTID, targetTID, false)
	}
	f.setFocus(focusHWND)
}

func (f *windowsFocusRestorer) IsTargetElevated() bool {
	if f == nil || f.checkElevated == nil || f.windowPID == nil || f.isWindow == nil {
		return false
	}
	if f.ownElevatedRead && f.ownElevated {
		return false
	}
	f.mu.Lock()
	hwnd := f.hwnd
	f.mu.Unlock()
	if hwnd == 0 || !f.isWindow(hwnd) {
		return false
	}
	pid := f.windowPID(hwnd)
	if pid == 0 || pid == f.ownPID {
		return false
	}
	targetElev, ok := f.checkElevated(pid)
	if !ok {
		return false
	}
	return targetElev
}

func winForegroundEventProc(_, event, hwnd, idObject, idChild, _, _ uintptr) uintptr {
	if event != eventSystemForeground || hwnd == 0 {
		return 0
	}
	if tr := activeFocusTracker.Load(); tr != nil {
		tr.captureWindow(hwnd)
	}
	return 0
}

func (f *windowsFocusRestorer) captureWindow(hwnd uintptr) {
	if f == nil || hwnd == 0 || f.windowPID == nil {
		return
	}
	pid := f.windowPID(hwnd)
	if pid == 0 || pid == f.ownPID {
		return
	}
	var focusHWND uintptr
	if f.focusedControl != nil {
		focusHWND = f.focusedControl(hwnd)
	}
	f.mu.Lock()
	f.hwnd = hwnd
	f.focusHWND = focusHWND
	f.mu.Unlock()
}

// StartTracking subscribes to Win32 EVENT_SYSTEM_FOREGROUND events on a
// dedicated message-loop thread (zero polling, no keyboard/mouse hooks).
func (f *windowsFocusRestorer) StartTracking() {
	if f == nil || procSetWinEventHook.Find() != nil || procGetMessageW.Find() != nil {
		return
	}
	f.trackMu.Lock()
	if f.tracking {
		f.trackMu.Unlock()
		return
	}
	f.tracking = true
	done := make(chan struct{})
	f.trackDone = done
	f.trackMu.Unlock()

	activeFocusTracker.Store(f)
	ready := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer func() {
			close(done)
			f.trackMu.Lock()
			if f.trackDone == done {
				f.trackThreadID = 0
				f.trackDone = nil
				f.tracking = false
			}
			f.trackMu.Unlock()
		}()

		var msg [16]uintptr // MSG is 48 bytes on x64
		if procPeekMessageW.Find() == nil {
			procPeekMessageW.Call(uintptr(unsafe.Pointer(&msg[0])), 0, 0, 0, 0)
		}
		tid := uint32(0)
		if f.currentThread != nil {
			tid = f.currentThread()
		}
		hook, _, _ := procSetWinEventHook.Call(
			eventSystemForeground,
			eventSystemForeground,
			0,
			fgEventHookCallback,
			0,
			0,
			winEventOutOfContext|winEventSkipOwnProcess,
		)
		f.trackMu.Lock()
		stillTracking := f.tracking
		if stillTracking && hook != 0 {
			f.trackThreadID = tid
		}
		f.trackMu.Unlock()
		close(ready)
		if hook == 0 || !stillTracking {
			if hook != 0 && procUnhookWinEvent.Find() == nil {
				procUnhookWinEvent.Call(hook)
			}
			return
		}
		for {
			res, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg[0])), 0, 0, 0)
			if int32(res) <= 0 {
				break
			}
		}
		if procUnhookWinEvent.Find() == nil {
			procUnhookWinEvent.Call(hook)
		}
	}()
	<-ready
}

// StopTracking unsubscribes the EVENT_SYSTEM_FOREGROUND hook and exits its thread.
func (f *windowsFocusRestorer) StopTracking() {
	if f == nil {
		return
	}
	f.trackMu.Lock()
	if !f.tracking {
		f.trackMu.Unlock()
		return
	}
	f.tracking = false
	tid := f.trackThreadID
	f.trackThreadID = 0
	f.trackMu.Unlock()

	activeFocusTracker.CompareAndSwap(f, nil)
	if tid != 0 && procPostThreadMessageW.Find() == nil {
		procPostThreadMessageW.Call(uintptr(tid), wmQuitMsg, 0, 0)
	}
}
