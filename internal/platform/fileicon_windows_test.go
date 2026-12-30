//go:build windows

package platform

import (
	"bytes"
	"context"
	"image/png"
	"testing"
)

func TestWindowsFileIconExtractsValidPNGs(t *testing.T) {
	extractor := NewFileIcon()
	for _, ext := range []string{".jpg", ".mp4", ".txt", ""} {
		data, err := extractor.ExtractFileIcon(context.Background(), ext)
		if err != nil {
			t.Fatalf("ExtractFileIcon(%q): %v", ext, err)
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("ExtractFileIcon(%q) invalid PNG: %v", ext, err)
		}
		if cfg.Width <= 0 || cfg.Height <= 0 {
			t.Fatalf("ExtractFileIcon(%q) empty dimensions: %dx%d", ext, cfg.Width, cfg.Height)
		}
	}
}
