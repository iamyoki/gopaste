//go:build windows

package platform

import (
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"gopaste/internal/domain/clip"
)

const (
	whKeyboardLL = 13
	wmKeyDown    = 0x0100
	wmKeyUp      = 0x0101
	wmSysKeyDown = 0x0104
	wmSysKeyUp   = 0x0105
	vkShift      = 0x10
	vkMenu       = 0x12
	vkLWin       = 0x5B
	vkRWin       = 0x5C
	vkMenuMask   = 0xE8
	menuMaskTag  = 0x474F5031 // "GOP1": tags mask keys injected by this adapter
)

var (
	procSetWindowsHookExW   = user32DLL.NewProc("SetWindowsHookExW")
	procCallNextHookEx      = user32DLL.NewProc("CallNextHookEx")
	procUnhookWindowsHookEx = user32DLL.NewProc("UnhookWindowsHookEx")
	procGetAsyncKeyState    = user32DLL.NewProc("GetAsyncKeyState")

	lowLevelKeyboardCallback = sync.OnceValue(func() uintptr {
		return syscall.NewCallback(lowLevelKeyboardProc)
	})
	activeShortcutSession atomic.Pointer[shortcutSession]
)

type kbdLLHookStruct struct {
	vkCode      uint32
	scanCode    uint32
	flags       uint32
	time        uint32
	dwExtraInfo uintptr
}

type shortcutAction uint8

const (
	shortcutPass shortcutAction = iota
	shortcutSwallow
	shortcutSwallowAndTrigger
)

// shortcutMatcher tracks the Win+V state machine on the hook thread so it can
// be unit-tested without installing a live WH_KEYBOARD_LL hook.
type shortcutMatcher struct {
	lWinDown   bool
	rWinDown   bool
	vSwallowed bool
}

func (m *shortcutMatcher) handleKey(msg uint32, vk uint32, extra uintptr, queryDown func(uint16) bool) shortcutAction {
	if extra == menuMaskTag {
		return shortcutPass
	}
	switch msg {
	case wmKeyDown, wmSysKeyDown:
		switch vk {
		case vkLWin:
			m.lWinDown = true
		case vkRWin:
			m.rWinDown = true
		case vkV:
			if !m.lWinDown && !m.rWinDown {
				// Clear any stale swallowed flag if a previous V key-up was lost
				// across UAC, lock screen, or an elevated foreground window.
				m.vSwallowed = false
				return shortcutPass
			}
			// Re-verify live modifier state so a lost Win key-up (e.g. Win+L,
			// UAC, or elevated window) never leaves plain 'v' permanently stuck.
			if queryDown != nil && !queryDown(vkLWin) && !queryDown(vkRWin) {
				m.lWinDown = false
				m.rWinDown = false
				m.vSwallowed = false
				return shortcutPass
			}
			// Leave Win+Shift+V, Win+Ctrl+V, Win+Alt+V, etc. to Windows and other apps.
			if queryDown != nil && (queryDown(vkShift) || queryDown(vkControl) || queryDown(vkMenu)) {
				return shortcutPass
			}
			if m.vSwallowed {
				return shortcutSwallow
			}
			m.vSwallowed = true
			return shortcutSwallowAndTrigger
		}
	case wmKeyUp, wmSysKeyUp:
		switch vk {
		case vkLWin:
			m.lWinDown = false
		case vkRWin:
			m.rWinDown = false
		case vkV:
			if m.vSwallowed {
				m.vSwallowed = false
				return shortcutSwallow
			}
		}
	}
	return shortcutPass
}

// shortcutSession is one active WH_KEYBOARD_LL hook and its worker.
type shortcutSession struct {
	trigger     chan struct{}
	stop        chan struct{}
	threadID    uint32
	threadDone  chan struct{}
	triggerDone chan struct{}
	// matcher is only touched by the hook callback thread.
	matcher shortcutMatcher
}

type windowsShortcutGrabber struct {
	mu      sync.Mutex
	session *shortcutSession
}

var _ clip.ReservedShortcutGrabber = (*windowsShortcutGrabber)(nil)

// NewReservedShortcutGrabber returns the Windows adapter that intercepts an
// OS-reserved shortcut (Win+V) through a user-level low-level keyboard hook.
func NewReservedShortcutGrabber() clip.ReservedShortcutGrabber {
	return &windowsShortcutGrabber{}
}

func (g *windowsShortcutGrabber) Grab(shortcut string, onTrigger func()) bool {
	if g == nil || onTrigger == nil || shortcut != clip.WinVShortcut {
		return false
	}
	if !ensureShortcutProcs() {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.session != nil {
		return false
	}
	sess := &shortcutSession{
		trigger:     make(chan struct{}, 1),
		stop:        make(chan struct{}),
		threadDone:  make(chan struct{}),
		triggerDone: make(chan struct{}),
	}
	ready := make(chan bool, 1)
	go runShortcutHook(sess, ready)
	if !<-ready {
		<-sess.threadDone
		return false
	}
	g.session = sess
	go runShortcutTrigger(sess, onTrigger)
	return true
}

func (g *windowsShortcutGrabber) Release() {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	sess := g.session
	if sess == nil {
		return
	}
	g.session = nil
	close(sess.stop)
	if sess.threadID != 0 {
		procPostThreadMessageW.Call(uintptr(sess.threadID), wmQuitMsg, 0, 0)
	}
	<-sess.threadDone
	<-sess.triggerDone
}

func ensureShortcutProcs() bool {
	return procSetWindowsHookExW.Find() == nil &&
		procCallNextHookEx.Find() == nil &&
		procUnhookWindowsHookEx.Find() == nil &&
		procGetMessageW.Find() == nil &&
		procPeekMessageW.Find() == nil &&
		procPostThreadMessageW.Find() == nil &&
		procGetCurrentThreadId.Find() == nil &&
		procGetAsyncKeyState.Find() == nil &&
		procSendInput.Find() == nil
}

func runShortcutHook(sess *shortcutSession, ready chan<- bool) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(sess.threadDone)

	// Refuse to clobber another live hook owned by a different grabber instance.
	if !activeShortcutSession.CompareAndSwap(nil, sess) {
		ready <- false
		return
	}

	var msg [16]uintptr // MSG is 48 bytes on x64
	procPeekMessageW.Call(uintptr(unsafe.Pointer(&msg[0])), 0, 0, 0, 0)
	hook, _, _ := procSetWindowsHookExW.Call(whKeyboardLL, lowLevelKeyboardCallback(), 0, 0)
	if hook == 0 {
		activeShortcutSession.CompareAndSwap(sess, nil)
		ready <- false
		return
	}
	tid, _, _ := procGetCurrentThreadId.Call()
	sess.threadID = uint32(tid)
	ready <- true

	for {
		res, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg[0])), 0, 0, 0)
		if int32(res) <= 0 {
			break
		}
	}
	activeShortcutSession.CompareAndSwap(sess, nil)
	procUnhookWindowsHookEx.Call(hook)
}

func runShortcutTrigger(sess *shortcutSession, onTrigger func()) {
	defer close(sess.triggerDone)
	for {
		select {
		case <-sess.stop:
			return
		default:
		}
		select {
		case <-sess.stop:
			return
		case <-sess.trigger:
			select {
			case <-sess.stop:
				return
			default:
			}
			onTrigger()
		}
	}
}

func isKeyDownAsync(vk uint16) bool {
	state, _, _ := procGetAsyncKeyState.Call(uintptr(vk))
	return state&0x8000 != 0
}

func lowLevelKeyboardProc(nCode, wParam, lParam uintptr) uintptr {
	if int32(nCode) < 0 || lParam == 0 {
		return callNextHook(nCode, wParam, lParam)
	}
	sess := activeShortcutSession.Load()
	if sess == nil {
		return callNextHook(nCode, wParam, lParam)
	}
	var info *kbdLLHookStruct
	*(*uintptr)(unsafe.Pointer(&info)) = lParam
	switch sess.matcher.handleKey(uint32(wParam), info.vkCode, info.dwExtraInfo, isKeyDownAsync) {
	case shortcutSwallow:
		return 1
	case shortcutSwallowAndTrigger:
		injectMenuMaskKey()
		select {
		case sess.trigger <- struct{}{}:
		default:
		}
		return 1
	default:
		return callNextHook(nCode, wParam, lParam)
	}
}

func callNextHook(nCode, wParam, lParam uintptr) uintptr {
	res, _, _ := procCallNextHookEx.Call(0, nCode, wParam, lParam)
	return res
}

// injectMenuMaskKey sends a tagged unassigned key via SendInput so Windows does
// not open the Start menu when the swallowed Win+V ends with a lone Win release.
func injectMenuMaskKey() {
	events := [2]input{
		{typ: inputKeyboard, ki: keybdInput{wVk: vkMenuMask, dwExtraInfo: menuMaskTag}},
		{typ: inputKeyboard, ki: keybdInput{wVk: vkMenuMask, dwFlags: keyEventFKeyUp, dwExtraInfo: menuMaskTag}},
	}
	syscall.SyscallN(
		procSendInput.Addr(),
		uintptr(len(events)),
		uintptr(unsafe.Pointer(&events[0])),
		unsafe.Sizeof(events[0]),
	)
	runtime.KeepAlive(&events)
}
