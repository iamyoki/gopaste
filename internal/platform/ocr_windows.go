//go:build windows

package platform

import (
	"context"

	"gopaste/internal/domain/clip"
)

type windowsOCR struct{}

// NewOCR returns the Windows OCR adapter (planned: WinRT Windows.Media.Ocr.OcrEngine).
func NewOCR() clip.OCR { return windowsOCR{} }

func (windowsOCR) Recognize(_ context.Context, _ []byte) (string, error) {
	return "", clip.ErrNotConfigured
}
