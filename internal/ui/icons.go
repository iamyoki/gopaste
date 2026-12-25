package ui

import (
	"sync"

	"github.com/nsgo-dev/nsgo/core"
)

var (
	squareArrowUpEnterOnce sync.Once
	squareArrowUpEnterSVG  *core.SVG
)

// squareArrowUpEnter returns the official Lucide square-arrow-up-enter icon.
func squareArrowUpEnter() *core.SVG {
	squareArrowUpEnterOnce.Do(func() {
		squareArrowUpEnterSVG, _ = core.ParseSVG([]byte(
			`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">` +
				`<path d="M12 21V11" />` +
				`<path d="m16 15-4-4-4 4" />` +
				`<path d="M8 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2h-3" />` +
				`</svg>`,
		))
	})
	return squareArrowUpEnterSVG
}
