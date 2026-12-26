//go:build !windows && !darwin

package platform

import (
	"context"

	"gopaste/internal/domain/clip"
)

type stubPaster struct{}

var _ clip.Paster = stubPaster{}

// NewPaster returns a no-op Auto-Paste adapter on unsupported platforms.
func NewPaster() clip.Paster { return stubPaster{} }

func (stubPaster) Paste(_ context.Context) error {
	return clip.ErrNotConfigured
}
