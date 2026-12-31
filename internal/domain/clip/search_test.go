package clip

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func assertClipOrder(t *testing.T, got []Clip, wantIDs ...string) {
	t.Helper()
	if len(got) != len(wantIDs) {
		gotIDs := make([]string, len(got))
		for i, c := range got {
			gotIDs[i] = c.ID
		}
		t.Fatalf("got %d clips %v, want %v", len(got), gotIDs, wantIDs)
	}
	for i, want := range wantIDs {
		if got[i].ID != want {
			gotIDs := make([]string, len(got))
			for j, c := range got {
				gotIDs[j] = c.ID
			}
			t.Fatalf("got order %v, want %v (mismatch at index %d)", gotIDs, wantIDs, i)
		}
	}
}

func TestFuzzyMatcherEmptyQuerySortsPinnedThenUpdatedDescThenID(t *testing.T) {
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	clips := []Clip{
		{ID: "b-old", Kind: KindText, Text: "older", UpdatedAt: base},
		{ID: "c-tie", Kind: KindText, Text: "tie c", UpdatedAt: base.Add(time.Minute)},
		{ID: "a-tie", Kind: KindText, Text: "tie a", UpdatedAt: base.Add(time.Minute)},
		{ID: "p-old", Kind: KindText, Text: "pinned old", Pinned: true, UpdatedAt: base.Add(-time.Hour)},
		{ID: "p-new", Kind: KindText, Text: "pinned new", Pinned: true, UpdatedAt: base},
	}

	got := DefaultMatcher.FilterAndSort(clips, "   ")
	assertClipOrder(t, got, "p-new", "p-old", "a-tie", "c-tie", "b-old")

	// Verify caller slice was not mutated.
	if clips[0].ID != "b-old" {
		t.Fatalf("expected input slice to remain unmutated, got clips[0].ID=%q", clips[0].ID)
	}
}

func TestFuzzyMatcherMatchesCamelCaseAbbreviation(t *testing.T) {
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	clips := []Clip{
		{ID: "noise", Kind: KindText, Text: "something unrelated here", UpdatedAt: base.Add(2 * time.Minute)},
		{ID: "loose", Kind: KindText, Text: "a sample body string in a long paragraph", UpdatedAt: base.Add(time.Minute)},
		{ID: "camel", Kind: KindText, Text: "SidebarShell", UpdatedAt: base},
	}

	got := DefaultMatcher.FilterAndSort(clips, "sbs")
	assertClipOrder(t, got, "camel", "loose")
}

func TestFuzzyMatcherRanksPinnedExactPrefixSubstringBeforeLooseFuzzy(t *testing.T) {
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	clips := []Clip{
		{ID: "loose", Kind: KindText, Text: "f_o_o_b_a_r_extra", UpdatedAt: base.Add(10 * time.Minute)},
		{ID: "sub-old", Kind: KindText, Text: "contains foo inside", UpdatedAt: base.Add(1 * time.Minute)},
		{ID: "sub-new", Kind: KindText, Text: "contains foo inside", UpdatedAt: base.Add(2 * time.Minute)},
		{ID: "prefix", Kind: KindText, Text: "foobar service", UpdatedAt: base},
		{ID: "exact", Kind: KindText, Text: "FOO", UpdatedAt: base.Add(-time.Minute)},
		{ID: "pinned-fuzzy", Kind: KindText, Text: "f_x_o_y_o", Pinned: true, UpdatedAt: base.Add(-time.Hour)},
		{ID: "pinned-exact", Kind: KindText, Text: "foo", Pinned: true, UpdatedAt: base.Add(-2 * time.Hour)},
	}

	got := DefaultMatcher.FilterAndSort(clips, "foo")
	assertClipOrder(t, got, "pinned-exact", "pinned-fuzzy", "exact", "prefix", "sub-new", "sub-old", "loose")
}

func TestFuzzyMatcherCJKSubstringAndMultiField(t *testing.T) {
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	clips := []Clip{
		{ID: "c-zh-hit", Kind: KindText, Text: "GoPaste 架构笔记 Architecture", UpdatedAt: base},
		{ID: "c-zh-scattered", Kind: KindText, Text: "架空世界里构建一个巨大的笔录记载", UpdatedAt: base.Add(time.Minute)},
		{ID: "c-url", Kind: KindLink, URL: "https://nsgo.dev/SidebarShell", UpdatedAt: base.Add(2 * time.Minute)},
		{ID: "c-file", Kind: KindFile, FileName: "report-2026.pdf", UpdatedAt: base.Add(3 * time.Minute)},
		{ID: "c-src", Kind: KindText, Text: "snippet", Source: "Snipaste", UpdatedAt: base.Add(4 * time.Minute)},
		{ID: "c-ocr", Kind: KindImage, FileName: "shot.png", OCRText: "实付金额 298 元", UpdatedAt: base.Add(5 * time.Minute)},
	}

	assertClipOrder(t, DefaultMatcher.FilterAndSort(clips, "架构笔记"), "c-zh-hit")
	assertClipOrder(t, DefaultMatcher.FilterAndSort(clips, "实付金额"), "c-ocr")
	assertClipOrder(t, DefaultMatcher.FilterAndSort(clips, "report-2026"), "c-file")
	assertClipOrder(t, DefaultMatcher.FilterAndSort(clips, "snipaste"), "c-src")
	assertClipOrder(t, DefaultMatcher.FilterAndSort(clips, "sbs"), "c-url")
	assertClipOrder(t, DefaultMatcher.FilterAndSort(clips, "rpt"), "c-file")
}

func TestFuzzyMatcherBilingualKindKeywordsWithoutFuzzyNoise(t *testing.T) {
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	clips := []Clip{
		{ID: "c-text", Kind: KindText, Text: "note", UpdatedAt: base},
		{ID: "c-link", Kind: KindLink, URL: "https://example.com", UpdatedAt: base.Add(time.Minute)},
		{ID: "c-color", Kind: KindColor, Text: "#ff6600", UpdatedAt: base.Add(2 * time.Minute)},
		{ID: "c-image", Kind: KindImage, FileName: "a.png", UpdatedAt: base.Add(3 * time.Minute)},
		{ID: "c-video", Kind: KindVideo, FileName: "v.mp4", UpdatedAt: base.Add(4 * time.Minute)},
		{ID: "c-audio", Kind: KindAudio, FileName: "m.m4a", UpdatedAt: base.Add(5 * time.Minute)},
		{ID: "c-file", Kind: KindFile, FileName: "d.pdf", UpdatedAt: base.Add(6 * time.Minute)},
	}

	cases := []struct {
		query string
		want  string
	}{
		{"text", "c-text"},
		{"文本", "c-text"},
		{"link", "c-link"},
		{"链接", "c-link"},
		{"color", "c-color"},
		{"颜色", "c-color"},
		{"色值", "c-color"},
		{"image", "c-image"},
		{"图片", "c-image"},
		{"video", "c-video"},
		{"视频", "c-video"},
		{"audio", "c-audio"},
		{"音频", "c-audio"},
		{"file", "c-file"},
		{"文件", "c-file"},
	}
	for _, tc := range cases {
		t.Run(tc.query, func(t *testing.T) {
			assertClipOrder(t, DefaultMatcher.FilterAndSort(clips, tc.query), tc.want)
		})
	}

	// 3+ letter abbreviations fuzzy-match kind keywords (e.g. "clr" -> KindColor).
	if got := DefaultMatcher.FilterAndSort(clips, "clr"); len(got) != 1 || got[0].ID != "c-color" {
		t.Fatalf("expected 'clr' to fuzzy-match c-color, got %+v", got)
	}

	// Short abbreviations must NOT falsely fuzzy-match kind keyword tables.
	noiseCases := []struct {
		query string
		clip  Clip
	}{
		{query: "lk", clip: Clip{ID: "l", Kind: KindLink, URL: "http://example.com"}},
		{query: "ig", clip: Clip{ID: "i", Kind: KindImage, FileName: "shot.png"}},
		{query: "tt", clip: Clip{ID: "t", Kind: KindText, Text: "note"}},
	}
	for _, nc := range noiseCases {
		if got := DefaultMatcher.FilterAndSort([]Clip{nc.clip}, nc.query); len(got) != 0 {
			t.Fatalf("expected %q not to fuzzy-match kind keywords for %s, got %+v", nc.query, nc.clip.Kind, got)
		}
	}
}

func TestFuzzyMatcherMixedCJKAndASCII(t *testing.T) {
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	clips := []Clip{
		{ID: "mixed-hit", Kind: KindText, Text: "GoPaste 架构笔记 SidebarShell", UpdatedAt: base},
		{ID: "cjk-only", Kind: KindText, Text: "架构笔记 文档说明", UpdatedAt: base.Add(time.Minute)},
		{ID: "ascii-only", Kind: KindText, Text: "SidebarShell notes", UpdatedAt: base.Add(2 * time.Minute)},
		{ID: "img-png", Kind: KindImage, FileName: "receipt.png", OCRText: "实付金额 298", UpdatedAt: base.Add(3 * time.Minute)},
	}

	// Space-separated mixed CJK + fuzzy ASCII abbreviation.
	assertClipOrder(t, DefaultMatcher.FilterAndSort(clips, "架构笔记 sbs"), "mixed-hit")
	// Adjacent mixed CJK + ASCII without space.
	assertClipOrder(t, DefaultMatcher.FilterAndSort(clips, "实付298"), "img-png")
	// Mixed CJK kind keyword + fuzzy ASCII kind keyword.
	assertClipOrder(t, DefaultMatcher.FilterAndSort(clips, "图片 png"), "img-png")
}

func makeLargeCodeClips(count int) []Clip {
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	filler := strings.Repeat("func processBatch(ctx context.Context, items []string) error { return nil }\n", 60) // ~4.5 KB
	clips := make([]Clip, count)
	for i := range clips {
		text := fmt.Sprintf("package worker%d\n%s\n", i, filler)
		switch i {
		case count / 3:
			text = "package ui\nfunc NewSidebarShellInsetController() {}\n" + filler
		case count / 2:
			text = "package sync\nconst veryLongExactIdentifierForOverflowSafetyCheckValue = 42\n" + filler
		}
		clips[i] = Clip{
			ID:        fmt.Sprintf("code-%03d", i),
			Kind:      KindText,
			Text:      text,
			Source:    "VS Code",
			UpdatedAt: base.Add(time.Duration(i) * time.Second),
		}
	}
	return clips
}

func TestFuzzyMatcherLargeCodeHistoryAccuracyAndOverflowSafety(t *testing.T) {
	const total = 300
	clips := makeLargeCodeClips(total)
	wantFuzzyID := fmt.Sprintf("code-%03d", total/3)
	wantLongExactID := fmt.Sprintf("code-%03d", total/2)

	// Substring/abbreviation hit inside hundreds of ~4.5KB code clips.
	got := DefaultMatcher.FilterAndSort(clips, "SidebarShellInset")
	if len(got) == 0 || got[0].ID != wantFuzzyID {
		t.Fatalf("expected %s first for 'SidebarShellInset', got %d results (first=%v)", wantFuzzyID, len(got), firstClipID(got))
	}

	// Fuzzy abbreviation hit in large code clip history.
	gotAbbr := DefaultMatcher.FilterAndSort(clips, "NSSIC")
	if len(gotAbbr) == 0 {
		t.Fatal("expected fuzzy hit for 'NSSIC' across large code history")
	}
	var found bool
	for _, c := range gotAbbr {
		if c.ID == wantFuzzyID {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected %s in results for 'NSSIC', got %d clips (first=%v)", wantFuzzyID, len(gotAbbr), firstClipID(gotAbbr))
	}

	// Very long exact identifier (>40 chars) must stay in substring tier and never overflow.
	gotLong := DefaultMatcher.FilterAndSort(clips, "veryLongExactIdentifierForOverflowSafetyCheckValue")
	assertClipOrder(t, gotLong, wantLongExactID)
}

func TestFuzzyMatcherSameTierSortsByUpdatedAtDescRegardlessOfLength(t *testing.T) {
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	t.Run("prefix matches ignore length penalty", func(t *testing.T) {
		clips := []Clip{
			{ID: "old-short", Kind: KindText, Text: "npx tsc", UpdatedAt: base},
			{ID: "mid-medium", Kind: KindText, Text: "npx create-next-app@latest", UpdatedAt: base.Add(time.Minute)},
			{ID: "new-longest", Kind: KindText, Text: "npx shadcn@latest add button dialog dropdown-menu", UpdatedAt: base.Add(2 * time.Minute)},
		}
		got := DefaultMatcher.FilterAndSort(clips, "npx")
		assertClipOrder(t, got, "new-longest", "mid-medium", "old-short")
	})

	t.Run("substring matches ignore offset and length penalty", func(t *testing.T) {
		clips := []Clip{
			{ID: "old-early-short", Kind: KindText, Text: "a npx b", UpdatedAt: base},
			{ID: "mid", Kind: KindText, Text: "prefix text npx middle", UpdatedAt: base.Add(time.Minute)},
			{ID: "new-late-long", Kind: KindText, Text: "some very long command line snippet before npx appears near the end of the text", UpdatedAt: base.Add(2 * time.Minute)},
		}
		got := DefaultMatcher.FilterAndSort(clips, "npx")
		assertClipOrder(t, got, "new-late-long", "mid", "old-early-short")
	})

	t.Run("cross-tier field priority and pinned ordering remain intact", func(t *testing.T) {
		clips := []Clip{
			{ID: "fuzzy", Kind: KindText, Text: "n_p_x_loose", UpdatedAt: base.Add(10 * time.Minute)},
			{ID: "sub-source", Kind: KindText, Text: "unrelated", Source: "run npx helper", UpdatedAt: base.Add(9 * time.Minute)},
			{ID: "sub-text", Kind: KindText, Text: "long prefix before npx match", UpdatedAt: base.Add(8 * time.Minute)},
			{ID: "prefix-source", Kind: KindText, Text: "unrelated", Source: "npx-cli", UpdatedAt: base.Add(7 * time.Minute)},
			{ID: "prefix-text-old", Kind: KindText, Text: "npx a", UpdatedAt: base.Add(5 * time.Minute)},
			{ID: "prefix-text-new", Kind: KindText, Text: "npx much longer command", UpdatedAt: base.Add(6 * time.Minute)},
			{ID: "exact", Kind: KindText, Text: "npx", UpdatedAt: base.Add(4 * time.Minute)},
			{ID: "pinned-fuzzy", Kind: KindText, Text: "n_x_p_x", Pinned: true, UpdatedAt: base},
		}
		got := DefaultMatcher.FilterAndSort(clips, "npx")
		assertClipOrder(t, got,
			"pinned-fuzzy",
			"exact",
			"prefix-text-new",
			"prefix-text-old",
			"prefix-source",
			"sub-text",
			"sub-source",
			"fuzzy",
		)
	})
}

func firstClipID(clips []Clip) string {
	if len(clips) == 0 {
		return ""
	}
	return clips[0].ID
}

func BenchmarkFuzzyMatcherLargeCodeHistory(b *testing.B) {
	clips := makeLargeCodeClips(300)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = DefaultMatcher.FilterAndSort(clips, "SidebarShellInset")
	}
}
