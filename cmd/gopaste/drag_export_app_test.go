package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"gopaste/internal/domain/clip"
	"gopaste/internal/platform"
	"gopaste/internal/storage/bbolt"
	"gopaste/internal/ui"
)

func appWithSeededDragExport(t *testing.T, dataDir, exportDir string, seeds []clip.Clip) func(*core.Scope) {
	t.Helper()
	store, err := bbolt.Open(dataDir)
	if err != nil {
		t.Fatalf("bbolt.Open: %v", err)
	}
	ctx := context.Background()
	for _, c := range seeds {
		if err := store.Save(ctx, c); err != nil {
			_ = store.Close()
			t.Fatalf("store.Save(%s): %v", c.ID, err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatalf("store.Close: %v", err)
	}
	return func(cx *core.Scope) {
		s, err := bbolt.Open(dataDir)
		if err != nil {
			panic(err)
		}
		cx.Cleanup(func() { _ = s.Close() })

		cb := ui.NewClipboard(cx)
		svc := clip.NewService(clip.ServiceOptions{
			Store:     s,
			Files:     platform.NewFileAccess(),
			Clipboard: cb,
			OCR:       platform.NewOCR(),
			Paster:    platform.NewPaster(),
			Now:       cx.WallTime,
		})
		ui.NewApp(svc,
			ui.WithDataDir(dataDir),
			ui.WithClipboard(cb),
			ui.WithSettingsStore(s),
			ui.WithDragExportDir(exportDir),
		).Mount(cx)
	}
}

func TestDragExportStartupWipesOrphans(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	exportDir := filepath.Join(t.TempDir(), "gopaste-drag-export")
	if err := os.MkdirAll(exportDir, 0o700); err != nil {
		t.Fatalf("MkdirAll(%q): %v", exportDir, err)
	}
	orphan := filepath.Join(exportDir, "orphan-deadbeef.txt")
	if err := os.WriteFile(orphan, []byte("old session secret"), 0o600); err != nil {
		t.Fatalf("write orphan: %v", err)
	}

	now := time.Now().UTC()
	seed := []clip.Clip{{
		ID:        "live-1",
		Kind:      clip.KindText,
		Text:      "live clip",
		Hash:      clip.ComputeHash(clip.KindText, []byte("live clip")),
		CreatedAt: now,
		UpdatedAt: now,
	}}

	app := nsgotest.StartApp(t, appWithSeededDragExport(t, dataDir, exportDir, seed), desktopEnv(core.OSWindows))
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatalf("expected orphan %q removed on startup, err=%v", orphan, err)
	}

	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")
	got := panel.DragFilesOut("id:clip-row-0", core.DragCopied)
	if len(got) != 1 || filepath.Dir(got[0]) != exportDir {
		t.Fatalf("DragFilesOut(clip-row-0) = %v, want file under %q", got, exportDir)
	}
}

func TestDragExportDeletePruneAndClearAllLifecycle(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	exportDir := filepath.Join(t.TempDir(), "gopaste-drag-export")

	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	base := now.Add(-2 * time.Hour)
	seeds := make([]clip.Clip, 0, 52)
	for i := range 52 {
		text := fmt.Sprintf("clip-entry-%02d", i)
		ts := base.Add(time.Duration(i) * time.Minute)
		seeds = append(seeds, clip.Clip{
			ID:        fmt.Sprintf("id-%02d", i),
			Kind:      clip.KindText,
			Text:      text,
			Hash:      clip.ComputeHash(clip.KindText, []byte(text)),
			CreatedAt: ts,
			UpdatedAt: ts,
		})
	}

	// Make id-00 older than 30 days so graded delete removes it and its export file.
	seeds[0].CreatedAt = now.Add(-35 * 24 * time.Hour)
	seeds[0].UpdatedAt = now.Add(-35 * 24 * time.Hour)

	app := nsgotest.StartApp(t, appWithSeededDragExport(t, dataDir, exportDir, seeds), desktopEnv(core.OSWindows), nsgotest.WallTime(now))
	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")

	// Materialize export file for the newest clip (id-51 at row 0).
	newestPath := panel.DragFilesOut("id:clip-row-0", core.DragCopied)
	if len(newestPath) != 1 {
		t.Fatalf("expected export file for row 0, got %v", newestPath)
	}
	if _, err := os.Stat(newestPath[0]); err != nil {
		t.Fatalf("expected exported file %q to exist: %v", newestPath[0], err)
	}

	// Delete row 0 -> its exported file must be removed immediately.
	panel.Press("id:delete-btn")
	app.Settle()
	if _, err := os.Stat(newestPath[0]); !os.IsNotExist(err) {
		t.Fatalf("expected deleted clip export %q removed, err=%v", newestPath[0], err)
	}

	// Scroll / search to materialize export file for the oldest clip (id-00),
	// then reset search and delete older than 30 days -> drops id-00 and its export file.
	panel.Type("id:search-input", "clip-entry-00")
	app.Settle()
	oldestPath := panel.DragFilesOut("id:clip-row-0", core.DragCopied)
	if len(oldestPath) != 1 {
		t.Fatalf("expected export file for id-00, got %v", oldestPath)
	}
	if _, err := os.Stat(oldestPath[0]); err != nil {
		t.Fatalf("expected exported file %q to exist: %v", oldestPath[0], err)
	}
	panel.Press("id:search-clear")
	app.Settle()

	win := openSettingsFromTray(t, app)
	win.Press("id:settings-delete-menu-btn")
	win.Press("id:delete-range-30d")
	win.Press("id:delete-confirm-btn")
	app.Settle()
	if _, err := os.Stat(oldestPath[0]); !os.IsNotExist(err) {
		t.Fatalf("expected pruned clip export %q removed, err=%v", oldestPath[0], err)
	}

	// Materialize a file and confirm Delete -> All wipes exportDir contents.
	app.HotKey("alt+v")
	panel = app.Surface("id:main-panel")
	livePath := panel.DragFilesOut("id:clip-row-0", core.DragCopied)
	if len(livePath) != 1 {
		t.Fatalf("expected export file for live row 0, got %v", livePath)
	}
	extra := filepath.Join(exportDir, "leftover-99999999.txt")
	if err := os.WriteFile(extra, []byte("leftover"), 0o600); err != nil {
		t.Fatalf("write extra: %v", err)
	}

	win.Press("id:settings-delete-menu-btn")
	win.Press("id:delete-range-all")
	app.Settle()
	win.Press("id:delete-confirm-btn")
	app.Settle()

	entries, err := os.ReadDir(exportDir)
	if err != nil {
		t.Fatalf("ReadDir(%q): %v", exportDir, err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected exportDir empty after Clear All History, got %v", entries)
	}
}

func TestRecycledClipRowDragFilesTracksSearchAndKindSwitch(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	exportDir := filepath.Join(t.TempDir(), "gopaste-drag-export")
	base := time.Now().UTC().Add(-10 * time.Minute)
	seeds := []clip.Clip{
		{
			ID:        "txt-beta",
			Kind:      clip.KindText,
			Text:      "beta-second-text",
			Hash:      clip.ComputeHash(clip.KindText, []byte("beta-second-text")),
			CreatedAt: base,
			UpdatedAt: base,
		},
		{
			ID:        "txt-alpha",
			Kind:      clip.KindText,
			Text:      "alpha-first-text",
			Hash:      clip.ComputeHash(clip.KindText, []byte("alpha-first-text")),
			CreatedAt: base.Add(time.Minute),
			UpdatedAt: base.Add(time.Minute),
		},
		{
			ID:        "link-top",
			Kind:      clip.KindLink,
			URL:       "https://example.com/gamma",
			Text:      "https://example.com/gamma",
			Hash:      clip.ComputeHash(clip.KindLink, []byte("https://example.com/gamma")),
			CreatedAt: base.Add(2 * time.Minute),
			UpdatedAt: base.Add(2 * time.Minute),
		},
	}

	app := nsgotest.StartApp(t, appWithSeededDragExport(t, dataDir, exportDir, seeds), desktopEnv(core.OSWindows))
	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")

	assertRow0Contains := func(label, wantSubstr string) {
		t.Helper()
		got := panel.Find("id:clip-row-0").Props.DragFileList()
		if len(got) != 1 {
			t.Fatalf("%s: clip-row-0 DragFileList() = %v, want 1 file", label, got)
		}
		data, err := os.ReadFile(got[0])
		if err != nil {
			t.Fatalf("%s: ReadFile(%q): %v", label, got[0], err)
		}
		if string(data) != wantSubstr {
			t.Fatalf("%s: row 0 drag file %q content = %q, want %q", label, got[0], string(data), wantSubstr)
		}
	}

	// Initially row 0 is the newest Link clip.
	assertRow0Contains("initial all", "[InternetShortcut]\r\nURL=https://example.com/gamma\r\n")

	// Kind switch to Text replaces row 0 with txt-alpha.
	panel.Press("id:filter-text")
	app.Settle()
	assertRow0Contains("filter-text alpha", "alpha-first-text")

	// Filter down to only txt-alpha at row 0 so txt-beta's cell is pooled.
	panel.Type("id:search-input", "alpha-first-text")
	app.Settle()
	assertRow0Contains("search alpha only", "alpha-first-text")

	// Replace the search query in place via select-all + paste so [txt-alpha]
	// transitions directly to [txt-beta] at index 0 in the same recycled cell.
	panel.Press("id:search-input")
	panel.Select("id:search-input", 0, len("alpha-first-text"))
	panel.Paste("id:search-input", core.PasteEvent{Text: "beta-second-text"})
	app.Settle()
	assertRow0Contains("search beta in recycled index-0 cell", "beta-second-text")

	// Also test kind switch back to All when top is Link.
	panel.Press("id:search-clear")
	app.Settle()
	panel.Press("id:filter-all")
	app.Settle()
	assertRow0Contains("filter-all restores link", "[InternetShortcut]\r\nURL=https://example.com/gamma\r\n")
}
