package clip

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// ColorValue represents a normalized 8-bit sRGBA color value.
type ColorValue struct {
	R, G, B, A uint8
}

// HasAlpha reports whether the color has non-opaque transparency.
func (c ColorValue) HasAlpha() bool {
	return c.A < 255
}

// NormalizedKey returns the canonical 4-byte RGBA key used for deterministic deduplication.
func (c ColorValue) NormalizedKey() [4]byte {
	return [4]byte{c.R, c.G, c.B, c.A}
}

// Hex formats the color as lowercase #rrggbb (opaque) or #rrggbbaa (with alpha).
func (c ColorValue) Hex() string {
	if c.A < 255 {
		return fmt.Sprintf("#%02x%02x%02x%02x", c.R, c.G, c.B, c.A)
	}
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}

// RGB formats the color as rgb(r, g, b) or rgba(r, g, b, a).
func (c ColorValue) RGB() string {
	if c.A < 255 {
		return fmt.Sprintf("rgba(%d, %d, %d, %s)", c.R, c.G, c.B, formatAlpha(c.A))
	}
	return fmt.Sprintf("rgb(%d, %d, %d)", c.R, c.G, c.B)
}

// HSL formats the color as hsl(h, s%, l%) or hsla(h, s%, l%, a).
func (c ColorValue) HSL() string {
	h, s, l := rgbToHSL(c.R, c.G, c.B)
	if c.A < 255 {
		return fmt.Sprintf("hsla(%d, %d%%, %d%%, %s)", h, s, l, formatAlpha(c.A))
	}
	return fmt.Sprintf("hsl(%d, %d%%, %d%%)", h, s, l)
}

func formatAlpha(a uint8) string {
	v := math.Round(float64(a)/255.0*100) / 100
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// ParseCSSColor parses a strict single-line CSS color value supporting:
//   - #RGB, #RGBA, #RRGGBB, #RRGGBBAA (case-insensitive)
//   - rgb(r, g, b) / rgba(r, g, b, a) (legacy comma and modern space/"/" syntax)
//   - hsl(h, s%, l%) / hsla(h, s%, l%, a) (legacy comma and modern space/"/" syntax)
//
// Surrounding whitespace is ignored. Multiline strings and named CSS color words
// (such as "red" or "blue") are rejected.
func ParseCSSColor(raw string) (ColorValue, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsAny(s, "\r\n") {
		return ColorValue{}, false
	}
	if s[0] == '#' {
		return parseHexColor(s[1:])
	}
	open := strings.IndexByte(s, '(')
	if open <= 0 || s[len(s)-1] != ')' {
		return ColorValue{}, false
	}
	fn := strings.ToLower(s[:open])
	body := strings.TrimSpace(s[open+1 : len(s)-1])
	switch fn {
	case "rgb", "rgba":
		return parseRGBFunc(body)
	case "hsl", "hsla":
		return parseHSLFunc(body)
	default:
		return ColorValue{}, false
	}
}

func parseHexColor(hexPart string) (ColorValue, bool) {
	switch len(hexPart) {
	case 3:
		r, ok1 := hexNibble(hexPart[0])
		g, ok2 := hexNibble(hexPart[1])
		b, ok3 := hexNibble(hexPart[2])
		if !ok1 || !ok2 || !ok3 {
			return ColorValue{}, false
		}
		return ColorValue{R: r * 17, G: g * 17, B: b * 17, A: 255}, true
	case 4:
		r, ok1 := hexNibble(hexPart[0])
		g, ok2 := hexNibble(hexPart[1])
		b, ok3 := hexNibble(hexPart[2])
		a, ok4 := hexNibble(hexPart[3])
		if !ok1 || !ok2 || !ok3 || !ok4 {
			return ColorValue{}, false
		}
		return ColorValue{R: r * 17, G: g * 17, B: b * 17, A: a * 17}, true
	case 6:
		r, ok1 := hexByte(hexPart[0], hexPart[1])
		g, ok2 := hexByte(hexPart[2], hexPart[3])
		b, ok3 := hexByte(hexPart[4], hexPart[5])
		if !ok1 || !ok2 || !ok3 {
			return ColorValue{}, false
		}
		return ColorValue{R: r, G: g, B: b, A: 255}, true
	case 8:
		r, ok1 := hexByte(hexPart[0], hexPart[1])
		g, ok2 := hexByte(hexPart[2], hexPart[3])
		b, ok3 := hexByte(hexPart[4], hexPart[5])
		a, ok4 := hexByte(hexPart[6], hexPart[7])
		if !ok1 || !ok2 || !ok3 || !ok4 {
			return ColorValue{}, false
		}
		return ColorValue{R: r, G: g, B: b, A: a}, true
	default:
		return ColorValue{}, false
	}
}

func hexNibble(ch byte) (uint8, bool) {
	switch {
	case ch >= '0' && ch <= '9':
		return ch - '0', true
	case ch >= 'a' && ch <= 'f':
		return ch - 'a' + 10, true
	case ch >= 'A' && ch <= 'F':
		return ch - 'A' + 10, true
	default:
		return 0, false
	}
}

func hexByte(hi, lo byte) (uint8, bool) {
	h, ok1 := hexNibble(hi)
	l, ok2 := hexNibble(lo)
	if !ok1 || !ok2 {
		return 0, false
	}
	return (h << 4) | l, true
}

func splitColorArgs(body string) (args []string, alphaStr string, ok bool) {
	if body == "" {
		return nil, "", false
	}
	if strings.Contains(body, ",") {
		if strings.Contains(body, "/") {
			return nil, "", false
		}
		parts := strings.Split(body, ",")
		if len(parts) != 3 && len(parts) != 4 {
			return nil, "", false
		}
		args = make([]string, 3)
		for i := 0; i < 3; i++ {
			p := strings.TrimSpace(parts[i])
			if p == "" || strings.ContainsAny(p, " \t") {
				return nil, "", false
			}
			args[i] = p
		}
		if len(parts) == 4 {
			alphaStr = strings.TrimSpace(parts[3])
			if alphaStr == "" || strings.ContainsAny(alphaStr, " \t") {
				return nil, "", false
			}
		}
		return args, alphaStr, true
	}

	// Modern space-separated syntax: "c1 c2 c3" or "c1 c2 c3 / a".
	mainPart := body
	if slash := strings.IndexByte(body, '/'); slash >= 0 {
		if strings.IndexByte(body[slash+1:], '/') >= 0 {
			return nil, "", false
		}
		mainPart = body[:slash]
		alphaStr = strings.TrimSpace(body[slash+1:])
		if alphaStr == "" || strings.ContainsAny(alphaStr, " \t") {
			return nil, "", false
		}
	}
	fields := strings.Fields(mainPart)
	if len(fields) != 3 {
		return nil, "", false
	}
	return fields, alphaStr, true
}

func parseRGBFunc(body string) (ColorValue, bool) {
	args, alphaStr, ok := splitColorArgs(body)
	if !ok {
		return ColorValue{}, false
	}
	r, ok := parseRGBChannel(args[0])
	if !ok {
		return ColorValue{}, false
	}
	g, ok := parseRGBChannel(args[1])
	if !ok {
		return ColorValue{}, false
	}
	b, ok := parseRGBChannel(args[2])
	if !ok {
		return ColorValue{}, false
	}
	a := uint8(255)
	if alphaStr != "" {
		a, ok = parseAlpha(alphaStr)
		if !ok {
			return ColorValue{}, false
		}
	}
	return ColorValue{R: r, G: g, B: b, A: a}, true
}

func parseHSLFunc(body string) (ColorValue, bool) {
	args, alphaStr, ok := splitColorArgs(body)
	if !ok {
		return ColorValue{}, false
	}
	h, ok := parseHue(args[0])
	if !ok {
		return ColorValue{}, false
	}
	s, ok := parsePercent(args[1])
	if !ok {
		return ColorValue{}, false
	}
	l, ok := parsePercent(args[2])
	if !ok {
		return ColorValue{}, false
	}
	a := uint8(255)
	if alphaStr != "" {
		a, ok = parseAlpha(alphaStr)
		if !ok {
			return ColorValue{}, false
		}
	}
	r, g, b := hslToRGB(h, s, l)
	return ColorValue{R: r, G: g, B: b, A: a}, true
}

func parseStrictFloat(s string) (float64, bool) {
	if s == "" || strings.ContainsAny(s, " \t_") {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func parseRGBChannel(s string) (uint8, bool) {
	if strings.HasSuffix(s, "%") {
		p, ok := parsePercent(s)
		if !ok {
			return 0, false
		}
		return uint8(math.Round(p * 255)), true
	}
	v, ok := parseStrictFloat(s)
	if !ok || v < 0 || v > 255 {
		return 0, false
	}
	return uint8(math.Round(v)), true
}

func parsePercent(s string) (float64, bool) {
	if !strings.HasSuffix(s, "%") {
		return 0, false
	}
	v, ok := parseStrictFloat(s[:len(s)-1])
	if !ok || v < 0 || v > 100 {
		return 0, false
	}
	return v / 100.0, true
}

func parseAlpha(s string) (uint8, bool) {
	if strings.HasSuffix(s, "%") {
		p, ok := parsePercent(s)
		if !ok {
			return 0, false
		}
		return uint8(math.Round(p * 255)), true
	}
	v, ok := parseStrictFloat(s)
	if !ok || v < 0 || v > 1 {
		return 0, false
	}
	return uint8(math.Round(v * 255)), true
}

func parseHue(s string) (float64, bool) {
	lower := strings.ToLower(s)
	var mult float64 = 1
	numStr := lower
	switch {
	case strings.HasSuffix(lower, "deg"):
		numStr = lower[:len(lower)-3]
	case strings.HasSuffix(lower, "turn"):
		numStr = lower[:len(lower)-4]
		mult = 360
	case strings.HasSuffix(lower, "grad"):
		numStr = lower[:len(lower)-4]
		mult = 0.9
	case strings.HasSuffix(lower, "rad"):
		numStr = lower[:len(lower)-3]
		mult = 180.0 / math.Pi
	}
	v, ok := parseStrictFloat(numStr)
	if !ok {
		return 0, false
	}
	deg := math.Mod(v*mult, 360)
	if deg < 0 {
		deg += 360
	}
	return deg, true
}

func hslToRGB(h, s, l float64) (uint8, uint8, uint8) {
	if s == 0 {
		v := uint8(math.Round(l * 255))
		return v, v, v
	}
	c := (1 - math.Abs(2*l-1)) * s
	hp := h / 60.0
	x := c * (1 - math.Abs(math.Mod(hp, 2)-1))
	var r1, g1, b1 float64
	switch {
	case hp < 1:
		r1, g1, b1 = c, x, 0
	case hp < 2:
		r1, g1, b1 = x, c, 0
	case hp < 3:
		r1, g1, b1 = 0, c, x
	case hp < 4:
		r1, g1, b1 = 0, x, c
	case hp < 5:
		r1, g1, b1 = x, 0, c
	default:
		r1, g1, b1 = c, 0, x
	}
	m := l - c/2
	return uint8(math.Round((r1 + m) * 255)),
		uint8(math.Round((g1 + m) * 255)),
		uint8(math.Round((b1 + m) * 255))
}

func rgbToHSL(r, g, b uint8) (h, s, l int) {
	rf := float64(r) / 255.0
	gf := float64(g) / 255.0
	bf := float64(b) / 255.0

	maxV := math.Max(rf, math.Max(gf, bf))
	minV := math.Min(rf, math.Min(gf, bf))
	delta := maxV - minV

	lf := (maxV + minV) / 2.0
	var hf, sf float64
	if delta != 0 {
		sf = delta / (1 - math.Abs(2*lf-1))
		switch maxV {
		case rf:
			hf = 60 * math.Mod((gf-bf)/delta, 6)
		case gf:
			hf = 60 * (((bf - rf) / delta) + 2)
		case bf:
			hf = 60 * (((rf - gf) / delta) + 4)
		}
		if hf < 0 {
			hf += 360
		}
	}

	h = int(math.Round(hf)) % 360
	s = int(math.Round(sf * 100))
	l = int(math.Round(lf * 100))
	return h, s, l
}
