//go:build darwin

package platform

import (
	"context"

	"gopaste/internal/domain/clip"
)

type darwinPaster struct{}

// NewPaster returns the macOS Auto-Paste adapter (planned: CGEvent Cmd+V).
func NewPaster() clip.Paster { return darwinPaster{} }

func (darwinPaster) Paste(_ context.Context) error {
	return clip.ErrNotConfigured
}
