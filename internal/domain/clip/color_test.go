package clip

import (
	"context"
	"testing"
	"time"
)

func TestParseCSSColorValidFormats(t *testing.T) {
	cases := []struct {
		raw  string
		want ColorValue
	}{
		// HEX 3/4/6/8 (case-insensitive, surrounding whitespace)
		{"#f00", ColorValue{255, 0, 0, 255}},
		{"  #0F8  ", ColorValue{0, 255, 136, 255}},
		{"#f008", ColorValue{255, 0, 0, 136}},
		{"#ff0000", ColorValue{255, 0, 0, 255}},
		{"#FF00AA", ColorValue{255, 0, 170, 255}},
		{"#ff000080", ColorValue{255, 0, 0, 128}},
		{"#00ff00ff", ColorValue{0, 255, 0, 255}},

		// rgb / rgba legacy comma syntax
		{"rgb(255, 0, 0)", ColorValue{255, 0, 0, 255}},
		{"RGB(0, 128, 255)", ColorValue{0, 128, 255, 255}},
		{"rgba(255, 0, 0, 0.5)", ColorValue{255, 0, 0, 128}},
		{"rgba(255, 0, 0, .5)", ColorValue{255, 0, 0, 128}},
		{"rgba(255, 0, 0, 50%)", ColorValue{255, 0, 0, 128}},
		{"rgb(100%, 0%, 50%)", ColorValue{255, 0, 128, 255}},
		{"rgba(255, 0, 0, 1)", ColorValue{255, 0, 0, 255}},
		{"rgba(255, 0, 0, 0)", ColorValue{255, 0, 0, 0}},

		// rgb / rgba modern space syntax
		{"rgb(255 0 0)", ColorValue{255, 0, 0, 255}},
		{"rgb(255 0 0 / 0.5)", ColorValue{255, 0, 0, 128}},
		{"rgb(255 0 0 / 50%)", ColorValue{255, 0, 0, 128}},
		{"rgba(100% 0% 0% / 0.25)", ColorValue{255, 0, 0, 64}},

		// hsl / hsla legacy comma syntax
		{"hsl(0, 100%, 50%)", ColorValue{255, 0, 0, 255}},
		{"hsl(120, 100%, 50%)", ColorValue{0, 255, 0, 255}},
		{"hsl(240, 100%, 50%)", ColorValue{0, 0, 255, 255}},
		{"hsl(360, 100%, 50%)", ColorValue{255, 0, 0, 255}},
		{"hsl(-120, 100%, 50%)", ColorValue{0, 0, 255, 255}},
		{"hsl(0deg, 100%, 50%)", ColorValue{255, 0, 0, 255}},
		{"hsl(0.5turn, 100%, 50%)", ColorValue{0, 255, 255, 255}},
		{"hsla(0, 100%, 50%, 0.5)", ColorValue{255, 0, 0, 128}},
		{"hsla(0, 0%, 100%, 50%)", ColorValue{255, 255, 255, 128}},

		// hsl / hsla modern space syntax
		{"hsl(0 100% 50%)", ColorValue{255, 0, 0, 255}},
		{"hsl(0 100% 50% / 0.5)", ColorValue{255, 0, 0, 128}},
		{"hsla(120 100% 50% / 100%)", ColorValue{0, 255, 0, 255}},
	}

	for _, tc := range cases {
		got, ok := ParseCSSColor(tc.raw)
		if !ok {
			t.Errorf("ParseCSSColor(%q) = false, want ok (%+v)", tc.raw, tc.want)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseCSSColor(%q) = %+v, want %+v", tc.raw, got, tc.want)
		}
	}
}

func TestParseCSSColorRejectsInvalidAndNamed(t *testing.T) {
	invalid := []string{
		"",
		"   ",
		"red",
		"blue",
		"transparent",
		"rebeccapurple",
		"#f0",
		"#f0000",
		"#f000000",
		"#ff0000000",
		"#ggg",
		"ff0000",
		"#ff0000\n#00ff00",
		"rgb(255, 0)",
		"rgb(256, 0, 0)",
		"rgb(-1, 0, 0)",
		"rgb(255, 0, 0, 1.5)",
		"rgb(255, 0, 0, -0.1)",
		"rgb(255 0 0 / )",
		"rgb(255, 0 0)",
		"rgb(101%, 0%, 0%)",
		"hsl(0, 100, 50%)",
		"hsl(0, 101%, 50%)",
		"hsl(0, 100%, -1%)",
		"hsl(0px, 100%, 50%)",
		"hsl(0, 100%, 50%) extra",
		"oklch(0.6 0.15 30)",
		"https://example.com/#ff0000",
	}

	for _, raw := range invalid {
		if got, ok := ParseCSSColor(raw); ok {
			t.Errorf("ParseCSSColor(%q) = (%+v, true), want false", raw, got)
		}
	}
}

func TestClassifyTextColorLinkText(t *testing.T) {
	cases := []struct {
		text string
		want Kind
	}{
		{"#ff0000", KindColor},
		{"  rgba(10, 20, 30, 0.5)  ", KindColor},
		{"hsl(210, 50%, 40%)", KindColor},
		{"red", KindText},
		{"#ff0000\n#00ff00", KindText},
		{"color: #ff0000", KindText},
		{"https://example.com/#ff0000", KindLink},
		{"hello world", KindText},
	}

	for _, tc := range cases {
		if got := ClassifyText(tc.text); got != tc.want {
			t.Errorf("ClassifyText(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}

func TestColorValueFormattersAndNormalizedKey(t *testing.T) {
	opaque := ColorValue{255, 0, 0, 255}
	if got := opaque.Hex(); got != "#ff0000" {
		t.Errorf("opaque.Hex() = %q, want #ff0000", got)
	}
	if got := opaque.RGB(); got != "rgb(255, 0, 0)" {
		t.Errorf("opaque.RGB() = %q, want rgb(255, 0, 0)", got)
	}
	if got := opaque.HSL(); got != "hsl(0, 100%, 50%)" {
		t.Errorf("opaque.HSL() = %q, want hsl(0, 100%%, 50%%)", got)
	}
	if opaque.HasAlpha() {
		t.Error("expected opaque.HasAlpha() = false")
	}

	alpha := ColorValue{255, 0, 0, 128}
	if got := alpha.Hex(); got != "#ff000080" {
		t.Errorf("alpha.Hex() = %q, want #ff000080", got)
	}
	if got := alpha.RGB(); got != "rgba(255, 0, 0, 0.5)" {
		t.Errorf("alpha.RGB() = %q, want rgba(255, 0, 0, 0.5)", got)
	}
	if got := alpha.HSL(); got != "hsla(0, 100%, 50%, 0.5)" {
		t.Errorf("alpha.HSL() = %q, want hsla(0, 100%%, 50%%, 0.5)", got)
	}
	if !alpha.HasAlpha() {
		t.Error("expected alpha.HasAlpha() = true")
	}

	gray := ColorValue{128, 128, 128, 255}
	if got := gray.HSL(); got != "hsl(0, 0%, 50%)" {
		t.Errorf("gray.HSL() = %q, want hsl(0, 0%%, 50%%)", got)
	}

	c1, _ := ParseCSSColor("#f00")
	c2, _ := ParseCSSColor("rgb(255, 0, 0)")
	c3, _ := ParseCSSColor("hsl(0, 100%, 50%)")
	if c1.NormalizedKey() != c2.NormalizedKey() || c2.NormalizedKey() != c3.NormalizedKey() {
		t.Fatalf("expected identical NormalizedKey across formats: %v %v %v", c1.NormalizedKey(), c2.NormalizedKey(), c3.NormalizedKey())
	}
}

func TestColorCaptureDeduplicatesAcrossFormatsAndPreservesPin(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	store := newFakeStore()
	cb := &fakeClipboard{}
	svc := NewService(ServiceOptions{
		Store:     store,
		Clipboard: cb,
		Now:       func() time.Time { return now },
	})

	first, stored, err := svc.Capture(ctx, CaptureInput{Text: "  #ff0000  ", Source: "Figma"})
	if err != nil || !stored {
		t.Fatalf("first capture: stored=%v err=%v", stored, err)
	}
	if first.Kind != KindColor || first.Text != "#ff0000" {
		t.Fatalf("first clip = %+v, want kind=color text=#ff0000", first)
	}
	if _, err := svc.TogglePin(ctx, first.ID); err != nil {
		t.Fatalf("TogglePin: %v", err)
	}

	// Capture a different color between the two to verify promotion to top.
	now = now.Add(time.Minute)
	other, _, _ := svc.Capture(ctx, CaptureInput{Text: "#00ff00"})

	// Re-copy the exact same red color in rgb() format.
	now = now.Add(time.Minute)
	second, stored, err := svc.Capture(ctx, CaptureInput{Text: "rgb(255, 0, 0)", Source: "VS Code"})
	if err != nil || !stored {
		t.Fatalf("second capture: stored=%v err=%v", stored, err)
	}
	if second.ID != first.ID {
		t.Fatalf("expected dedup to reuse ID %q, got %q", first.ID, second.ID)
	}
	if second.Text != "rgb(255, 0, 0)" {
		t.Fatalf("expected Text replaced with new format, got %q", second.Text)
	}
	if second.Source != "VS Code" {
		t.Fatalf("expected Source updated to VS Code, got %q", second.Source)
	}
	if !second.Pinned {
		t.Fatal("expected Pinned preserved across cross-format color dedup")
	}
	if !second.UpdatedAt.Equal(now) {
		t.Fatalf("expected UpdatedAt=%v, got %v", now, second.UpdatedAt)
	}

	items, err := svc.List(ctx, Filter{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 clips (deduped red + green), got %d: %+v", len(items), items)
	}
	if items[0].ID != first.ID || items[1].ID != other.ID {
		t.Fatalf("expected promoted red on top, got %+v", items)
	}

	// Re-copying with empty source preserves existing Source.
	now = now.Add(time.Minute)
	third, _, err := svc.Capture(ctx, CaptureInput{Text: "hsl(0, 100%, 50%)"})
	if err != nil {
		t.Fatalf("third capture: %v", err)
	}
	if third.Text != "hsl(0, 100%, 50%)" || third.Source != "VS Code" {
		t.Fatalf("expected text=hsl(0, 100%%, 50%%) source=VS Code, got %+v", third)
	}

	if _, err := svc.Select(ctx, third.ID, SelectCopyOnly); err != nil {
		t.Fatalf("Select: %v", err)
	}
	if cb.text != "hsl(0, 100%, 50%)" {
		t.Fatalf("Select wrote %q, want hsl(0, 100%%, 50%%)", cb.text)
	}
}
