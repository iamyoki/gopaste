package ui

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/nsgo-dev/nsgo/core"

	"gopaste/internal/domain/clip"
)

const (
	imageZoomMin      = 50
	imageZoomMax      = 400
	imageZoomDefault  = 100
	previewImageBaseW = 720.0
	previewImageBaseH = 440.0
)

var imageZoomLevels = []int{50, 75, 100, 150, 200, 300, 400}

func clampZoom(pct int) int {
	if pct < imageZoomMin {
		return imageZoomMin
	}
	if pct > imageZoomMax {
		return imageZoomMax
	}
	return pct
}

func clampPanOffsetFor(x, y core.Points, zoomPct int, fitW, fitH, viewW, viewH float64) (core.Points, core.Points) {
	if zoomPct <= imageZoomDefault && (fitW <= 0 || viewW <= 0 || (fitW <= viewW && fitH <= viewH)) {
		return 0, 0
	}
	if fitW > 0 && fitH > 0 && viewW > 0 && viewH > 0 {
		maxX := core.Points(math.Max(0, (fitW-viewW)/2.0))
		maxY := core.Points(math.Max(0, (fitH-viewH)/2.0))
		return clampPt(x, -maxX, maxX), clampPt(y, -maxY, maxY)
	}
	scale := float64(zoomPct) / 100.0
	maxX := core.Points(previewImageBaseW * (scale - 1.0) / 2.0)
	maxY := core.Points(previewImageBaseH * (scale - 1.0) / 2.0)
	if maxX < 0 {
		maxX = 0
	}
	if maxY < 0 {
		maxY = 0
	}
	return clampPt(x, -maxX, maxX), clampPt(y, -maxY, maxY)
}

func clampPanOffset(x, y core.Points, zoomPct int) (core.Points, core.Points) {
	return clampPanOffsetFor(x, y, zoomPct, 0, 0, 0, 0)
}

func fittedPreviewImageSize(imgW, imgH int, boxW, boxH float64) (float64, float64) {
	if imgW <= 0 || imgH <= 0 || boxW <= 0 || boxH <= 0 {
		return boxW, boxH
	}
	iw := float64(imgW)
	ih := float64(imgH)
	scale := math.Min(boxW/iw, boxH/ih)
	return iw * scale, ih * scale
}

func sliceUTF16(s string, start, end int) string {
	if start >= end || s == "" {
		return ""
	}
	u := utf16.Encode([]rune(s))
	if start < 0 {
		start = 0
	}
	if end > len(u) {
		end = len(u)
	}
	if start >= end {
		return ""
	}
	return string(utf16.Decode(u[start:end]))
}

func formatLiveTextSelection(sel core.TextSelection, blocks []clip.OCRBlock, rows []int, refs []core.Ref) string {
	if len(sel.Ranges) > 0 && len(blocks) > 0 && len(refs) == len(blocks) && len(rows) == len(blocks) {
		refToIdx := make(map[*core.Ref]int, len(refs))
		for i := range refs {
			refToIdx[&refs[i]] = i
		}
		var (
			rowLines []string
			rowParts []string
			lastRow  = -1
			matched  bool
		)
		flushRow := func() {
			if len(rowParts) == 0 {
				return
			}
			norm := clip.NormalizeOCRText(strings.Join(rowParts, " "))
			if norm != "" {
				rowLines = append(rowLines, norm)
			}
			rowParts = rowParts[:0]
		}
		for _, r := range sel.Ranges {
			if r.Ref == nil || r.End <= r.Start {
				continue
			}
			idx, ok := refToIdx[r.Ref]
			if !ok {
				continue
			}
			matched = true
			part := sliceUTF16(blocks[idx].Text, r.Start, r.End)
			if strings.TrimSpace(part) == "" {
				continue
			}
			ri := rows[idx]
			if lastRow >= 0 && ri != lastRow {
				flushRow()
			}
			lastRow = ri
			rowParts = append(rowParts, part)
		}
		flushRow()
		if matched {
			return strings.Join(rowLines, "\n")
		}
	}
	if sel.Text == "" {
		return ""
	}
	return clip.NormalizeOCRText(strings.ReplaceAll(sel.Text, "\t", " "))
}

func formatPlaybackDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	total := int(d / time.Second)
	h := total / 3600
	m := (total % 3600) / 60
	s := total % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}
