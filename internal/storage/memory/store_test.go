package memory

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"gopaste/internal/domain/clip"
)

func TestStoreCRUDAndDedup(t *testing.T) {
	ctx := context.Background()
	s := NewStore()
	defer func() { _ = s.Close() }()

	base := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	c1 := clip.Clip{
		ID:        "c1",
		Kind:      clip.KindText,
		Hash:      clip.ComputeHash(clip.KindText, []byte("hello world")),
		Text:      "hello world",
		OCRBlocks: []clip.OCRBlock{{Text: "hello", X: 0.1, Y: 0.2, Width: 0.3, Height: 0.1}},
		CreatedAt: base,
		UpdatedAt: base,
	}
	if err := s.Save(ctx, c1); err != nil {
		t.Fatalf("Save c1: %v", err)
	}

	// Mutating caller slice must not affect stored record.
	c1.OCRBlocks[0].Text = "mutated"

	got, err := s.Get(ctx, "c1")
	if err != nil {
		t.Fatalf("Get c1: %v", err)
	}
	if got.OCRBlocks[0].Text != "hello" {
		t.Fatalf("OCRBlocks leaked mutation: got %q", got.OCRBlocks[0].Text)
	}

	found, ok, err := s.FindByHash(ctx, c1.Hash)
	if err != nil || !ok || found.ID != "c1" {
		t.Fatalf("FindByHash: got (%v, %v, %v)", found.ID, ok, err)
	}

	// Updating hash re-indexes FindByHash.
	c1Updated := got
	c1Updated.Hash = clip.ComputeHash(clip.KindText, []byte("updated"))
	c1Updated.Text = "updated"
	c1Updated.UpdatedAt = base.Add(time.Minute)
	if err := s.Save(ctx, c1Updated); err != nil {
		t.Fatalf("Save c1Updated: %v", err)
	}
	if _, ok, _ := s.FindByHash(ctx, c1.Hash); ok {
		t.Fatal("old hash should have been removed from index")
	}
	if found2, ok, _ := s.FindByHash(ctx, c1Updated.Hash); !ok || found2.ID != "c1" {
		t.Fatalf("FindByHash updated: got (%v, %v)", found2.ID, ok)
	}

	if _, err := s.Get(ctx, "missing"); !errors.Is(err, clip.ErrNotFound) {
		t.Fatalf("Get missing: want ErrNotFound, got %v", err)
	}
}

func TestStoreListFilterAndMatcher(t *testing.T) {
	ctx := context.Background()
	s := NewStore()
	defer func() { _ = s.Close() }()

	base := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	items := []clip.Clip{
		{ID: "t1", Kind: clip.KindText, Hash: "h1", Text: "alpha note", CreatedAt: base, UpdatedAt: base},
		{ID: "t2", Kind: clip.KindText, Hash: "h2", Text: "beta note", Pinned: true, CreatedAt: base, UpdatedAt: base.Add(-time.Hour)},
		{ID: "l1", Kind: clip.KindLink, Hash: "h3", Text: "https://example.com/alpha", URL: "https://example.com/alpha", CreatedAt: base, UpdatedAt: base.Add(time.Minute)},
	}
	for _, c := range items {
		if err := s.Save(ctx, c); err != nil {
			t.Fatalf("Save %s: %v", c.ID, err)
		}
	}

	all, err := s.List(ctx, clip.Filter{})
	if err != nil {
		t.Fatalf("List all: %v", err)
	}
	if len(all) != 3 || all[0].ID != "t2" || all[1].ID != "l1" || all[2].ID != "t1" {
		t.Fatalf("unexpected order: %+v", all)
	}

	links, err := s.List(ctx, clip.Filter{Kind: clip.KindLink})
	if err != nil || len(links) != 1 || links[0].ID != "l1" {
		t.Fatalf("List links: got %+v, err=%v", links, err)
	}

	hits, err := s.List(ctx, clip.Filter{Query: "alpha"})
	if err != nil || len(hits) != 2 {
		t.Fatalf("List query alpha: got %d (%v)", len(hits), err)
	}
}

func TestStoreMediaSaveReadFindAndCopyIsolation(t *testing.T) {
	s := NewStore()
	defer func() { _ = s.Close() }()

	png := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 1, 2, 3, 4}
	hash := strings.Repeat("aB", 32)
	inputCopy := append([]byte(nil), png...)

	path, err := s.SaveMedia(hash, inputCopy)
	if err != nil {
		t.Fatalf("SaveMedia: %v", err)
	}
	wantPrefix := "mem://" + strings.ToLower(hash)
	if !strings.HasPrefix(path, wantPrefix) || !strings.HasSuffix(path, ".png") {
		t.Fatalf("unexpected mem path: %q", path)
	}

	// Mutating input slice after SaveMedia must not corrupt stored bytes.
	inputCopy[8] = 0xff

	got, err := s.ReadMedia(path)
	if err != nil {
		t.Fatalf("ReadMedia: %v", err)
	}
	if !bytes.Equal(got, png) {
		t.Fatalf("ReadMedia mismatch: got %v, want %v", got, png)
	}
	// Mutating returned slice must not corrupt stored bytes.
	got[8] = 0xee
	got2, err := s.ReadMedia(path)
	if err != nil || !bytes.Equal(got2, png) {
		t.Fatalf("ReadMedia copy isolation failed: %v, err=%v", got2, err)
	}

	foundPath, ok := s.FindMedia(hash)
	if !ok || foundPath != path {
		t.Fatalf("FindMedia: got (%q, %v), want (%q, true)", foundPath, ok, path)
	}

	if _, ok := s.FindMedia("deadbeef"); ok {
		t.Fatal("FindMedia should return false for missing hash")
	}
	if _, err := s.SaveMedia("not-hex!", png); err == nil {
		t.Fatal("SaveMedia should reject non-hex hash")
	}
	if _, err := s.ReadMedia("mem://missing.png"); err == nil {
		t.Fatal("ReadMedia should fail for missing key")
	}
}

func TestStorePruneAndStorageUsageRespectsPinned(t *testing.T) {
	ctx := context.Background()
	s := NewStore()
	defer func() { _ = s.Close() }()

	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	hashOld := strings.Repeat("1", 64)
	hashPinned := strings.Repeat("2", 64)
	blobOld := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, bytes.Repeat([]byte("a"), 2000)...)
	blobPinned := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, bytes.Repeat([]byte("b"), 2000)...)

	mpOld, err := s.SaveMedia(hashOld, blobOld)
	if err != nil {
		t.Fatalf("SaveMedia old: %v", err)
	}
	mpPinned, err := s.SaveMedia(hashPinned, blobPinned)
	if err != nil {
		t.Fatalf("SaveMedia pinned: %v", err)
	}

	oldClip := clip.Clip{
		ID:        "old-img",
		Kind:      clip.KindImage,
		Hash:      hashOld,
		MediaPath: mpOld,
		CreatedAt: now.Add(-2 * time.Hour),
		UpdatedAt: now.Add(-2 * time.Hour),
	}
	pinnedClip := clip.Clip{
		ID:        "pinned-img",
		Kind:      clip.KindImage,
		Hash:      hashPinned,
		MediaPath: mpPinned,
		Pinned:    true,
		CreatedAt: now.Add(-3 * time.Hour),
		UpdatedAt: now.Add(-3 * time.Hour),
	}
	if err := s.Save(ctx, oldClip); err != nil {
		t.Fatalf("Save old: %v", err)
	}
	if err := s.Save(ctx, pinnedClip); err != nil {
		t.Fatalf("Save pinned: %v", err)
	}

	stats, err := s.StorageUsage(ctx)
	if err != nil {
		t.Fatalf("StorageUsage: %v", err)
	}
	if stats.PinnedCount != 1 || stats.UnpinnedCount != 1 {
		t.Fatalf("unexpected counts: %+v", stats)
	}
	wantMedia := int64(len(blobOld) + len(blobPinned))
	if stats.MediaBytes != wantMedia || stats.DBBytes <= 0 || stats.TotalBytes != stats.DBBytes+stats.MediaBytes {
		t.Fatalf("unexpected storage bytes: %+v (wantMedia=%d)", stats, wantMedia)
	}

	// Cap smaller than total, should evict oldClip and its media, keeping pinnedClip.
	removed, err := s.Prune(ctx, clip.RetentionPolicy{MaxBytes: 1000}, now)
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if removed != 1 {
		t.Fatalf("Prune removed=%d, want 1", removed)
	}
	if _, err := s.Get(ctx, "old-img"); !errors.Is(err, clip.ErrNotFound) {
		t.Fatalf("old-img should be pruned, got err=%v", err)
	}
	if _, err := s.Get(ctx, "pinned-img"); err != nil {
		t.Fatalf("pinned-img must survive prune, got err=%v", err)
	}
	if _, err := s.ReadMedia(mpOld); err == nil {
		t.Fatal("unreferenced old media must be dropped on prune")
	}
	if _, err := s.ReadMedia(mpPinned); err != nil {
		t.Fatalf("pinned media must remain: %v", err)
	}
	tb, err := s.ListTombstones(ctx)
	if err != nil {
		t.Fatalf("ListTombstones: %v", err)
	}
	if _, ok := tb[hashOld]; !ok {
		t.Fatal("pruned clip should record tombstone")
	}
}

func TestStoreDeleteByRangeAndTombstones(t *testing.T) {
	ctx := context.Background()
	s := NewStore()
	defer func() { _ = s.Close() }()

	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	hash30m := strings.Repeat("3", 64)
	blob30m := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 7, 8}
	mp30m, err := s.SaveMedia(hash30m, blob30m)
	if err != nil {
		t.Fatalf("SaveMedia: %v", err)
	}

	seeds := []clip.Clip{
		{ID: "recent", Kind: clip.KindImage, Hash: hash30m, MediaPath: mp30m, UpdatedAt: now.Add(-30 * time.Minute)},
		{ID: "pinned-recent", Kind: clip.KindText, Hash: "hp", Text: "keep me", Pinned: true, UpdatedAt: now.Add(-15 * time.Minute)},
		{ID: "old", Kind: clip.KindText, Hash: "ho", Text: "ancient", UpdatedAt: now.Add(-40 * 24 * time.Hour)},
	}
	for _, c := range seeds {
		if err := s.Save(ctx, c); err != nil {
			t.Fatalf("Save %s: %v", c.ID, err)
		}
	}

	removed, err := s.DeleteByRange(ctx, clip.DeleteRangeLastHour, now)
	if err != nil || removed != 1 {
		t.Fatalf("DeleteByRange LastHour: got (%d, %v), want (1, nil)", removed, err)
	}
	if _, err := s.ReadMedia(mp30m); err == nil {
		t.Fatal("media for deleted clip should be removed")
	}
	if _, err := s.Get(ctx, "pinned-recent"); err != nil {
		t.Fatalf("pinned clip must survive time-range delete: %v", err)
	}

	removedAll, err := s.DeleteByRange(ctx, clip.DeleteRangeAll, now)
	if err != nil || removedAll != 2 {
		t.Fatalf("DeleteByRange All: got (%d, %v), want (2, nil)", removedAll, err)
	}
	list, err := s.List(ctx, clip.Filter{})
	if err != nil || len(list) != 0 {
		t.Fatalf("expected empty store after DeleteRangeAll, got %+v (%v)", list, err)
	}

	tb, err := s.ListTombstones(ctx)
	if err != nil || len(tb) != 3 {
		t.Fatalf("expected 3 tombstones, got %v (err=%v)", tb, err)
	}

	// PutTombstones keeps newest timestamp; DeleteTombstone removes entry.
	older := now.Add(-time.Hour)
	if err := s.PutTombstones(ctx, map[string]time.Time{"hp": older}); err != nil {
		t.Fatalf("PutTombstones: %v", err)
	}
	tb2, _ := s.ListTombstones(ctx)
	if !tb2["hp"].Equal(now) {
		t.Fatalf("PutTombstones overwrote newer timestamp: got %v, want %v", tb2["hp"], now)
	}
	if err := s.DeleteTombstone(ctx, "hp"); err != nil {
		t.Fatalf("DeleteTombstone: %v", err)
	}
	tb3, _ := s.ListTombstones(ctx)
	if _, ok := tb3["hp"]; ok {
		t.Fatal("DeleteTombstone should have removed hp")
	}
}

func TestStoreCloseClearsMaps(t *testing.T) {
	ctx := context.Background()
	s := NewStore()
	hash := strings.Repeat("f", 64)
	mp, err := s.SaveMedia(hash, []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 1})
	if err != nil {
		t.Fatalf("SaveMedia: %v", err)
	}
	if err := s.Save(ctx, clip.Clip{ID: "x", Kind: clip.KindImage, Hash: hash, MediaPath: mp, UpdatedAt: time.Now()}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	_ = s.PutTombstones(ctx, map[string]time.Time{"old": time.Now()})

	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if len(s.clips) != 0 || len(s.hashes) != 0 || len(s.media) != 0 || len(s.tombstones) != 0 {
		t.Fatalf("Close did not clear maps: clips=%d hashes=%d media=%d tombstones=%d", len(s.clips), len(s.hashes), len(s.media), len(s.tombstones))
	}
	if _, err := s.Get(ctx, "x"); err == nil {
		t.Fatal("Get after Close should fail")
	}
	if _, err := s.ReadMedia(mp); err == nil {
		t.Fatal("ReadMedia after Close should fail")
	}
}
