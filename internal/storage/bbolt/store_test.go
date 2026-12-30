package bbolt

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
	"gopaste/internal/domain/clip"
)

func TestStorePersistsClipsAcrossReopen(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	store, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	textClip := clip.Clip{
		ID:        "clip-text",
		Kind:      clip.KindText,
		Hash:      clip.ComputeHash(clip.KindText, []byte("hello world")),
		Text:      "hello world",
		CreatedAt: base,
		UpdatedAt: base,
	}
	linkClip := clip.Clip{
		ID:        "clip-link",
		Kind:      clip.KindLink,
		Hash:      clip.ComputeHash(clip.KindLink, []byte("https://example.com")),
		Text:      "https://example.com",
		URL:       "https://example.com",
		CreatedAt: base.Add(time.Minute),
		UpdatedAt: base.Add(time.Minute),
	}
	pinnedClip := clip.Clip{
		ID:        "clip-pinned",
		Kind:      clip.KindText,
		Hash:      clip.ComputeHash(clip.KindText, []byte("pinned note")),
		Text:      "pinned note",
		Pinned:    true,
		CreatedAt: base.Add(-time.Hour),
		UpdatedAt: base.Add(-time.Hour),
	}

	for _, c := range []clip.Clip{textClip, linkClip, pinnedClip} {
		if err := store.Save(ctx, c); err != nil {
			t.Fatalf("Save(%s): %v", c.ID, err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if _, err := os.Stat(filepath.Join(dataDir, "gopaste.db")); err != nil {
		t.Fatalf("expected gopaste.db on disk: %v", err)
	}

	reopened, err := Open(dataDir)
	if err != nil {
		t.Fatalf("reopen Open: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	gotLink, err := reopened.Get(ctx, linkClip.ID)
	if err != nil {
		t.Fatalf("Get(link): %v", err)
	}
	if gotLink.Kind != clip.KindLink || gotLink.URL != linkClip.URL || !gotLink.UpdatedAt.Equal(linkClip.UpdatedAt) {
		t.Fatalf("got link %+v, want %+v", gotLink, linkClip)
	}

	items, err := reopened.List(ctx, clip.Filter{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	wantIDs := []string{"clip-pinned", "clip-link", "clip-text"}
	if len(items) != len(wantIDs) {
		t.Fatalf("got %d items, want %d: %+v", len(items), len(wantIDs), items)
	}
	for i, wantID := range wantIDs {
		if items[i].ID != wantID {
			t.Fatalf("item[%d].ID = %q, want %q", i, items[i].ID, wantID)
		}
	}
}

func TestServiceDeduplicationPreservesMetadataAcrossReopen(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	store, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	svc := clip.NewService(clip.ServiceOptions{
		Store: store,
		Now:   func() time.Time { return now },
	})

	first, stored, err := svc.Capture(ctx, clip.CaptureInput{Text: "repeated note"})
	if err != nil || !stored {
		t.Fatalf("first Capture: stored=%v err=%v", stored, err)
	}
	if _, err := svc.TogglePin(ctx, first.ID); err != nil {
		t.Fatalf("TogglePin: %v", err)
	}
	if _, err := svc.UpdateOCR(ctx, first.ID, "receipt #7"); err != nil {
		t.Fatalf("UpdateOCR: %v", err)
	}

	now = now.Add(time.Minute)
	_, _, err = svc.Capture(ctx, clip.CaptureInput{Text: "other note"})
	if err != nil {
		t.Fatalf("other Capture: %v", err)
	}

	now = now.Add(5 * time.Minute)
	dup, stored, err := svc.Capture(ctx, clip.CaptureInput{Text: "repeated note"})
	if err != nil || !stored {
		t.Fatalf("duplicate Capture: stored=%v err=%v", stored, err)
	}
	if dup.ID != first.ID {
		t.Fatalf("expected duplicate to reuse ID %q, got %q", first.ID, dup.ID)
	}

	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := Open(dataDir)
	if err != nil {
		t.Fatalf("reopen Open: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	items, err := reopened.List(ctx, clip.Filter{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 items without duplicates, got %d: %+v", len(items), items)
	}
	got := items[0]
	if got.ID != first.ID {
		t.Fatalf("expected promoted clip %q at index 0, got %q", first.ID, got.ID)
	}
	if !got.Pinned {
		t.Fatal("expected Pinned preserved across dedup and reopen")
	}
	if got.OCRText != "receipt #7" {
		t.Fatalf("expected OCRText preserved, got %q", got.OCRText)
	}
	if !got.UpdatedAt.Equal(now) {
		t.Fatalf("expected UpdatedAt %v, got %v", now, got.UpdatedAt)
	}
}

func TestServiceRollingRetentionPreservesPinnedAcrossReopen(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	store, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	payload := strings.Repeat("x", 256)
	// Insert pinned + 3 unpinned items with identical payload length.
	unlimitedSvc := clip.NewService(clip.ServiceOptions{
		Store:     store,
		Policy:    clip.RetentionPolicy{MaxBytes: 0},
		PolicySet: true,
		Now:       func() time.Time { return now },
	})
	pinned, _, err := unlimitedSvc.Capture(ctx, clip.CaptureInput{Text: "keep-pinned-" + payload})
	if err != nil {
		t.Fatalf("capture pinned: %v", err)
	}
	if _, err := unlimitedSvc.TogglePin(ctx, pinned.ID); err != nil {
		t.Fatalf("TogglePin: %v", err)
	}
	var pinnedSize int64
	if err := store.db.View(func(tx *bolt.Tx) error {
		pinnedSize = int64(len(tx.Bucket(bucketClips).Get([]byte(pinned.ID))))
		return nil
	}); err != nil {
		t.Fatalf("measure pinned: %v", err)
	}
	// Cap fits pinned + 1 unpinned record exactly (with small margin for JSON differences).
	svc := clip.NewService(clip.ServiceOptions{
		Store:     store,
		Policy:    clip.RetentionPolicy{MaxBytes: 2*pinnedSize + 16},
		PolicySet: true,
		Now:       func() time.Time { return now },
	})

	now = now.Add(time.Minute)
	expired, _, _ := svc.Capture(ctx, clip.CaptureInput{Text: "expired-001-" + payload})
	now = now.Add(time.Minute)
	_, _, _ = svc.Capture(ctx, clip.CaptureInput{Text: "second-0002-" + payload})
	now = now.Add(time.Minute)
	newest, _, err := svc.Capture(ctx, clip.CaptureInput{Text: "fresh-00003-" + payload})
	if err != nil {
		t.Fatalf("capture fresh: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := Open(dataDir)
	if err != nil {
		t.Fatalf("reopen Open: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	items, err := reopened.List(ctx, clip.Filter{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected pinned + fresh = 2 items, got %d: %+v", len(items), items)
	}
	if items[0].ID != pinned.ID || items[1].ID != newest.ID {
		t.Fatalf("got IDs [%q, %q], want [%q, %q]", items[0].ID, items[1].ID, pinned.ID, newest.ID)
	}
	if _, ok, err := reopened.FindByHash(ctx, expired.Hash); err != nil || ok {
		t.Fatalf("expected evicted clip hash cleared, ok=%v err=%v", ok, err)
	}
}

func TestStoreDeleteAndClearUnpinnedCleanHashIndex(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	store, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	svc := clip.NewService(clip.ServiceOptions{
		Store: store,
		Now:   func() time.Time { return now },
	})

	pinned, _, _ := svc.Capture(ctx, clip.CaptureInput{Text: "stay pinned"})
	_, _ = svc.TogglePin(ctx, pinned.ID)
	one, _, _ := svc.Capture(ctx, clip.CaptureInput{Text: "delete me"})
	two, _, _ := svc.Capture(ctx, clip.CaptureInput{Text: "clear me"})

	if err := store.Delete(ctx, one.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, ok, err := store.FindByHash(ctx, one.Hash); err != nil || ok {
		t.Fatalf("expected deleted clip hash removed, ok=%v err=%v", ok, err)
	}

	removed, err := store.ClearUnpinned(ctx)
	if err != nil {
		t.Fatalf("ClearUnpinned: %v", err)
	}
	if removed != 1 {
		t.Fatalf("expected 1 unpinned clip removed, got %d", removed)
	}
	if _, ok, err := store.FindByHash(ctx, two.Hash); err != nil || ok {
		t.Fatalf("expected cleared clip hash removed, ok=%v err=%v", ok, err)
	}

	recaptured, _, err := svc.Capture(ctx, clip.CaptureInput{Text: "delete me"})
	if err != nil {
		t.Fatalf("recapture: %v", err)
	}
	if recaptured.ID == one.ID {
		t.Fatalf("expected fresh ID after delete, got same ID %q", recaptured.ID)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := Open(dataDir)
	if err != nil {
		t.Fatalf("reopen Open: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	items, err := reopened.List(ctx, clip.Filter{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) != 2 || items[0].ID != pinned.ID || items[1].ID != recaptured.ID {
		t.Fatalf("unexpected items after reopen: %+v", items)
	}
}

func TestStoreSearchMatchesFieldsAndBilingualKindKeywords(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	store, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = store.Close() }()

	fixtures := []clip.Clip{
		{
			ID:        "c-text",
			Kind:      clip.KindText,
			Hash:      "h-text",
			Text:      "GoPaste 架构笔记 Architecture",
			Source:    "VS Code",
			CreatedAt: base,
			UpdatedAt: base,
		},
		{
			ID:        "c-link",
			Kind:      clip.KindLink,
			Hash:      "h-link",
			Text:      "https://nsgo.dev/docs/ui",
			URL:       "https://nsgo.dev/docs/ui",
			Source:    "Chrome",
			CreatedAt: base.Add(time.Minute),
			UpdatedAt: base.Add(time.Minute),
		},
		{
			ID:        "c-image",
			Kind:      clip.KindImage,
			Hash:      "h-image",
			FileName:  "invoice-2026.png",
			Source:    "Snipaste",
			OCRText:   "实付金额 298 元",
			Pinned:    true,
			CreatedAt: base.Add(-time.Hour),
			UpdatedAt: base.Add(-time.Hour),
		},
		{
			ID:        "c-video",
			Kind:      clip.KindVideo,
			Hash:      "h-video",
			FileName:  "screen-demo.mp4",
			Source:    "OBS",
			CreatedAt: base.Add(2 * time.Minute),
			UpdatedAt: base.Add(2 * time.Minute),
		},
		{
			ID:        "c-audio",
			Kind:      clip.KindAudio,
			Hash:      "h-audio",
			FileName:  "design-review.m4a",
			Source:    "录音机",
			CreatedAt: base.Add(3 * time.Minute),
			UpdatedAt: base.Add(3 * time.Minute),
		},
		{
			ID:        "c-file",
			Kind:      clip.KindFile,
			Hash:      "h-file",
			FileName:  "report.pdf",
			Source:    "Finder",
			CreatedAt: base.Add(4 * time.Minute),
			UpdatedAt: base.Add(4 * time.Minute),
		},
	}
	for _, c := range fixtures {
		if err := store.Save(ctx, c); err != nil {
			t.Fatalf("Save(%s): %v", c.ID, err)
		}
	}

	// Reopen to verify Source and KindAudio persist across restarts.
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	store, err = Open(dataDir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}

	cases := []struct {
		name    string
		query   string
		kind    clip.Kind
		wantIDs []string
	}{
		{name: "english text case-insensitive", query: "ARCHITECTURE", wantIDs: []string{"c-text"}},
		{name: "chinese text substring", query: "架构笔记", wantIDs: []string{"c-text"}},
		{name: "source english", query: "snipaste", wantIDs: []string{"c-image"}},
		{name: "source chinese", query: "录音机", wantIDs: []string{"c-audio"}},
		{name: "ocr text", query: "实付金额", wantIDs: []string{"c-image"}},
		{name: "url match", query: "nsgo.dev", wantIDs: []string{"c-link"}},
		{name: "filename match", query: "REPORT.PDF", wantIDs: []string{"c-file"}},
		{name: "kind image en", query: "IMAGE", wantIDs: []string{"c-image"}},
		{name: "kind image zh", query: "图片", wantIDs: []string{"c-image"}},
		{name: "kind audio en", query: "audio", wantIDs: []string{"c-audio"}},
		{name: "kind audio zh", query: "音频", wantIDs: []string{"c-audio"}},
		{name: "kind video en", query: "video", wantIDs: []string{"c-video"}},
		{name: "kind video zh", query: "视频", wantIDs: []string{"c-video"}},
		{name: "kind link en", query: "link", wantIDs: []string{"c-link"}},
		{name: "kind link zh", query: "链接", wantIDs: []string{"c-link"}},
		{name: "kind text en", query: "text", wantIDs: []string{"c-text"}},
		{name: "kind text zh", query: "文本", wantIDs: []string{"c-text"}},
		{name: "kind file en", query: "file", wantIDs: []string{"c-file"}},
		{name: "kind file zh", query: "文件", wantIDs: []string{"c-file"}},
		{name: "kind filter audio", kind: clip.KindAudio, wantIDs: []string{"c-audio"}},
		{name: "pinned sorted first", wantIDs: []string{"c-image", "c-file", "c-audio", "c-video", "c-link", "c-text"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := store.List(ctx, clip.Filter{Kind: tc.kind, Query: tc.query})
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			if len(got) != len(tc.wantIDs) {
				t.Fatalf("got %d clips (%+v), want %v", len(got), got, tc.wantIDs)
			}
			for i, want := range tc.wantIDs {
				if got[i].ID != want {
					t.Fatalf("got[%d].ID = %q, want %q", i, got[i].ID, want)
				}
			}
		})
	}
}

func TestStoreListUsesFuzzyRankingAndKeepsPinnedFirst(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	store, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = store.Close() }()

	fixtures := []clip.Clip{
		{ID: "loose", Kind: clip.KindText, Hash: "h-loose", Text: "a sample body string in a long paragraph", CreatedAt: base.Add(2 * time.Minute), UpdatedAt: base.Add(2 * time.Minute)},
		{ID: "camel", Kind: clip.KindText, Hash: "h-camel", Text: "SidebarShell", CreatedAt: base, UpdatedAt: base},
		{ID: "pinned", Kind: clip.KindText, Hash: "h-pinned", Text: "s_b_s helper", Pinned: true, CreatedAt: base.Add(-time.Hour), UpdatedAt: base.Add(-time.Hour)},
		{ID: "noise", Kind: clip.KindText, Hash: "h-noise", Text: "completely unrelated", CreatedAt: base.Add(3 * time.Minute), UpdatedAt: base.Add(3 * time.Minute)},
	}
	for _, c := range fixtures {
		if err := store.Save(ctx, c); err != nil {
			t.Fatalf("Save(%s): %v", c.ID, err)
		}
	}

	got, err := store.List(ctx, clip.Filter{Query: "sbs"})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	wantIDs := []string{"pinned", "camel", "loose"}
	if len(got) != len(wantIDs) {
		t.Fatalf("got %d clips (%+v), want %v", len(got), got, wantIDs)
	}
	for i, want := range wantIDs {
		if got[i].ID != want {
			t.Fatalf("got[%d].ID = %q, want %q", i, got[i].ID, want)
		}
	}
}

type stubMatcher struct {
	called bool
	query  string
}

func (m *stubMatcher) FilterAndSort(clips []clip.Clip, query string) []clip.Clip {
	m.called = true
	m.query = query
	if len(clips) == 0 {
		return nil
	}
	return clips[:1]
}

func TestStoreSetMatcherReplacesDefaultSearchEngine(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = store.Close() }()

	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	if err := store.Save(ctx, clip.Clip{ID: "a", Kind: clip.KindText, Hash: "ha", Text: "alpha", CreatedAt: base, UpdatedAt: base}); err != nil {
		t.Fatalf("Save(a): %v", err)
	}
	if err := store.Save(ctx, clip.Clip{ID: "b", Kind: clip.KindText, Hash: "hb", Text: "beta", CreatedAt: base.Add(time.Minute), UpdatedAt: base.Add(time.Minute)}); err != nil {
		t.Fatalf("Save(b): %v", err)
	}

	stub := &stubMatcher{}
	store.SetMatcher(stub)
	got, err := store.List(ctx, clip.Filter{Query: "anything"})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if !stub.called || stub.query != "anything" || len(got) != 1 {
		t.Fatalf("expected custom matcher invoked with query 'anything' returning 1 clip, called=%v query=%q len=%d", stub.called, stub.query, len(got))
	}

	// Passing nil restores clip.DefaultMatcher.
	store.SetMatcher(nil)
	got, err = store.List(ctx, clip.Filter{Query: "beta"})
	if err != nil {
		t.Fatalf("List after restore: %v", err)
	}
	if len(got) != 1 || got[0].ID != "b" {
		t.Fatalf("expected restored DefaultMatcher to return [b], got %+v", got)
	}
}

func TestStorePersistsUploadedAtAcrossReopen(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	base := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	uploaded := base.Add(15 * time.Minute)

	store, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	c := clip.Clip{
		ID:         "vid-1",
		Kind:       clip.KindVideo,
		Hash:       "h-vid-1",
		FilePath:   "/tmp/demo.mp4",
		FileName:   "demo.mp4",
		CreatedAt:  base,
		UpdatedAt:  base,
		UploadedAt: uploaded,
	}
	if err := store.Save(ctx, c); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := Open(dataDir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	got, err := reopened.Get(ctx, c.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !got.UploadedAt.Equal(uploaded) {
		t.Fatalf("UploadedAt = %v, want %v", got.UploadedAt, uploaded)
	}

	// Zero UploadedAt stays zero across save/reopen.
	cZero := clip.Clip{
		ID:        "vid-zero",
		Kind:      clip.KindVideo,
		Hash:      "h-vid-zero",
		FilePath:  "/tmp/zero.mp4",
		FileName:  "zero.mp4",
		CreatedAt: base,
		UpdatedAt: base,
	}
	if err := reopened.Save(ctx, cZero); err != nil {
		t.Fatalf("Save zero: %v", err)
	}
	gotZero, err := reopened.Get(ctx, cZero.ID)
	if err != nil {
		t.Fatalf("Get zero: %v", err)
	}
	if !gotZero.UploadedAt.IsZero() {
		t.Fatalf("expected zero UploadedAt, got %v", gotZero.UploadedAt)
	}
}
