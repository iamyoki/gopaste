//go:build windows

package platform

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

func TestWindowsOCREmptyAndCanceled(t *testing.T) {
	ocr := NewOCR()

	if _, err := ocr.Recognize(context.Background(), nil); err == nil {
		t.Fatal("Recognize(nil) = nil error, want error")
	}
	if _, err := ocr.Recognize(context.Background(), []byte{}); err == nil {
		t.Fatal("Recognize(empty) = nil error, want error")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ocr.Recognize(ctx, []byte("not-an-image")); !errors.Is(err, context.Canceled) {
		t.Fatalf("Recognize(canceled) = %v, want context.Canceled", err)
	}
}

func TestWindowsOCRInvalidImageBytes(t *testing.T) {
	ocr := NewOCR()
	if _, err := ocr.Recognize(context.Background(), []byte("definitely not a png")); err == nil {
		t.Fatal("Recognize(invalid bytes) = nil error, want error")
	}
}

// makeTextPNG renders high-contrast ASCII text ("OCR 123") onto a white PNG
// using a tiny 5x7 bitmap font so the test needs no external font dependencies.
func makeTextPNG(t *testing.T, word string) []byte {
	t.Helper()
	glyphs := map[rune][7]string{
		'G': {
			" 111 ",
			"1   1",
			"1    ",
			"1 111",
			"1   1",
			"1   1",
			" 111 ",
		},
		'O': {
			" 111 ",
			"1   1",
			"1   1",
			"1   1",
			"1   1",
			"1   1",
			" 111 ",
		},
		'P': {
			"1111 ",
			"1   1",
			"1   1",
			"1111 ",
			"1    ",
			"1    ",
			"1    ",
		},
		'A': {
			" 111 ",
			"1   1",
			"1   1",
			"11111",
			"1   1",
			"1   1",
			"1   1",
		},
		'S': {
			" 1111",
			"1    ",
			"1    ",
			" 111 ",
			"    1",
			"    1",
			"1111 ",
		},
		'T': {
			"11111",
			"  1  ",
			"  1  ",
			"  1  ",
			"  1  ",
			"  1  ",
			"  1  ",
		},
		'E': {
			"11111",
			"1    ",
			"1    ",
			"1111 ",
			"1    ",
			"1    ",
			"11111",
		},
	}

	const (
		scale  = 12
		margin = 48
		charW  = 5
		charH  = 7
		gap    = 1
	)
	width := margin*2 + (len(word)*(charW+gap)-gap)*scale
	height := margin*2 + charH*scale
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	white := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	black := color.RGBA{R: 0, G: 0, B: 0, A: 255}
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.SetRGBA(x, y, white)
		}
	}
	for i, ch := range word {
		g, ok := glyphs[ch]
		if !ok {
			continue
		}
		ox := margin + i*(charW+gap)*scale
		for ry, row := range g {
			for rx := 0; rx < len(row); rx++ {
				if row[rx] != '1' {
					continue
				}
				for sy := 0; sy < scale; sy++ {
					for sx := 0; sx < scale; sx++ {
						img.SetRGBA(ox+rx*scale+sx, margin+ry*scale+sy, black)
					}
				}
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestWindowsOCRLiveSmoke(t *testing.T) {
	pngBytes := makeTextPNG(t, "TEST")
	text, err := NewOCR().Recognize(context.Background(), pngBytes)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "language pack") {
			t.Skipf("Windows OCR language pack unavailable: %v", err)
		}
		t.Fatalf("Recognize(TEST png) error: %v", err)
	}
	got := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(text), " ", ""))
	if !strings.Contains(got, "TEST") {
		t.Fatalf("Recognize(TEST png) = %q, want %q", text, "TEST")
	}
	t.Logf("WinRT OCR recognized: %q", text)
}

func TestPreprocessForWinRTOCR(t *testing.T) {
	t.Run("invalid bytes pass through unchanged", func(t *testing.T) {
		raw := []byte("not-an-image")
		got := preprocessForWinRTOCR(raw)
		if !bytes.Equal(got, raw) {
			t.Fatalf("expected invalid bytes unchanged")
		}
	})

	t.Run("dark small PNG is inverted and upscaled 2x", func(t *testing.T) {
		src := image.NewRGBA(image.Rect(0, 0, 10, 8))
		for y := 0; y < 8; y++ {
			for x := 0; x < 10; x++ {
				src.SetRGBA(x, y, color.RGBA{R: 20, G: 20, B: 20, A: 255})
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, src); err != nil {
			t.Fatalf("encode: %v", err)
		}
		out := preprocessForWinRTOCR(buf.Bytes())
		decoded, err := png.Decode(bytes.NewReader(out))
		if err != nil {
			t.Fatalf("decode preprocessed PNG: %v", err)
		}
		if decoded.Bounds().Dx() != 20 || decoded.Bounds().Dy() != 16 {
			t.Fatalf("size = %dx%d, want 20x16", decoded.Bounds().Dx(), decoded.Bounds().Dy())
		}
		r, g, b, _ := decoded.At(0, 0).RGBA()
		if r>>8 != 235 || g>>8 != 235 || b>>8 != 235 {
			t.Fatalf("pixel RGB = (%d,%d,%d), want (235,235,235)", r>>8, g>>8, b>>8)
		}
	})
}
