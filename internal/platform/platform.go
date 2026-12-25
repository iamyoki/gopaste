// Package platform provides OS-specific adapters for GoPaste's core ports
// (native OCR and Auto-Paste input synthesis).
package platform

import "gopaste/internal/domain/clip"

// ErrAccessibilityDenied is returned on macOS when Accessibility permission
// has not been granted for synthesizing Auto-Paste keystrokes.
var ErrAccessibilityDenied = clip.ErrAccessibilityDenied
