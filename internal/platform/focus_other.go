//go:build !windows && !darwin

package platform

import "gopaste/internal/domain/clip"

type stubFocusRestorer struct{}

var _ clip.FocusRestorer = stubFocusRestorer{}

// NewFocusRestorer returns a no-op focus restorer on unsupported platforms.
// Restore always returns false so Always-on-Top Auto-Paste safely degrades to copy-only.
func NewFocusRestorer() clip.FocusRestorer { return stubFocusRestorer{} }

func (stubFocusRestorer) Capture() {}

func (stubFocusRestorer) Restore() bool { return false }
