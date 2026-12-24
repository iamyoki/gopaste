//go:build windows

package platform

import (
	"context"

	"gopaste/internal/domain/clip"
)

type windowsPaster struct{}

// NewPaster returns the Windows Auto-Paste adapter (planned: SendInput Ctrl+V).
func NewPaster() clip.Paster { return windowsPaster{} }

func (windowsPaster) Paste(_ context.Context) error {
	return clip.ErrNotConfigured
}
