//go:build !windows && !darwin

package platform

import (
	"context"

	"gopaste/internal/domain/clip"
)

type noopCaretLocator struct{}

var _ clip.CaretLocator = noopCaretLocator{}

// NewCaretLocator returns a no-op CaretLocator on platforms without native
// caret-position detection.
func NewCaretLocator() clip.CaretLocator {
	return noopCaretLocator{}
}

func (noopCaretLocator) CaretBounds(context.Context) (clip.CaretRect, bool) {
	return clip.CaretRect{}, false
}
