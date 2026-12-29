// Command gopaste is a minimalist, local-first desktop clipboard utility.
package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"

	"gopaste/internal/domain/clip"
	"gopaste/internal/platform"
	"gopaste/internal/storage/bbolt"
	"gopaste/internal/sync/github"
	"gopaste/internal/ui"
)

// GitHubClientID is the embedded public GitHub OAuth App Client ID used for
// Device Flow sign-in. It may be overridden at build time via:
//
//	-ldflags "-X main.GitHubClientID=..."
//
// or at runtime via the GOPASTE_GITHUB_CLIENT_ID environment variable.
var GitHubClientID = "Ov23liNHS2tIkDceoQGn"

func resolvedGitHubClientID() string {
	if envID := strings.TrimSpace(os.Getenv("GOPASTE_GITHUB_CLIENT_ID")); envID != "" {
		return envID
	}
	return strings.TrimSpace(GitHubClientID)
}

func main() {
	nsgo.Run(func(cx *core.Scope) {
		appWithOptions(cx.DataDir(), platform.NewPaster(), platform.NewOCR(), platform.NewFocusRestorer(), platform.NewClipboardReader())(cx)
	}, nsgo.StartHidden(), nsgo.HideDock())
}

// App is GoPaste's composition root for headless integration tests (using
// nsgotest's simulated clipboard instead of the host OS clipboard).
func App(cx *core.Scope) {
	appWithDataDir(cx.DataDir())(cx)
}

func appWithDataDir(dataDir string) func(*core.Scope) {
	return appWithPaster(dataDir, platform.NewPaster())
}

func appWithPaster(dataDir string, paster clip.Paster) func(*core.Scope) {
	return appWithAdapters(dataDir, paster, platform.NewOCR(), platform.NewFocusRestorer())
}

func appWithPasterAndFocus(dataDir string, paster clip.Paster, focus clip.FocusRestorer) func(*core.Scope) {
	return appWithAdapters(dataDir, paster, platform.NewOCR(), focus)
}

func appWithOCR(dataDir string, ocr clip.OCR) func(*core.Scope) {
	return appWithAdapters(dataDir, platform.NewPaster(), ocr, platform.NewFocusRestorer())
}

func appWithAdapters(dataDir string, paster clip.Paster, ocr clip.OCR, focus clip.FocusRestorer) func(*core.Scope) {
	// Headless tests use nsgotest's simulated clipboard instead of the host OS clipboard,
	// and keep drag-export temp files isolated per test dataDir.
	return appWithOptions(dataDir, paster, ocr, focus, nil, ui.WithDragExportDir(filepath.Join(dataDir, "drag-export")))
}

func appWithOptions(dataDir string, paster clip.Paster, ocr clip.OCR, focus clip.FocusRestorer, clipReader clip.ClipboardReader, extraOpts ...ui.AppOption) func(*core.Scope) {
	return func(cx *core.Scope) {
		store, err := bbolt.Open(dataDir)
		if err != nil {
			panic(err)
		}
		cx.Cleanup(func() { _ = store.Close() })

		initialPolicy := clip.DefaultRetentionPolicy()
		policySet := false
		if saved, ok, err := store.LoadSettings(context.Background()); err == nil && ok {
			if saved.Validate() == nil {
				initialPolicy = saved.RetentionPolicy()
				policySet = saved.RetentionConfigured
			}
		}

		cb := ui.NewClipboard(cx)
		secrets := ui.NewScopeSecrets(cx)
		syncer := github.NewSyncerWithConfig(secrets, store, github.Config{
			ClientID: resolvedGitHubClientID(),
		})
		svc := clip.NewService(clip.ServiceOptions{
			Store:     store,
			Files:     platform.NewFileAccess(),
			Clipboard: cb,
			OCR:       ocr,
			Paster:    paster,
			Syncer:    syncer,
			Policy:    initialPolicy,
			PolicySet: policySet,
			Now:       cx.WallTime,
		})

		opts := append([]ui.AppOption{
			ui.WithClipboard(cb),
			ui.WithClipboardReader(clipReader),
			ui.WithPaster(paster),
			ui.WithFocusRestorer(focus),
			ui.WithOCR(ocr),
			ui.WithAppIcon(platform.NewAppIcon()),
			ui.WithSourceNameResolver(platform.ResolveAppName),
			ui.WithSettingsStore(store),
			ui.WithSecrets(secrets),
			ui.WithSyncer(syncer),
		}, extraOpts...)
		ui.NewApp(svc, opts...).Mount(cx)
	}
}
