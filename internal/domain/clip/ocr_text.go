package clip

import (
	"math"
	"sort"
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

// NormalizeOCRBlocks cleans block text, clamps bounding boxes into [0, 1],
// and returns blocks sorted in visual reading order (top-to-bottom rows,
// left-to-right within each row). Empty, non-finite, or degenerate blocks are
// dropped.
func NormalizeOCRBlocks(blocks []OCRBlock) []OCRBlock {
	ordered, _ := OrderOCRBlocks(blocks)
	return ordered
}

// OrderOCRBlocks cleans, clamps, clusters into visual rows, and sorts blocks
// in reading order (top-to-bottom rows, left-to-right within each row). It
// returns the ordered blocks alongside each block's 0-based visual row index.
func OrderOCRBlocks(blocks []OCRBlock) ([]OCRBlock, []int) {
	if len(blocks) == 0 {
		return nil, nil
	}
	cleaned := make([]OCRBlock, 0, len(blocks))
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
		cleaned = append(cleaned, OCRBlock{
			Text:   text,
			X:      x1,
			Y:      y1,
			Width:  w,
			Height: h,
		})
	}
	if len(cleaned) == 0 {
		return nil, nil
	}

	// Sort by vertical center first, then Y, then X, for single-sweep row clustering.
	sort.SliceStable(cleaned, func(i, j int) bool {
		ci := cleaned[i].Y + cleaned[i].Height/2
		cj := cleaned[j].Y + cleaned[j].Height/2
		if ci != cj {
			return ci < cj
		}
		if cleaned[i].Y != cleaned[j].Y {
			return cleaned[i].Y < cleaned[j].Y
		}
		return cleaned[i].X < cleaned[j].X
	})

	type rowCluster struct {
		centerSum float64
		heightSum float64
		items     []OCRBlock
	}
	var clusters []rowCluster
	for _, b := range cleaned {
		cy := b.Y + b.Height/2
		if len(clusters) > 0 {
			last := &clusters[len(clusters)-1]
			n := float64(len(last.items))
			rowCy := last.centerSum / n
			rowH := last.heightSum / n
			if math.Abs(cy-rowCy) <= 0.5*math.Min(b.Height, rowH) {
				last.centerSum += cy
				last.heightSum += b.Height
				last.items = append(last.items, b)
				continue
			}
		}
		clusters = append(clusters, rowCluster{
			centerSum: cy,
			heightSum: b.Height,
			items:     []OCRBlock{b},
		})
	}

	ordered := make([]OCRBlock, 0, len(cleaned))
	rowIndices := make([]int, 0, len(cleaned))
	for ri, cl := range clusters {
		sort.SliceStable(cl.items, func(i, j int) bool {
			if cl.items[i].X != cl.items[j].X {
				return cl.items[i].X < cl.items[j].X
			}
			return cl.items[i].Y < cl.items[j].Y
		})
		for _, b := range cl.items {
			ordered = append(ordered, b)
			rowIndices = append(rowIndices, ri)
		}
	}
	return ordered, rowIndices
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
