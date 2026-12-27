package clip

import (
	"bytes"
	"path/filepath"
	"strings"
)

func sniffImageExtension(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}):
		return ".png"
	case bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}):
		return ".jpg"
	case bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a")):
		return ".gif"
	case len(data) >= 12 && bytes.Equal(data[0:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return ".webp"
	default:
		return ""
	}
}

// SniffImageExtension returns the file extension corresponding to common
// encoded image magic bytes, defaulting to ".png".
func SniffImageExtension(data []byte) string {
	if ext := sniffImageExtension(data); ext != "" {
		return ext
	}
	return ".png"
}

// ImageExtension returns the file extension for an image by sniffing magic
// bytes first, falling back to fallbackPath's lowercased extension for
// non-sniffed image formats (.bmp, .svg, .heic, .heif, .avif, .tiff, .tif,
// .ico), and defaulting to ".png".
func ImageExtension(data []byte, fallbackPath string) string {
	if ext := sniffImageExtension(data); ext != "" {
		return ext
	}
	switch ext := strings.ToLower(filepath.Ext(strings.TrimSpace(fallbackPath))); ext {
	case ".bmp", ".svg", ".heic", ".heif", ".avif", ".tiff", ".tif", ".ico":
		return ext
	default:
		return ".png"
	}
}
