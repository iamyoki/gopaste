package ui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"gopaste/internal/domain/clip"
)

func TestDragExportUsesDedicatedOSTempDirAndPermissions(t *testing.T) {
	defaultMedia := &mediaThumbs{}
	wantDefault := filepath.Join(os.TempDir(), "gopaste-drag-export")
	if got := defaultMedia.exportDir(); got != wantDefault {
		t.Fatalf("default exportDir() = %q, want %q", got, wantDefault)
	}

	parent := t.TempDir()
	customDir := filepath.Join(parent, "gopaste-drag-export")
	m := &mediaThumbs{dragExportDir: customDir}

	c := clip.Clip{
		ID:   "clip-1",
		Kind: clip.KindText,
		Text: "hello drag export",
		Hash: "abcdef1234567890",
	}
	path := m.exportDragFile(c)
	if path == "" {
		t.Fatal("exportDragFile returned empty path")
	}
	if filepath.Dir(path) != customDir {
		t.Fatalf("export path dir = %q, want %q", filepath.Dir(path), customDir)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", path, err)
	}
	if !strings.Contains(string(data), "hello drag export") {
		t.Fatalf("exported content = %q, want %q", string(data), "hello drag export")
	}

	if runtime.GOOS != "windows" {
		dirInfo, err := os.Stat(customDir)
		if err != nil {
			t.Fatalf("Stat(%q): %v", customDir, err)
		}
		if perm := dirInfo.Mode().Perm(); perm != 0o700 {
			t.Fatalf("export dir perm = %04o, want 0700", perm)
		}
		fileInfo, err := os.Stat(path)
		if err != nil {
			t.Fatalf("Stat(%q): %v", path, err)
		}
		if perm := fileInfo.Mode().Perm(); perm != 0o600 {
			t.Fatalf("export file perm = %04o, want 0600", perm)
		}
	}
}

func TestDragExportRematerializesDeletedCacheFile(t *testing.T) {
	m := &mediaThumbs{dragExportDir: filepath.Join(t.TempDir(), "gopaste-drag-export")}
	c := clip.Clip{
		ID:   "clip-recover",
		Kind: clip.KindText,
		Text: "recover me if deleted",
		Hash: "1122334455667788",
	}

	first := m.exportDragFile(c)
	if first == "" {
		t.Fatal("first exportDragFile returned empty path")
	}
	if err := os.Remove(first); err != nil {
		t.Fatalf("remove %q: %v", first, err)
	}

	second := m.exportDragFile(c)
	if second == "" {
		t.Fatal("second exportDragFile returned empty path after external delete")
	}
	data, err := os.ReadFile(second)
	if err != nil {
		t.Fatalf("re-materialized file %q missing: %v", second, err)
	}
	if string(data) != c.Text {
		t.Fatalf("re-materialized content = %q, want %q", string(data), c.Text)
	}
}

func TestDragExportLifecycleCleanup(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "gopaste-drag-export")
	m := &mediaThumbs{dragExportDir: dir}

	// Clearing before the directory exists is a safe no-op.
	m.clearDragExports()

	c1 := clip.Clip{ID: "c1", Kind: clip.KindText, Text: "first clip", Hash: "aaaa1111bbbb2222"}
	c2 := clip.Clip{ID: "c2", Kind: clip.KindText, Text: "second clip", Hash: "cccc3333dddd4444"}
	c3 := clip.Clip{ID: "c3", Kind: clip.KindLink, URL: "https://example.com/three", Text: "https://example.com/three", Hash: "eeee5555ffff6666"}
	// Same content/hash as c2 under a distinct ID to verify shared-path ref counting.
	c2Dup := clip.Clip{ID: "c2-dup", Kind: clip.KindText, Text: "second clip", Hash: "cccc3333dddd4444"}

	p1 := m.exportDragFile(c1)
	p2 := m.exportDragFile(c2)
	p2Dup := m.exportDragFile(c2Dup)
	p3 := m.exportDragFile(c3)
	if p2 != p2Dup {
		t.Fatalf("expected identical content clips to share export path: %q vs %q", p2, p2Dup)
	}

	// Deleting c1 removes only c1's file and cache entry.
	m.removeDragExportsForClip(c1.ID)
	if _, err := os.Stat(p1); !os.IsNotExist(err) {
		t.Fatalf("expected %q removed after removeDragExportsForClip(c1), err=%v", p1, err)
	}
	if _, err := os.Stat(p2); err != nil {
		t.Fatalf("expected %q kept after deleting c1, err=%v", p2, err)
	}
	if len(m.dragExports) != 3 {
		t.Fatalf("dragExports len = %d, want 3", len(m.dragExports))
	}

	// Deleting c2 evicts its entry while keeping shared p2 because c2Dup is still live.
	m.removeDragExportsForClip(c2.ID)
	if _, err := os.Stat(p2); err != nil {
		t.Fatalf("expected shared %q kept while c2Dup remains live, err=%v", p2, err)
	}
	if len(m.dragExports) != 2 {
		t.Fatalf("dragExports len = %d, want 2", len(m.dragExports))
	}

	// Pruning to only c3 removes c2Dup and its now-unreferenced file p2.
	m.pruneDragExports([]clip.Clip{c3})
	if _, err := os.Stat(p2); !os.IsNotExist(err) {
		t.Fatalf("expected %q removed after pruning c2Dup, err=%v", p2, err)
	}
	if _, err := os.Stat(p3); err != nil {
		t.Fatalf("expected live %q kept after prune, err=%v", p3, err)
	}
	if len(m.dragExports) != 1 {
		t.Fatalf("dragExports len = %d, want 1", len(m.dragExports))
	}

	// Clear wipes both cached files and any orphaned external file in the export dir.
	orphan := filepath.Join(dir, "orphan-00000000.txt")
	if err := os.WriteFile(orphan, []byte("stale"), 0o600); err != nil {
		t.Fatalf("write orphan: %v", err)
	}
	m.clearDragExports()
	if len(m.dragExports) != 0 {
		t.Fatalf("expected empty dragExports after clear, got %d", len(m.dragExports))
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(%q): %v", dir, err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected empty export dir after clear, got %v", entries)
	}
}
