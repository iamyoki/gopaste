//go:build windows

package platform

import (
	"context"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"gopaste/internal/domain/clip"
)

const (
	inputKeyboard  = 1
	keyEventFKeyUp = 0x0002
	vkControl      = 0x11
	vkV            = 0x56
)

type keybdInput struct {
	wVk         uint16
	wScan       uint16
	dwFlags     uint32
	time        uint32
	dwExtraInfo uintptr
}

// input matches the 64-bit Windows INPUT struct layout (40 bytes).
type input struct {
	typ uint32
	_   uint32
	ki  keybdInput
	_   [8]byte
}

var (
	user32DLL     = windows.NewLazySystemDLL("user32.dll")
	procSendInput = user32DLL.NewProc("SendInput")
)

func buildPasteInputs() [4]input {
	return [4]input{
		{typ: inputKeyboard, ki: keybdInput{wVk: vkControl}},
		{typ: inputKeyboard, ki: keybdInput{wVk: vkV}},
		{typ: inputKeyboard, ki: keybdInput{wVk: vkV, dwFlags: keyEventFKeyUp}},
		{typ: inputKeyboard, ki: keybdInput{wVk: vkControl, dwFlags: keyEventFKeyUp}},
	}
}

type windowsPaster struct{}

var _ clip.Paster = windowsPaster{}

// NewPaster returns the Windows Auto-Paste adapter using SendInput (Ctrl+V).
func NewPaster() clip.Paster { return windowsPaster{} }

func (windowsPaster) Paste(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := procSendInput.Find(); err != nil {
		return fmt.Errorf("platform: find SendInput: %w", err)
	}
	events := buildPasteInputs()
	sent, _, err := syscall.SyscallN(
		procSendInput.Addr(),
		uintptr(len(events)),
		uintptr(unsafe.Pointer(&events[0])),
		unsafe.Sizeof(events[0]),
	)
	runtime.KeepAlive(&events)
	if sent != uintptr(len(events)) {
		return fmt.Errorf("platform: SendInput sent %d/%d events: %w", sent, len(events), err)
	}
	return nil
}
