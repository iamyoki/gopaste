package ui

import (
	"context"
	"strings"
	"unicode/utf8"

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
		return
	}
	cur := a.selectedID.GetUntracked()
	for _, it := range items {
		if it.ID == cur {
			return
		}
	}
	a.selectedID.Set(items[0].ID)
}

func (a *App) handleCaptured(in clip.CaptureInput) {
	if a.svc == nil {
		return
	}
	c, stored, err := a.svc.Capture(context.Background(), in)
	if err == nil && stored {
		selectFirst := true
		if a.alwaysOnTop != nil && a.alwaysOnTop.GetUntracked() &&
			a.mainPanel != nil && a.root != nil && core.Untracked(a.root, a.mainPanel.Visible) &&
			a.selectedID.GetUntracked() != "" {
			selectFirst = false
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
	a.refresh(false)
	a.scheduleSync()
}

func (a *App) clearAllClips() {
	if a.svc == nil {
		return
	}
	_, _ = a.svc.ClearAll(context.Background())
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

func (a *App) revealFirstClipRow() {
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
	cur := a.selectedID.GetUntracked()
	idx := 0
	for i, c := range list {
		if c.ID == cur {
			idx = i
			break
		}
	}
	next := (idx + delta + len(list)) % len(list)
	nextID := list[next].ID
	a.selectedID.Set(nextID)
	if ref := a.clipRowRefs[nextID]; ref != nil {
		// Keep extra clearance beyond the 24pt top/bottom scroll fade masks so
		// arrow-key navigation never stops with the selected row faded out.
		ref.Reveal(core.RevealOptions{
			Vertical: core.ScrollAlignNearest,
			Margin:   core.Edges{Top: listFadePx + spaceMD, Bottom: listFadePx + spaceMD},
		})
	}
}

func (a *App) moveSelection(delta int) {
	a.moveSelectionKeepFocus(delta)
	a.blurSearchToPanel()
}

func (a *App) isSearchIdle() bool {
	return a.query.Get() == "" && !a.composing.Get()
}

func (a *App) blurSearchToPanel() {
	a.searchRef.Blur()
	a.panelFocusRef.Focus()
}

func (a *App) handleTypeAnywhere(ev core.KeyEvent) bool {
	if a.clearConfirmOpen.GetUntracked() || a.menuOpen.GetUntracked() {
		return false
	}
	if ev.Modifiers.Control || ev.Modifiers.Alt || ev.Modifiers.Platform {
		return false
	}
	if ev.Key == "backspace" {
		q := a.query.GetUntracked()
		if q != "" {
			_, size := utf8.DecodeLastRuneInString(q)
			a.query.Set(q[:len(q)-size])
			a.refresh(false)
		}
		a.searchRef.Focus()
		return true
	}
	if utf8.RuneCountInString(ev.Key) == 1 {
		ch := ev.Key
		if ev.Modifiers.Shift {
			ch = strings.ToUpper(ch)
		}
		a.query.Set(a.query.GetUntracked() + ch)
		a.refresh(false)
		a.searchRef.Focus()
		return true
	}
	return false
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
