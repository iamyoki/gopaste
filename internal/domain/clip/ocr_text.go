package clip

import (
	"strings"
	"unicode"
)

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
