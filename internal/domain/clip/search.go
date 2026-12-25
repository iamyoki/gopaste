package clip

import (
	"sort"
	"strings"
	"unicode"

	"github.com/sahilm/fuzzy"
)

const (
	scoreTierFuzzy     = 1_000_000
	scoreTierSubstring = 3_000_000
	scoreTierPrefix    = 4_000_000
	scoreTierExact     = 5_000_000
	fuzzyScoreClampMax = 400_000
	maxDirectPenalty   = 400_000
)

type searchableField struct {
	get     func(Clip) string
	penalty int
}

var fuzzyFields = []searchableField{
	{get: func(c Clip) string { return c.Text }, penalty: 0},
	{get: func(c Clip) string { return c.URL }, penalty: 0},
	{get: func(c Clip) string { return c.FileName }, penalty: 0},
	{get: func(c Clip) string { return c.OCRText }, penalty: 0},
	{get: func(c Clip) string { return c.Source }, penalty: 10},
}

// Matcher filters and ranks Clips for a search query.
type Matcher interface {
	FilterAndSort(clips []Clip, query string) []Clip
}

// DefaultMatcher is the default Clip search engine backed by sahilm/fuzzy.
var DefaultMatcher Matcher = FuzzyMatcher{}

// FuzzyMatcher implements Matcher using tiered exact/prefix/substring scoring
// alongside github.com/sahilm/fuzzy subsequence matching.
type FuzzyMatcher struct{}

type scoredClip struct {
	clip  Clip
	score int
}

type indexedFieldSource struct {
	clips   []Clip
	indices []int
	field   func(Clip) string
}

func (s indexedFieldSource) Len() int           { return len(s.indices) }
func (s indexedFieldSource) String(i int) string { return s.field(s.clips[s.indices[i]]) }

// FilterAndSort returns Clips matching query ordered with Pinned Clips first,
// then relevance score descending (for non-empty queries), UpdatedAt descending,
// and ID ascending. The input slice is never mutated.
func (FuzzyMatcher) FilterAndSort(clips []Clip, query string) []Clip {
	if len(clips) == 0 {
		return nil
	}
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		out := make([]Clip, len(clips))
		copy(out, clips)
		sort.Slice(out, func(i, j int) bool {
			if out[i].Pinned != out[j].Pinned {
				return out[i].Pinned
			}
			return clipOrderDesc(out[i], out[j])
		})
		return out
	}

	qLower := strings.ToLower(trimmed)
	isCJK := containsCJK(trimmed)
	bestScores := make([]int, len(clips))
	matched := make([]bool, len(clips))
	var remaining []int

	for i, c := range clips {
		var best int
		var hit bool
		for _, f := range fuzzyFields {
			if score, ok := directFieldScore(f.get(c), qLower); ok {
				score -= f.penalty
				if !hit || score > best {
					best = score
					hit = true
				}
			}
		}
		if score, ok := directFieldScore(kindSearchKeywords(c.Kind), qLower); ok {
			score -= 20
			if !hit || score > best {
				best = score
				hit = true
			}
		}
		if hit {
			bestScores[i] = best
			matched[i] = true
			continue
		}
		if !isCJK {
			remaining = append(remaining, i)
		}
	}

	if len(remaining) > 0 {
		for _, f := range fuzzyFields {
			matches := fuzzy.FindFromNoSort(trimmed, indexedFieldSource{
				clips:   clips,
				indices: remaining,
				field:   f.get,
			})
			for _, m := range matches {
				idx := remaining[m.Index]
				score := scoreTierFuzzy + clampInt(m.Score, -fuzzyScoreClampMax, fuzzyScoreClampMax) - f.penalty
				if !matched[idx] || score > bestScores[idx] {
					bestScores[idx] = score
					matched[idx] = true
				}
			}
		}
	}

	var ranked []scoredClip
	for i, c := range clips {
		if matched[i] {
			ranked = append(ranked, scoredClip{clip: c, score: bestScores[i]})
		}
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].clip.Pinned != ranked[j].clip.Pinned {
			return ranked[i].clip.Pinned
		}
		if ranked[i].score != ranked[j].score {
			return ranked[i].score > ranked[j].score
		}
		return clipOrderDesc(ranked[i].clip, ranked[j].clip)
	})
	out := make([]Clip, len(ranked))
	for i, r := range ranked {
		out[i] = r.clip
	}
	return out
}

// kindSearchKeywords returns bilingual EN/ZH search keywords for a Clip Kind.
func kindSearchKeywords(k Kind) string {
	switch k {
	case KindText:
		return "text txt 文本 纯文本"
	case KindLink:
		return "link url http https 链接 网址"
	case KindImage:
		return "image img png jpg jpeg webp screenshot 图片 截图 图像"
	case KindVideo:
		return "video mp4 mov webm 视频 录屏"
	case KindAudio:
		return "audio mp3 wav m4a flac 音频 录音 音乐"
	case KindFile:
		return "file pdf doc zip 文件 文档"
	case KindColor:
		return "color colors colour hex rgb rgba hsl hsla 颜色 色值 色彩 调色"
	default:
		return string(k)
	}
}

func containsCJK(s string) bool {
	for _, r := range s {
		if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) {
			return true
		}
	}
	return false
}

func directFieldScore(field, qLower string) (int, bool) {
	if field == "" {
		return 0, false
	}
	fieldLower := strings.ToLower(field)
	if fieldLower == qLower {
		return scoreTierExact, true
	}
	if strings.HasPrefix(fieldLower, qLower) {
		penalty := clampInt(len(fieldLower)-len(qLower), 0, maxDirectPenalty)
		return scoreTierPrefix - penalty, true
	}
	if idx := strings.Index(fieldLower, qLower); idx >= 0 {
		penalty := clampInt(idx+(len(fieldLower)-len(qLower)), 0, maxDirectPenalty)
		return scoreTierSubstring - penalty, true
	}
	return 0, false
}

func clampInt(v, minV, maxV int) int {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

func clipOrderDesc(a, b Clip) bool {
	if !a.UpdatedAt.Equal(b.UpdatedAt) {
		return a.UpdatedAt.After(b.UpdatedAt)
	}
	return a.ID < b.ID
}
