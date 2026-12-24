//go:build windows

package platform

import (
	"context"
	"errors"
	"testing"
	"unsafe"
)

func TestBuildPasteInputsLayoutAndSequence(t *testing.T) {
	if got := unsafe.Sizeof(input{}); got != 40 {
		t.Fatalf("sizeof(input) = %d, want 40", got)
	}

	events := buildPasteInputs()
	if len(events) != 4 {
		t.Fatalf("len(events) = %d, want 4", len(events))
	}

	want := []struct {
		typ   uint32
		vk    uint16
		flags uint32
	}{
		{typ: 1, vk: 0x11, flags: 0},      // VK_CONTROL down
		{typ: 1, vk: 0x56, flags: 0},      // VK_V down
		{typ: 1, vk: 0x56, flags: 0x0002}, // VK_V up
		{typ: 1, vk: 0x11, flags: 0x0002}, // VK_CONTROL up
	}
	for i, w := range want {
		got := events[i]
		if got.typ != w.typ || got.ki.wVk != w.vk || got.ki.dwFlags != w.flags {
			t.Fatalf("event[%d] = {typ:%d vk:0x%x flags:0x%x}, want {typ:%d vk:0x%x flags:0x%x}",
				i, got.typ, got.ki.wVk, got.ki.dwFlags, w.typ, w.vk, w.flags)
		}
	}
}

func TestWindowsPasterRespectsCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := NewPaster().Paste(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Paste(canceled) = %v, want context.Canceled", err)
	}
}
