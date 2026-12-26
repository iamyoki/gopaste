//go:build !windows && !darwin

package platform

import (
	"context"

	"gopaste/internal/domain/clip"
)

type stubOCR struct{}

var _ clip.OCR = stubOCR{}

// NewOCR returns a no-op OCR adapter on unsupported platforms.
func NewOCR() clip.OCR { return stubOCR{} }

func (stubOCR) Recognize(_ context.Context, _ []byte) (string, error) {
	return "", clip.ErrNotConfigured
}
