package clip

import (
	"math"
	"strings"
	"unicode"
)

// OCRBlock represents a recognized text fragment in normalized top-left
// image coordinates ([0, 1] on both axes).
type OCRBlock struct {
	Text   string  `json:"text"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// OCRResult carries both full recognized OCR Text and optional positioned
// blocks for Live Text overlay selection.
type OCRResult struct {
	Text   string
	Blocks []OCRBlock
}

// NormalizeOCRBlocks cleans block text and clamps bounding boxes into [0, 1].
// Empty, non-finite, or degenerate blocks are dropped.
func NormalizeOCRBlocks(blocks []OCRBlock) []OCRBlock {
	if len(blocks) == 0 {
		return nil
	}
	out := make([]OCRBlock, 0, len(blocks))
	for _, b := range blocks {
		text := NormalizeOCRText(b.Text)
		if text == "" {
			continue
		}
		if math.IsNaN(b.X) || math.IsInf(b.X, 0) ||
			math.IsNaN(b.Y) || math.IsInf(b.Y, 0) ||
			math.IsNaN(b.Width) || math.IsInf(b.Width, 0) ||
			math.IsNaN(b.Height) || math.IsInf(b.Height, 0) {
			continue
		}
		if b.Width <= 0 || b.Height <= 0 {
			continue
		}
		x1 := b.X
		y1 := b.Y
		x2 := b.X + b.Width
		y2 := b.Y + b.Height
		if x1 < 0 {
			x1 = 0
		}
		if y1 < 0 {
			y1 = 0
		}
		if x2 > 1 {
			x2 = 1
		}
		if y2 > 1 {
			y2 = 1
		}
		w := x2 - x1
		h := y2 - y1
		if w <= 0 || h <= 0 {
			continue
		}
		out = append(out, OCRBlock{
			Text:   text,
			X:      x1,
			Y:      y1,
			Width:  w,
			Height: h,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// NormalizeOCRText cleans OS-native OCR output by normalizing line endings,
// trimming trailing horizontal spaces per line, and removing spurious horizontal
// spaces between CJK characters (ideographs, kana, hangul, fullwidth forms) and
// adjacent to CJK/fullwidth punctuation while preserving intentional spaces
// between ASCII/Latin words and preserving newlines.
func NormalizeOCRText(raw string) string {
	if raw == "" {
		return ""
	}
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	lines := strings.Split(normalized, "\n")
	for i, line := range lines {
		lines[i] = normalizeOCRLine(line)
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func normalizeOCRLine(line string) string {
	trimmed := strings.TrimRightFunc(line, isHorizontalSpace)
	if trimmed == "" {
		return ""
	}
	runes := []rune(trimmed)
	var b strings.Builder
	b.Grow(len(trimmed))

	i := 0
	for i < len(runes) {
		r := runes[i]
		if !isHorizontalSpace(r) {
			b.WriteRune(r)
			i++
			continue
		}
		start := i
		for i < len(runes) && isHorizontalSpace(runes[i]) {
			i++
		}
		// Preserve leading indentation if any.
		if start == 0 {
			for j := start; j < i; j++ {
				b.WriteRune(runes[j])
			}
			continue
		}
		if i >= len(runes) {
			break
		}
		prev := runes[start-1]
		next := runes[i]
		if shouldDropSpace(prev, next) {
			continue
		}
		b.WriteRune(' ')
	}
	return b.String()
}

func isHorizontalSpace(r rune) bool {
	return r == ' ' || r == '\t'
}

func shouldDropSpace(prev, next rune) bool {
	if isCJKPunctOrFullwidthSymbol(prev) || isCJKPunctOrFullwidthSymbol(next) {
		return true
	}
	return isCJKOrFullwidth(prev) && isCJKOrFullwidth(next)
}

func isCJKOrFullwidth(r rune) bool {
	if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) {
		return true
	}
	return (r >= 0x3400 && r <= 0x4DBF) ||
		(r >= 0x4E00 && r <= 0x9FFF) ||
		(r >= 0xF900 && r <= 0xFAFF) ||
		(r >= 0xFF01 && r <= 0xFF60) ||
		(r >= 0xFFE0 && r <= 0xFFE6)
}

func isCJKPunctOrFullwidthSymbol(r rune) bool {
	if (r >= 0x3000 && r <= 0x303F) ||
		(r >= 0xFE10 && r <= 0xFE1F) ||
		(r >= 0xFE30 && r <= 0xFE4F) ||
		(r >= 0xFF01 && r <= 0xFF0F) ||
		(r >= 0xFF1A && r <= 0xFF20) ||
		(r >= 0xFF3B && r <= 0xFF40) ||
		(r >= 0xFF5B && r <= 0xFF65) {
		return true
	}
	return false
}
