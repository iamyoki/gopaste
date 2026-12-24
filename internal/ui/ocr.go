package ui

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"gopaste/internal/domain/clip"
	"gopaste/locales"
)

type ocrJobStatus int

const (
	ocrIdle ocrJobStatus = iota
	ocrRunning
	ocrError
)

type ocrJob struct {
	clipID string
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
	app     *App
	root    *core.Scope
	ctx     context.Context
	version *core.Signal[int]

	status   map[string]ocrJobStatus
	errors   map[string]string
	inFlight map[string]bool

	mu         sync.Mutex
	queue      []ocrJob
	wake       chan struct{}
	workerOnce sync.Once
}

func newOCRState(app *App, root *core.Scope) *ocrState {
	return &ocrState{
		app:      app,
		root:     root,
		ctx:      root.Context(),
		version:  core.NewSignal(root, 0),
		status:   make(map[string]ocrJobStatus),
		errors:   make(map[string]string),
		inFlight: make(map[string]bool),
		wake:     make(chan struct{}, 1),
	}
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
			if c.ID == clipID && c.OCRText != "" {
				return
			}
		}
	}

	o.inFlight[clipID] = true
	o.status[clipID] = ocrRunning
	delete(o.errors, clipID)
	o.bump()

	o.mu.Lock()
	o.queue = append(o.queue, ocrJob{clipID: clipID})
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

		err := o.executeJob(job.clipID)
		if o.root == nil || o.root.Disposed() {
			return
		}
		o.root.Post(func() {
			delete(o.inFlight, job.clipID)
			if err == nil {
				delete(o.status, job.clipID)
				delete(o.errors, job.clipID)
				o.bump()
				o.app.refresh(false)
				o.app.scheduleSync()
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

func (o *ocrState) executeJob(clipID string) error {
	if o.app.ocrAdapter == nil {
		_, err := o.app.svc.RecognizeOCR(o.ctx, clipID)
		return err
	}
	c, err := o.app.svc.Get(o.ctx, clipID)
	if err != nil {
		return err
	}
	data, err := o.app.svc.ReadImage(c)
	if err != nil {
		return err
	}
	text, err := o.app.ocrAdapter.Recognize(o.ctx, data)
	if err != nil {
		return err
	}
	_, err = o.app.svc.UpdateOCR(o.ctx, clipID, strings.TrimSpace(text))
	return err
}

type ocrCardIDs struct {
	card        string
	text        string
	status      string
	copyBtn     string
	rerecognize string
}

func (a *App) clipOCRText(id string, fallback string) string {
	if a == nil || a.allClips == nil || id == "" {
		return fallback
	}
	for _, c := range a.allClips.Get() {
		if c.ID == id {
			return c.OCRText
		}
	}
	return fallback
}

func (a *App) ocrCardNode(cx *core.Scope, c clip.Clip, ids ocrCardIDs) core.Node {
	if c.Kind != clip.KindImage && c.OCRText == "" {
		return nil
	}
	colors := ui.ColorsOf(cx)
	id := c.ID
	kind := c.Kind
	initialOCR := c.OCRText

	return core.View{
		TestID: ids.card,
		Style: core.Style{
			Padding:      core.All(12),
			CornerRadius: 8,
			BorderCurve:  core.BorderCurveContinuous,
			Gap:          6,
			FlexShrink:   core.NoShrink,
		},
		StyleFunc: ui.Filled(colors.Inset),
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Gap:            8,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5},
						Children: []core.Node{
							core.Icon{
								SVG:       lucide.Sparkles(),
								Style:     core.Style{Width: core.Pt(13), Height: core.Pt(13)},
								StyleFunc: ui.Colored(colors.Accent),
							},
							core.Text{
								ContentFunc: func() string { return locales.PreviewOCRLabel(cx) },
								Style:       core.Style{FontSize: 11, FontWeight: ui.Semibold},
								StyleFunc:   ui.Colored(colors.Muted),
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
							Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
							Children: actions,
						}
					}),
				},
			},
			core.Dynamic(func(cx *core.Scope) core.Node {
				ocrText := a.clipOCRText(id, initialOCR)
				st := a.ocr.statusOf(id)
				switch st {
				case ocrRunning:
					return core.Text{
						TestID:    ids.status,
						Content:   locales.OcrRecognizing(cx),
						Style:     ui.TypeCaption,
						StyleFunc: ui.Colored(colors.Muted),
					}
				case ocrError:
					errMsg := a.ocr.errorOf(id)
					nodes := []core.Node{
						core.Text{
							TestID:    ids.status,
							Content:   locales.OcrErrorPrefix(cx, errMsg),
							Style:     ui.TypeCaption,
							StyleFunc: ui.Colored(colors.Warn),
						},
					}
					if ocrText != "" {
						nodes = append(nodes, core.Text{
							TestID:     ids.text,
							Content:    ocrText,
							Selectable: core.SelectableOn,
							Style:      ui.TypeBody,
						})
					}
					return core.View{Style: core.Style{Gap: 4}, Children: nodes}
				default:
					if ocrText != "" {
						return core.Text{
							TestID:     ids.text,
							Content:    ocrText,
							Selectable: core.SelectableOn,
							Style:      ui.TypeBody,
						}
					}
					return core.Text{
						TestID:    ids.status,
						Content:   locales.OcrEmpty(cx),
						Style:     ui.TypeCaption,
						StyleFunc: ui.Colored(colors.Muted),
					}
				}
			}),
		},
	}
}
