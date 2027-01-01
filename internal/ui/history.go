package ui

import (
	"context"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"gopaste/internal/domain/clip"
)

// Refresh reloads Clip History from the backing service.
func (a *App) Refresh() {
	a.refresh(false)
}

// SelectedClip returns the currently selected Clip, if any.
func (a *App) SelectedClip() (clip.Clip, bool) {
	id := a.selectedID.GetUntracked()
	for _, it := range a.clips.GetUntracked() {
		if it.ID == id {
			return it, true
		}
	}
	return clip.Clip{}, false
}

func (a *App) visibleKinds() []clip.Kind {
	return filterVisibleKinds(a.allClips.Get())
}

func (a *App) visibleKindsUntracked() []clip.Kind {
	return filterVisibleKinds(a.allClips.GetUntracked())
}

func (a *App) ensureValidKind(all []clip.Clip) {
	cur := a.kind.GetUntracked()
	if cur == "" {
		return
	}
	for _, c := range all {
		if c.Kind == cur {
			return
		}
	}
	a.kind.Set("")
}

func (a *App) refresh(selectFirst bool) {
	if a.svc == nil {
		return
	}
	all, err := a.svc.List(context.Background(), clip.Filter{})
	if err != nil {
		return
	}
	a.allClips.Set(all)
	a.ensureValidKind(all)
	a.ocr.pruneTo(all)
	if !a.isIncognito() {
		a.media.pruneDragExports(all)
		if a.settings != nil && a.settings.window != nil && !a.settings.window.Closed() && a.root != nil {
			a.refreshStorageInfo(a.root)
		}
	}

	kindVal := a.kind.GetUntracked()
	queryVal := a.query.GetUntracked()
	items := all
	if kindVal != "" || strings.TrimSpace(queryVal) != "" {
		items, err = a.svc.List(context.Background(), clip.Filter{
			Kind:  kindVal,
			Query: queryVal,
		})
		if err != nil {
			return
		}
	}
	a.clips.Set(items)
	if len(items) == 0 {
		a.selectedID.Set("")
		return
	}
	if selectFirst {
		a.selectedID.Set(items[0].ID)
		a.revealFirstClipRow()
		return
	}
	cur := a.selectedID.GetUntracked()
	for i, it := range items {
		if it.ID == cur {
			if a.isMinimalMode() && (kindVal != "" || strings.TrimSpace(queryVal) != "") {
				a.scrollMinimalToIndex(i, false)
			}
			return
		}
	}
	a.selectedID.Set(items[0].ID)
	if a.isMinimalMode() {
		a.scrollMinimalToIndex(0, false)
	}
}

func (a *App) selectedClipIndex() int {
	list := a.clips.GetUntracked()
	cur := a.selectedID.GetUntracked()
	for i, c := range list {
		if c.ID == cur {
			return i
		}
	}
	return 0
}

func (a *App) handleCaptured(in clip.CaptureInput) {
	if a.svc == nil {
		return
	}
	c, stored, err := a.svc.Capture(context.Background(), in)
	if err == nil && stored {
		selectFirst := true
		if a.alwaysOnTop != nil && a.alwaysOnTop.GetUntracked() &&
			a.anyMainPanelVisible() &&
			a.selectedID.GetUntracked() != "" {
			selectFirst = false
		}
		if selectFirst && !a.anyMainPanelVisible() {
			a.pendingScrollToTop = true
		}
		a.refresh(selectFirst)
		a.scheduleSync()
		if c.Kind == clip.KindImage && c.OCRText == "" && a.hasOCR() {
			a.enqueueOCR(c.ID, false)
		}
	}
}

func (a *App) togglePin(id string) {
	if a.svc == nil || id == "" {
		return
	}
	if _, err := a.svc.TogglePin(context.Background(), id); err != nil {
		return
	}
	a.refresh(false)
	a.scheduleSync()
}

func (a *App) isPinned(id string) bool {
	for _, it := range a.clips.Get() {
		if it.ID == id {
			return it.Pinned
		}
	}
	return false
}

func (a *App) deleteClip(id string) {
	if a.svc == nil || id == "" {
		return
	}
	if err := a.svc.Delete(context.Background(), id); err != nil {
		return
	}
	if !a.isIncognito() {
		a.media.removeDragExportsForClip(id)
	}
	a.refresh(false)
	a.scheduleSync()
}

func (a *App) cycleKindKeepFocus(delta int) {
	kinds := a.visibleKindsUntracked()
	if len(kinds) <= 1 {
		return
	}
	cur := a.kind.GetUntracked()
	idx := 0
	for i, k := range kinds {
		if k == cur {
			idx = i
			break
		}
	}
	next := kinds[(idx+delta+len(kinds))%len(kinds)]
	a.kind.Set(next)
	a.refresh(true)
	a.revealFirstClipRow()
	if ref := a.kindTabRefs[next]; ref != nil {
		ref.Reveal(core.RevealOptions{
			Horizontal: core.ScrollAlignNearest,
			Margin:     core.Edges{Left: spaceMD, Right: spaceMD},
		})
	}
}

func (a *App) scrollMinimalToIndex(idx int, animated bool) {
	if idx < 0 {
		idx = 0
	}
	if list := a.clips.GetUntracked(); len(list) > 0 && idx >= len(list) {
		idx = len(list) - 1
	}
	if a.stopMinimalScrollGuard != nil {
		a.stopMinimalScrollGuard()
		a.stopMinimalScrollGuard = nil
	}
	targetY := float64(idx) * minimalRowStep
	a.minimalLastScrollY = targetY
	a.minimalHasScrollY = true
	a.minimalProgrammaticScroll = true
	a.minimalListScrollRef.ScrollTo(core.Point{Y: core.Points(targetY)}, animated)
	if a.root != nil && !a.root.Disposed() {
		a.root.Run(func() {
			a.stopMinimalScrollGuard = a.root.AfterFunc(180*time.Millisecond, func() {
				a.stopMinimalScrollGuard = nil
				a.minimalProgrammaticScroll = false
			})
		})
	} else {
		a.minimalProgrammaticScroll = false
	}
}

func (a *App) revealFirstClipRow() {
	if a.isMinimalMode() {
		a.scrollMinimalToIndex(0, false)
		return
	}
	a.clipListScrollRef.ScrollTo(core.Point{Y: 0}, false)
}

func (a *App) cycleKind(delta int) {
	a.cycleKindKeepFocus(delta)
	a.blurSearchToPanel()
}

func (a *App) moveSelectionKeepFocus(delta int) {
	list := a.clips.GetUntracked()
	if len(list) == 0 {
		return
	}
	idx := a.selectedClipIndex()
	next := (idx + delta + len(list)) % len(list)
	nextID := list[next].ID
	a.selectedID.Set(nextID)
	// The list is virtualized: reveal by index; keep extra clearance beyond the
	// 24pt top/bottom scroll fade masks where the row is not already visible.
	if a.isMinimalMode() {
		animated := a.root == nil || !core.Untracked(a.root, a.root.Env().ReduceMotion)
		a.scrollMinimalToIndex(next, animated)
		return
	}
	a.clipListRef.RevealIndex(next, false)
}

func (a *App) moveSelection(delta int) {
	a.moveSelectionKeepFocus(delta)
	a.blurSearchToPanel()
}

func (a *App) isSearchIdle() bool {
	return a.query.Get() == "" && !a.composing.Get()
}

func (a *App) blurSearchToPanel() {
	if a.isMinimalMode() {
		if a.minimalSearchFocused != nil {
			a.minimalSearchFocused.Set(false)
		}
		a.minimalSearchRef.Blur()
		return
	}
	a.searchRef.Blur()
}

func (a *App) selectedClip() (clip.Clip, bool) {
	id := a.selectedID.Get()
	list := a.clips.Get()
	for _, it := range list {
		if it.ID == id {
			return it, true
		}
	}
	if len(list) > 0 {
		return list[0], true
	}
	return clip.Clip{}, false
}
