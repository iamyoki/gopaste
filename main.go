// Command gopaste is a minimalist, local-first desktop clipboard utility.
package main

import (
	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"

	"gopaste/internal/domain/clip"
	"gopaste/internal/platform"
	"gopaste/internal/storage/bbolt"
	"gopaste/internal/sync/github"
	"gopaste/internal/ui"
)

func main() {
	nsgo.Run(App, nsgo.StartHidden(), nsgo.HideDock())
}

// App is GoPaste's composition root: it wires local storage, platform adapters,
// GitHub sync, and the domain service into the NSGo desktop UI shell.
func App(cx *core.Scope) {
	appWithDataDir(cx.DataDir())(cx)
}

func appWithDataDir(dataDir string) func(*core.Scope) {
	return appWithPaster(dataDir, platform.NewPaster())
}

func appWithPaster(dataDir string, paster clip.Paster) func(*core.Scope) {
	return func(cx *core.Scope) {
		store, err := bbolt.Open(dataDir)
		if err != nil {
			panic(err)
		}
		cx.Cleanup(func() { _ = store.Close() })

		cb := ui.NewClipboard(cx)
		svc := clip.NewService(clip.ServiceOptions{
			Store:     store,
			Clipboard: cb,
			OCR:       platform.NewOCR(),
			Paster:    paster,
			Syncer:    github.NewSyncer(nil),
			Now:       cx.WallTime,
		})

		ui.NewApp(svc, ui.WithClipboard(cb), ui.WithPaster(paster)).Mount(cx)
	}
}
