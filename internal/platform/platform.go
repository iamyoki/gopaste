// Package platform provides OS-specific adapters for GoPaste's core ports
// (native OCR, Auto-Paste input synthesis, and platform hotkey defaults).
package platform

import (
	"errors"

	"github.com/nsgo-dev/nsgo/core"
)

// ErrAccessibilityDenied is returned on macOS when Accessibility permission
// has not been granted for synthesizing Auto-Paste keystrokes.
var ErrAccessibilityDenied = errors.New("platform: accessibility permission denied")

// DefaultHotKey returns GoPaste's default global hotkey for the given OS.
func DefaultHotKey(os core.OS) string {
	if os == core.OSMacOS {
		return "ctrl+v"
	}
	return "alt+v"
}
