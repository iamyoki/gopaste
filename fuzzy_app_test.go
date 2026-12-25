package main

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"gopaste/internal/domain/clip"
)

func TestFuzzySearchMatchesAbbreviationAndRanksPinnedAndExact(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	now := time.Now().UTC()
	seeds := []clip.Clip{
		{ID: "loose", Kind: clip.KindText, Hash: "h-loose", Text: "a sample body string in a long paragraph", CreatedAt: now, UpdatedAt: now},
		{ID: "camel", Kind: clip.KindText, Hash: "h-camel", Text: "SidebarShell", CreatedAt: now.Add(-time.Minute), UpdatedAt: now.Add(-time.Minute)},
		{ID: "exact", Kind: clip.KindText, Hash: "h-exact", Text: "sbs", CreatedAt: now.Add(-2 * time.Minute), UpdatedAt: now.Add(-2 * time.Minute)},
		{ID: "pinned", Kind: clip.KindText, Hash: "h-pinned", Text: "s_b_s pinned helper", Pinned: true, CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-time.Hour)},
		{ID: "noise", Kind: clip.KindText, Hash: "h-noise", Text: "completely unrelated entry", CreatedAt: now.Add(time.Minute), UpdatedAt: now.Add(time.Minute)},
	}

	app := nsgotest.StartApp(t, appWithSeededStore(t, dataDir, seeds), desktopEnv(core.OSWindows))
	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")

	panel.Type("id:search-input", "sbs")

	if !panel.Exists("id:clip-row-0 >> text:s_b_s pinned helper") {
		t.Fatalf("expected pinned clip first at clip-row-0, texts=%v", panel.Texts())
	}
	if !panel.Exists("id:clip-row-1 >> text:sbs") {
		t.Fatalf("expected exact match 'sbs' at clip-row-1, texts=%v", panel.Texts())
	}
	if !panel.Exists("id:clip-row-2 >> text:SidebarShell") {
		t.Fatalf("expected camelCase fuzzy hit 'SidebarShell' at clip-row-2, texts=%v", panel.Texts())
	}
	if !panel.Exists("id:clip-row-3 >> text:a sample body string") {
		t.Fatalf("expected loose fuzzy hit at clip-row-3, texts=%v", panel.Texts())
	}
	if panel.Exists("id:clip-row-4") {
		t.Fatalf("expected unrelated clip filtered out, texts=%v", panel.Texts())
	}
}
