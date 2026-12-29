//go:build windows

package platform

import (
	"testing"

	"gopaste/internal/domain/clip"
)

func keyQuery(down ...uint16) func(uint16) bool {
	set := make(map[uint16]bool, len(down))
	for _, vk := range down {
		set[vk] = true
	}
	return func(vk uint16) bool { return set[vk] }
}

func TestShortcutMatcherBasicWinVAndRepeat(t *testing.T) {
	for _, winKey := range []uint32{vkLWin, vkRWin} {
		var m shortcutMatcher
		live := keyQuery(uint16(winKey))
		if got := m.handleKey(wmKeyDown, winKey, 0, live); got != shortcutPass {
			t.Fatalf("win key down: got %v, want pass", got)
		}
		if got := m.handleKey(wmKeyDown, vkV, 0, live); got != shortcutSwallowAndTrigger {
			t.Fatalf("Win+V down: got %v, want swallow+trigger", got)
		}
		// Auto-repeat while held must swallow without firing again.
		if got := m.handleKey(wmKeyDown, vkV, 0, live); got != shortcutSwallow {
			t.Fatalf("Win+V repeat: got %v, want swallow", got)
		}
		if got := m.handleKey(wmKeyUp, vkV, 0, live); got != shortcutSwallow {
			t.Fatalf("Win+V up: got %v, want swallow", got)
		}
		if got := m.handleKey(wmKeyUp, winKey, 0, keyQuery()); got != shortcutPass {
			t.Fatalf("win key up: got %v, want pass", got)
		}
		// Next plain V must pass through normally.
		if got := m.handleKey(wmKeyDown, vkV, 0, keyQuery()); got != shortcutPass {
			t.Fatalf("plain v after Win+V: got %v, want pass", got)
		}
	}
}

func TestShortcutMatcherIgnoresOtherModifiers(t *testing.T) {
	for _, extraMod := range []uint16{vkShift, vkControl, vkMenu} {
		var m shortcutMatcher
		m.handleKey(wmKeyDown, vkLWin, 0, keyQuery(vkLWin, extraMod))
		if got := m.handleKey(wmKeyDown, vkV, 0, keyQuery(vkLWin, extraMod)); got != shortcutPass {
			t.Fatalf("Win+mod(%#x)+V: got %v, want pass", extraMod, got)
		}
		if got := m.handleKey(wmKeyUp, vkV, 0, keyQuery(vkLWin, extraMod)); got != shortcutPass {
			t.Fatalf("Win+mod(%#x)+V up: got %v, want pass", extraMod, got)
		}
	}
}

func TestShortcutMatcherBothWinKeys(t *testing.T) {
	var m shortcutMatcher
	m.handleKey(wmKeyDown, vkLWin, 0, keyQuery(vkLWin))
	m.handleKey(wmKeyDown, vkRWin, 0, keyQuery(vkLWin, vkRWin))
	// Releasing LWin while RWin stays held must keep Win active.
	m.handleKey(wmKeyUp, vkLWin, 0, keyQuery(vkRWin))
	if got := m.handleKey(wmKeyDown, vkV, 0, keyQuery(vkRWin)); got != shortcutSwallowAndTrigger {
		t.Fatalf("RWin+V after releasing LWin: got %v, want swallow+trigger", got)
	}
	m.handleKey(wmKeyUp, vkV, 0, keyQuery(vkRWin))
	m.handleKey(wmKeyUp, vkRWin, 0, keyQuery())
	if got := m.handleKey(wmKeyDown, vkV, 0, keyQuery()); got != shortcutPass {
		t.Fatalf("plain v after releasing both Win keys: got %v, want pass", got)
	}
}

func TestShortcutMatcherHealsStuckWinAndVState(t *testing.T) {
	var m shortcutMatcher
	// Simulate Win down followed by dropped key-ups across Win+L / elevated window.
	m.handleKey(wmKeyDown, vkLWin, 0, keyQuery(vkLWin))
	if got := m.handleKey(wmKeyDown, vkV, 0, keyQuery(vkLWin)); got != shortcutSwallowAndTrigger {
		t.Fatalf("first Win+V: got %v, want swallow+trigger", got)
	}
	// Neither V up nor LWin up arrives; user returns and types plain 'v'.
	if got := m.handleKey(wmKeyDown, vkV, 0, keyQuery()); got != shortcutPass {
		t.Fatalf("plain v after lost Win+V key-ups: got %v, want pass", got)
	}
	if got := m.handleKey(wmKeyUp, vkV, 0, keyQuery()); got != shortcutPass {
		t.Fatalf("plain v up after self-heal: got %v, want pass", got)
	}
}

func TestShortcutMatcherIgnoresOwnMaskTag(t *testing.T) {
	var m shortcutMatcher
	m.handleKey(wmKeyDown, vkLWin, 0, keyQuery(vkLWin))
	if got := m.handleKey(wmKeyDown, vkMenuMask, menuMaskTag, keyQuery(vkLWin)); got != shortcutPass {
		t.Fatalf("own mask down: got %v, want pass", got)
	}
	if got := m.handleKey(wmKeyUp, vkMenuMask, menuMaskTag, keyQuery(vkLWin)); got != shortcutPass {
		t.Fatalf("own mask up: got %v, want pass", got)
	}
	if got := m.handleKey(wmKeyDown, vkV, 0, keyQuery(vkLWin)); got != shortcutSwallowAndTrigger {
		t.Fatalf("Win+V after mask event: got %v, want swallow+trigger", got)
	}
}

func TestShortcutMatcherSecondGrabFailsCleanly(t *testing.T) {
	// Ensure global slot rejects a second concurrent session without clobbering.
	first := &shortcutSession{}
	if !activeShortcutSession.CompareAndSwap(nil, first) {
		t.Fatal("expected empty activeShortcutSession")
	}
	defer activeShortcutSession.CompareAndSwap(first, nil)

	g := NewReservedShortcutGrabber()
	if g.Grab(clip.WinVShortcut, func() {}) {
		t.Fatal("expected Grab to fail while another session owns the process hook")
	}
	if got := activeShortcutSession.Load(); got != first {
		t.Fatal("expected failed Grab to leave existing session untouched")
	}
}
