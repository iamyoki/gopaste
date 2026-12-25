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

	"gopaste/internal/domain/clip"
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
	ocr := NewOCR()
	socr, ok := ocr.(clip.StructuredOCR)
	if !ok {
		t.Fatal("expected Windows OCR adapter to implement clip.StructuredOCR")
	}
	res, err := socr.RecognizeStructured(context.Background(), pngBytes)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "language pack") {
			t.Skipf("Windows OCR language pack unavailable: %v", err)
		}
		t.Fatalf("RecognizeStructured(TEST png) error: %v", err)
	}
	got := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(res.Text), " ", ""))
	if !strings.Contains(got, "TEST") {
		t.Fatalf("RecognizeStructured(TEST png) = %q, want %q", res.Text, "TEST")
	}
	if len(res.Blocks) == 0 {
		t.Fatalf("expected non-empty OCRBlocks for %q", res.Text)
	}
	for i, b := range res.Blocks {
		if b.X < 0 || b.Y < 0 || b.Width <= 0 || b.Height <= 0 || b.X+b.Width > 1.001 || b.Y+b.Height > 1.001 {
			t.Fatalf("block[%d] out of normalized [0,1] bounds: %+v", i, b)
		}
	}
	t.Logf("WinRT OCR recognized: %q (%d blocks: %+v)", res.Text, len(res.Blocks), res.Blocks)
}

func TestGroupOCRLineWords(t *testing.T) {
	words := []ocrWordBox{
		{Text: "你", X: 10, Y: 20, Width: 10, Height: 12},
		{Text: "好", X: 22, Y: 20, Width: 10, Height: 12},
		{Text: "Right", X: 100, Y: 20, Width: 40, Height: 12},
		{Text: "Col", X: 145, Y: 20, Width: 25, Height: 12},
	}
	got := groupOCRLineWords(words, 200, 100)
	if len(got) != 2 {
		t.Fatalf("len(groupOCRLineWords) = %d, want 2 (%+v)", len(got), got)
	}
	if got[0].Text != "你好" {
		t.Fatalf("block[0].Text = %q, want 你好", got[0].Text)
	}
	if got[0].X != 0.05 || got[0].Y != 0.2 || got[0].Width < 0.109 || got[0].Width > 0.111 {
		t.Fatalf("block[0] bounds = %+v, want X=0.05 Y=0.2 Width≈0.11", got[0])
	}
	if got[1].Text != "Right Col" {
		t.Fatalf("block[1].Text = %q, want Right Col", got[1].Text)
	}
	if got[1].X != 0.5 || got[1].Width < 0.349 || got[1].Width > 0.351 {
		t.Fatalf("block[1] bounds = %+v, want X=0.5 Width≈0.35", got[1])
	}
}

func TestPreprocessForWinRTOCR(t *testing.T) {
	t.Run("invalid bytes pass through unchanged", func(t *testing.T) {
		raw := []byte("not-an-image")
		got, w, h := preprocessForWinRTOCR(raw)
		if !bytes.Equal(got, raw) || w != 0 || h != 0 {
			t.Fatalf("expected invalid bytes unchanged with 0x0, got %dx%d", w, h)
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
		out, w, h := preprocessForWinRTOCR(buf.Bytes())
		if w != 20 || h != 16 {
			t.Fatalf("returned size = %dx%d, want 20x16", w, h)
		}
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
