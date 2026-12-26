//go:build !windows && !darwin

package platform

import (
	"context"

	"gopaste/internal/domain/clip"
)

type noopAppIcon struct{}

var _ clip.AppIcon = noopAppIcon{}

// NewAppIcon returns a no-op app icon extractor on unsupported platforms.
func NewAppIcon() clip.AppIcon { return noopAppIcon{} }

func (noopAppIcon) ExtractIcon(context.Context, string) ([]byte, error) {
	return nil, clip.ErrNotConfigured
}
