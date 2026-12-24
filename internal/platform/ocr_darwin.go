//go:build darwin

package platform

import (
	"context"

	"gopaste/internal/domain/clip"
)

type darwinOCR struct{}

// NewOCR returns the macOS OCR adapter (planned: Apple Vision VNRecognizeTextRequest via purego).
func NewOCR() clip.OCR { return darwinOCR{} }

func (darwinOCR) Recognize(_ context.Context, _ []byte) (string, error) {
	return "", clip.ErrNotConfigured
}
