package ui

import (
	"context"
	"errors"
	"sync"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"gopaste/internal/domain/clip"
	"gopaste/internal/locales"
)

type ocrJobStatus int

const (
	ocrIdle ocrJobStatus = iota
	ocrRunning
	ocrError
)

type ocrJob struct {
	clipID string
	svc    *clip.Service
	gen    uint64
}

// WithOCR attaches an explicit clip.OCR adapter to the UI shell. When omitted,
// background OCR delegates to clip.Service.RecognizeOCR.
func WithOCR(ocr clip.OCR) AppOption {
	return func(a *App) {
		a.ocrAdapter = ocr
	}
}

// ocrState manages GoPaste's low-priority serialized background OCR queue.
// Status/error maps and signals are accessed exclusively on the engine goroutine.
type ocrState struct {
	app           *App
	root          *core.Scope
	ctx           context.Context
	version       *core.Signal[int]
	expandVersion *core.Signal[int]

	status       map[string]ocrJobStatus
	errors       map[string]string
	inFlight     map[string]bool
	expandedClip map[string]string

	mu         sync.Mutex
	gen        uint64
	queue      []ocrJob
	wake       chan struct{}
	workerOnce sync.Once
}

func newOCRState(app *App, root *core.Scope) *ocrState {
	return &ocrState{
		app:           app,
		root:          root,
		ctx:           root.Context(),
		version:       core.NewSignal(root, 0),
		expandVersion: core.NewSignal(root, 0),
		status:        make(map[string]ocrJobStatus),
		errors:        make(map[string]string),
		inFlight:      make(map[string]bool),
		expandedClip:  make(map[string]string),
		wake:          make(chan struct{}, 1),
	}
}

func (o *ocrState) isExpanded(slot, clipID string) bool {
	if o == nil || clipID == "" {
		return false
	}
	_ = o.expandVersion.Get()
	return o.expandedClip[slot] == clipID
}

func (o *ocrState) toggleExpanded(slot, clipID string) {
	if o == nil || clipID == "" {
		return
	}
	if o.expandedClip[slot] == clipID {
		delete(o.expandedClip, slot)
	} else {
		o.expandedClip[slot] = clipID
	}
	o.expandVersion.Set(o.expandVersion.GetUntracked() + 1)
}

func (o *ocrState) resetExpanded() {
	if o == nil || len(o.expandedClip) == 0 {
		return
	}
	clear(o.expandedClip)
	o.expandVersion.Set(o.expandVersion.GetUntracked() + 1)
}

func (o *ocrState) currentGen() uint64 {
	if o == nil {
		return 0
	}
	o.mu.Lock()
	g := o.gen
	o.mu.Unlock()
	return g
}

func (o *ocrState) resetForModeSwitch() {
	if o == nil {
		return
	}
	o.mu.Lock()
	o.gen++
	clear(o.queue)
	o.queue = nil
	o.mu.Unlock()
	clear(o.status)
	clear(o.errors)
	clear(o.inFlight)
	clear(o.expandedClip)
	o.bump()
	o.expandVersion.Set(o.expandVersion.GetUntracked() + 1)
}

func (o *ocrState) bump() {
	if o == nil || o.version == nil {
		return
	}
	o.version.Set(o.version.GetUntracked() + 1)
}

func (o *ocrState) statusOf(id string) ocrJobStatus {
	if o == nil || id == "" {
		return ocrIdle
	}
	_ = o.version.Get()
	return o.status[id]
}

func (o *ocrState) errorOf(id string) string {
	if o == nil || id == "" {
		return ""
	}
	_ = o.version.Get()
	return o.errors[id]
}

func (o *ocrState) isRunning(id string) bool {
	return o.statusOf(id) == ocrRunning
}

// pruneTo drops stale status/error entries for Clips that have been deleted or pruned.
func (o *ocrState) pruneTo(items []clip.Clip) {
	if o == nil || (len(o.status) == 0 && len(o.errors) == 0) {
		return
	}
	live := make(map[string]struct{}, len(items))
	for _, c := range items {
		live[c.ID] = struct{}{}
	}
	var changed bool
	for id := range o.status {
		if _, ok := live[id]; !ok && !o.inFlight[id] {
			delete(o.status, id)
			changed = true
		}
	}
	for id := range o.errors {
		if _, ok := live[id]; !ok && !o.inFlight[id] {
			delete(o.errors, id)
			changed = true
		}
	}
	if changed {
		o.bump()
	}
}

func (a *App) hasOCR() bool {
	return a != nil && (a.ocrAdapter != nil || (a.svc != nil && a.svc.HasOCR()))
}

func (a *App) hasStructuredOCR() bool {
	if a == nil {
		return false
	}
	if a.ocrAdapter != nil {
		_, ok := a.ocrAdapter.(clip.StructuredOCR)
		return ok
	}
	return a.svc != nil && a.svc.HasStructuredOCR()
}

func (a *App) enqueueOCR(clipID string, force bool) {
	if a == nil || a.ocr == nil || a.svc == nil || clipID == "" {
		return
	}
	if a.root == nil || a.root.Disposed() {
		return
	}
	o := a.ocr
	if o.inFlight[clipID] {
		return
	}
	if !force {
		for _, c := range a.allClips.GetUntracked() {
			if c.ID == clipID && c.OCRText != "" && (len(c.OCRBlocks) > 0 || !a.hasStructuredOCR()) {
				return
			}
		}
	}

	o.inFlight[clipID] = true
	o.status[clipID] = ocrRunning
	delete(o.errors, clipID)
	o.bump()

	o.mu.Lock()
	gen := o.gen
	o.queue = append(o.queue, ocrJob{clipID: clipID, svc: a.svc, gen: gen})
	o.mu.Unlock()

	select {
	case o.wake <- struct{}{}:
	default:
	}

	o.workerOnce.Do(func() {
		go o.runWorker()
	})
}

func (o *ocrState) popJob() (ocrJob, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.queue) == 0 {
		return ocrJob{}, false
	}
	job := o.queue[0]
	o.queue[0] = ocrJob{}
	o.queue = o.queue[1:]
	return job, true
}

func (o *ocrState) runWorker() {
	for {
		if o.ctx.Err() != nil {
			return
		}
		job, ok := o.popJob()
		if !ok {
			select {
			case <-o.ctx.Done():
				return
			case <-o.wake:
				continue
			}
		}

		updated, err := o.executeJob(job)
		if o.root == nil || o.root.Disposed() {
			return
		}
		o.root.Post(func() {
			if o.currentGen() != job.gen {
				return
			}
			delete(o.inFlight, job.clipID)
			if err == nil {
				delete(o.status, job.clipID)
				delete(o.errors, job.clipID)
				o.bump()
				if updated.OCRText != "" || len(updated.OCRBlocks) > 0 {
					o.app.refresh(false)
					o.app.scheduleSync()
				}
				return
			}
			if errors.Is(err, clip.ErrNotFound) || errors.Is(err, context.Canceled) {
				delete(o.status, job.clipID)
				delete(o.errors, job.clipID)
				o.bump()
				return
			}
			o.status[job.clipID] = ocrError
			o.errors[job.clipID] = err.Error()
			o.bump()
		})
	}
}

func (o *ocrState) executeJob(job ocrJob) (clip.Clip, error) {
	if job.svc == nil {
		return clip.Clip{}, clip.ErrNotConfigured
	}
	return job.svc.RecognizeOCRWith(o.ctx, job.clipID, o.app.ocrAdapter)
}

type ocrCardIDs struct {
	card            string
	text            string
	status          string
	copyBtn         string
	rerecognize     string
	maxHeight       core.Length
	scrollMaxHeight core.Length
}

func (a *App) clipOCRText(id string, fallback string) string {
	if a == nil || a.allClips == nil || id == "" {
		return clip.NormalizeOCRText(fallback)
	}
	for _, c := range a.allClips.Get() {
		if c.ID == id {
			return clip.NormalizeOCRText(c.OCRText)
		}
	}
	return clip.NormalizeOCRText(fallback)
}

func (a *App) clipOCRBlocks(id string, fallback []clip.OCRBlock) []clip.OCRBlock {
	if a == nil || a.allClips == nil || id == "" {
		return clip.NormalizeOCRBlocks(fallback)
	}
	for _, c := range a.allClips.Get() {
		if c.ID == id {
			return clip.NormalizeOCRBlocks(c.OCRBlocks)
		}
	}
	return clip.NormalizeOCRBlocks(fallback)
}

func (a *App) ocrCardNode(cx *core.Scope, c clip.Clip, ids ocrCardIDs) core.Node {
	if c.Kind != clip.KindImage && c.OCRText == "" {
		return nil
	}
	id := c.ID
	kind := c.Kind
	initialOCR := c.OCRText
	slot := ids.card
	isExpanded := func() bool { return a.ocr.isExpanded(slot, id) }

	cardStyle := core.Style{
		Padding:      core.All(spaceMD),
		CornerRadius: radiusControl,
		BorderCurve:  core.BorderCurveContinuous,
		Background:   ui.ColorInset,
		Gap:          spaceSM,
		FlexShrink:   core.NoShrink,
	}
	hasMaxHeight := ids.maxHeight != (core.Length{})
	if hasMaxHeight {
		cardStyle.MaxHeight = ids.maxHeight
	}

	bodyNode := core.Dynamic(func(cx *core.Scope) core.Node {
		ocrText := a.clipOCRText(id, initialOCR)
		st := a.ocr.statusOf(id)
		switch st {
		case ocrRunning:
			if ocrText != "" {
				return core.View{
					Style: core.Style{Gap: spaceXS},
					Children: []core.Node{
						core.Text{
							TestID:  ids.status,
							Content: locales.OcrRecognizing(cx),
							Style:   typeCaption.Merge(core.Style{Color: core.ColorTextMuted}),
						},
						core.View{
							Selectable: true,
							Desktop:    core.DesktopViewProps{WindowDrag: core.WindowDragOff},
							Children: []core.Node{
								core.Text{
									TestID:     ids.text,
									Content:    ocrText,
									Selectable: core.SelectableOn,
									Style:      typeBody,
								},
							},
						},
					},
				}
			}
			return core.Text{
				TestID:  ids.status,
				Content: locales.OcrRecognizing(cx),
				Style:   typeCaption.Merge(core.Style{Color: core.ColorTextMuted}),
			}
		case ocrError:
			errMsg := a.ocr.errorOf(id)
			nodes := []core.Node{
				core.Text{
					TestID:  ids.status,
					Content: locales.OcrErrorPrefix(cx, errMsg),
					Style:   typeCaption.Merge(core.Style{Color: core.ColorWarning}),
				},
			}
			if ocrText != "" {
				nodes = append(nodes, core.View{
					Selectable: true,
					Desktop:    core.DesktopViewProps{WindowDrag: core.WindowDragOff},
					Children: []core.Node{
						core.Text{
							TestID:     ids.text,
							Content:    ocrText,
							Selectable: core.SelectableOn,
							Style:      typeBody,
						},
					},
				})
			}
			return core.View{Style: core.Style{Gap: spaceXS}, Children: nodes}
		default:
			if ocrText != "" {
				return core.View{
					Selectable: true,
					Desktop:    core.DesktopViewProps{WindowDrag: core.WindowDragOff},
					Children: []core.Node{
						core.Text{
							TestID:     ids.text,
							Content:    ocrText,
							Selectable: core.SelectableOn,
							Style:      typeBody,
						},
					},
				}
			}
			return core.Text{
				TestID:  ids.status,
				Content: locales.OcrEmpty(cx),
				Style:   typeCaption.Merge(core.Style{Color: core.ColorTextMuted}),
			}
		}
	})

	var body core.Node = bodyNode
	if hasMaxHeight {
		scrollMax := ids.scrollMaxHeight
		if scrollMax == (core.Length{}) {
			scrollMax = core.Pt(124)
		}
		body = core.Scroll{
			Style:    core.Style{MaxHeight: scrollMax, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0)},
			Children: []core.Node{bodyNode},
		}
	}

	return core.View{
		TestID:  ids.card,
		Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOff},
		Style:   cardStyle,
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Gap:            spaceSM,
					FlexShrink:     core.NoShrink,
				},
				Children: []core.Node{
					base.Button{
						TestID:    ids.card + "-toggle",
						LabelFunc: func() string { return locales.PreviewOCRLabel(cx) },
						Desktop:   core.DesktopViewProps{WindowDrag: core.WindowDragOff},
						OnPress:   func(core.PressEvent) { a.ocr.toggleExpanded(slot, id) },
						Style: core.Style{
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          spaceXS,
							Background:   core.Transparent,
							CornerRadius: radiusControl,
							Padding:      core.Symmetric(spaceMicro, spaceXS),
							Hover:        &core.Style{Background: core.ColorText.Faded(0.06)},
							FocusVisible: ui.FocusRing(0),
						},
						Children: []core.Node{
							core.Dynamic(func(_ *core.Scope) core.Node {
								chev := lucide.ChevronRight()
								if isExpanded() {
									chev = lucide.ChevronDown()
								}
								return core.Icon{
									SVG:   chev,
									Style: core.Style{Width: core.Pt(13), Height: core.Pt(13), Color: core.ColorTextMuted},
								}
							}),
							core.Icon{
								TestID: ids.card + "-icon",
								SVG:    lucide.ScanText(),
								Style:  core.Style{Width: core.Pt(13), Height: core.Pt(13), Color: core.ColorAccent},
							},
							core.Text{
								ContentFunc: func() string { return locales.PreviewOCRLabel(cx) },
								Style:       typeCaption.Merge(core.Style{FontWeight: ui.Semibold, Color: core.ColorTextMuted}),
							},
						},
					},
					core.Dynamic(func(cx *core.Scope) core.Node {
						ocrText := a.clipOCRText(id, initialOCR)
						actions := make([]core.Node, 0, 2)
						if kind == clip.KindImage {
							actions = append(actions, ui.Button{
								TestID:   ids.rerecognize,
								TextFunc: func() string { return locales.OcrRerecognize(cx) },
								Icon:     lucide.RefreshCw,
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								Disabled: func() bool { return a.ocr.isRunning(id) },
								OnPress:  func() { a.enqueueOCR(id, true) },
							})
						}
						if ocrText != "" {
							actions = append(actions, ui.Button{
								TestID:   ids.copyBtn,
								TextFunc: func() string { return locales.CopyOCR(cx) },
								Icon:     lucide.Copy,
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress: func() {
									a.copyTextDirect(cx, ocrText)
								},
							})
						}
						return core.View{
							Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: spaceXS},
							Children: actions,
						}
					}),
				},
			},
			core.Show{
				When: isExpanded,
				Then: func(*core.Scope) core.Node { return body },
			},
		},
	}
}
