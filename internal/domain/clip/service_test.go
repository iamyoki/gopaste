package clip

import (
	"context"
	"sort"
	"strings"
	"testing"
	"time"
)

type fakeStore struct {
	items map[string]Clip
}

func newFakeStore() *fakeStore {
	return &fakeStore{items: make(map[string]Clip)}
}

func (f *fakeStore) Save(_ context.Context, c Clip) error {
	f.items[c.ID] = c
	return nil
}

func (f *fakeStore) FindByHash(_ context.Context, hash string) (Clip, bool, error) {
	for _, c := range f.items {
		if c.Hash == hash {
			return c, true, nil
		}
	}
	return Clip{}, false, nil
}

func (f *fakeStore) Get(_ context.Context, id string) (Clip, error) {
	c, ok := f.items[id]
	if !ok {
		return Clip{}, ErrNotFound
	}
	return c, nil
}

func (f *fakeStore) List(_ context.Context, filter Filter) ([]Clip, error) {
	q := strings.ToLower(strings.TrimSpace(filter.Query))
	var out []Clip
	for _, c := range f.items {
		if filter.Kind != "" && c.Kind != filter.Kind {
			continue
		}
		if q != "" && !matches(c, q) {
			continue
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out, nil
}

func matches(c Clip, q string) bool {
	return strings.Contains(strings.ToLower(c.Text), q) ||
		strings.Contains(strings.ToLower(c.URL), q) ||
		strings.Contains(strings.ToLower(c.FileName), q) ||
		strings.Contains(strings.ToLower(c.OCRText), q)
}

func (f *fakeStore) Delete(_ context.Context, id string) error {
	delete(f.items, id)
	return nil
}

func (f *fakeStore) ClearUnpinned(_ context.Context) (int, error) {
	var removed int
	for id, c := range f.items {
		if !c.Pinned {
			delete(f.items, id)
			removed++
		}
	}
	return removed, nil
}

func (f *fakeStore) Prune(_ context.Context, policy RetentionPolicy, now time.Time) (int, error) {
	var unpinned []Clip
	var removed int
	for id, c := range f.items {
		if c.Pinned {
			continue
		}
		if policy.MaxAge > 0 && now.Sub(c.UpdatedAt) > policy.MaxAge {
			delete(f.items, id)
			removed++
			continue
		}
		unpinned = append(unpinned, c)
	}
	if policy.MaxItems > 0 && len(unpinned) > policy.MaxItems {
		sort.Slice(unpinned, func(i, j int) bool {
			return unpinned[i].UpdatedAt.After(unpinned[j].UpdatedAt)
		})
		for _, c := range unpinned[policy.MaxItems:] {
			delete(f.items, c.ID)
			removed++
		}
	}
	return removed, nil
}

func (f *fakeStore) Close() error { return nil }

type fakeClipboard struct {
	text  string
	files []string
}

func (c *fakeClipboard) WriteText(_ context.Context, text string) error {
	c.text = text
	return nil
}

func (c *fakeClipboard) WriteImage(_ context.Context, _ []byte) error { return nil }

func (c *fakeClipboard) WriteFiles(_ context.Context, paths []string) error {
	c.files = append([]string(nil), paths...)
	return nil
}

type fakePaster struct {
	calls int
}

func (p *fakePaster) Paste(_ context.Context) error {
	p.calls++
	return nil
}

func TestCaptureSkipsSensitive(t *testing.T) {
	svc := NewService(ServiceOptions{Store: newFakeStore()})
	_, stored, err := svc.Capture(context.Background(), CaptureInput{Text: "secret-password", Sensitive: true})
	if err != nil {
		t.Fatalf("Capture error: %v", err)
	}
	if stored {
		t.Fatal("expected sensitive clip to be skipped")
	}
}

func TestCaptureClassifiesLinkAndText(t *testing.T) {
	store := newFakeStore()
	svc := NewService(ServiceOptions{Store: store})

	link, stored, err := svc.Capture(context.Background(), CaptureInput{Text: "https://example.com/path"})
	if err != nil || !stored {
		t.Fatalf("Capture link failed: stored=%v err=%v", stored, err)
	}
	if link.Kind != KindLink || link.URL != "https://example.com/path" {
		t.Fatalf("got kind=%q url=%q, want link", link.Kind, link.URL)
	}

	txt, stored, err := svc.Capture(context.Background(), CaptureInput{Text: "hello world"})
	if err != nil || !stored {
		t.Fatalf("Capture text failed: stored=%v err=%v", stored, err)
	}
	if txt.Kind != KindText {
		t.Fatalf("got kind=%q, want text", txt.Kind)
	}
}

func TestDuplicateCapturePromotesAndPreservesPinAndOCR(t *testing.T) {
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	store := newFakeStore()
	svc := NewService(ServiceOptions{Store: store, Now: func() time.Time { return now }})

	first, _, err := svc.Capture(context.Background(), CaptureInput{Kind: KindImage, ImageData: []byte("png-bytes")})
	if err != nil {
		t.Fatalf("first capture: %v", err)
	}
	if _, err := svc.TogglePin(context.Background(), first.ID); err != nil {
		t.Fatalf("TogglePin: %v", err)
	}
	if _, err := svc.UpdateOCR(context.Background(), first.ID, "invoice #42"); err != nil {
		t.Fatalf("UpdateOCR: %v", err)
	}

	now = now.Add(5 * time.Minute)
	second, _, err := svc.Capture(context.Background(), CaptureInput{Kind: KindImage, ImageData: []byte("png-bytes")})
	if err != nil {
		t.Fatalf("second capture: %v", err)
	}
	if second.ID != first.ID {
		t.Fatalf("expected promoted clip ID %q, got %q", first.ID, second.ID)
	}
	if !second.Pinned {
		t.Fatal("expected Pinned to be preserved on duplicate capture")
	}
	if second.OCRText != "invoice #42" {
		t.Fatalf("expected OCRText preserved, got %q", second.OCRText)
	}
	if !second.UpdatedAt.Equal(now) {
		t.Fatalf("expected UpdatedAt %v, got %v", now, second.UpdatedAt)
	}
}

func TestClearAndRetentionPreservePinned(t *testing.T) {
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	store := newFakeStore()
	svc := NewService(ServiceOptions{
		Store:  store,
		Policy: RetentionPolicy{MaxItems: 2, MaxAge: 24 * time.Hour},
		Now:    func() time.Time { return now },
	})

	pinned, _, _ := svc.Capture(context.Background(), CaptureInput{Text: "keep me"})
	_, _ = svc.TogglePin(context.Background(), pinned.ID)

	now = now.Add(time.Minute)
	_, _, _ = svc.Capture(context.Background(), CaptureInput{Text: "one"})
	now = now.Add(time.Minute)
	_, _, _ = svc.Capture(context.Background(), CaptureInput{Text: "two"})
	now = now.Add(time.Minute)
	_, _, _ = svc.Capture(context.Background(), CaptureInput{Text: "three"})

	items, _ := svc.List(context.Background(), Filter{})
	if len(items) != 3 {
		t.Fatalf("expected 1 pinned + 2 unpinned = 3 items, got %d", len(items))
	}

	removed, err := svc.Clear(context.Background())
	if err != nil {
		t.Fatalf("Clear error: %v", err)
	}
	if removed != 2 {
		t.Fatalf("expected 2 unpinned removed, got %d", removed)
	}
	items, _ = svc.List(context.Background(), Filter{})
	if len(items) != 1 || items[0].ID != pinned.ID {
		t.Fatalf("expected only pinned clip to remain, got %+v", items)
	}
}

func TestSelectModes(t *testing.T) {
	cb := &fakeClipboard{}
	paster := &fakePaster{}
	svc := NewService(ServiceOptions{Store: newFakeStore(), Clipboard: cb, Paster: paster})

	c, _, _ := svc.Capture(context.Background(), CaptureInput{Text: "paste me"})

	if _, err := svc.Select(context.Background(), c.ID, SelectCopyOnly); err != nil {
		t.Fatalf("SelectCopyOnly: %v", err)
	}
	if cb.text != "paste me" || paster.calls != 0 {
		t.Fatalf("SelectCopyOnly wrote %q, paste calls=%d", cb.text, paster.calls)
	}

	if _, err := svc.Select(context.Background(), c.ID, SelectAutoPaste); err != nil {
		t.Fatalf("SelectAutoPaste: %v", err)
	}
	if cb.text != "paste me" || paster.calls != 1 {
		t.Fatalf("SelectAutoPaste wrote %q, paste calls=%d", cb.text, paster.calls)
	}
}

func TestCaptureAndSelectKindAudioWithSource(t *testing.T) {
	store := newFakeStore()
	cb := &fakeClipboard{}
	svc := NewService(ServiceOptions{Store: store, Clipboard: cb})

	first, stored, err := svc.Capture(context.Background(), CaptureInput{
		Kind:     KindAudio,
		FilePath: `C:\Music\memo.m4a`,
		FileName: "memo.m4a",
		FileSize: 2048,
		Source:   "Voice Recorder",
	})
	if err != nil || !stored {
		t.Fatalf("Capture KindAudio failed: stored=%v err=%v", stored, err)
	}
	if first.Kind != KindAudio {
		t.Fatalf("Kind = %q, want %q", first.Kind, KindAudio)
	}
	if first.Source != "Voice Recorder" {
		t.Fatalf("Source = %q, want Voice Recorder", first.Source)
	}
	if first.FilePath != `C:\Music\memo.m4a` || first.FileName != "memo.m4a" || first.FileSize != 2048 {
		t.Fatalf("unexpected audio metadata: %+v", first)
	}

	// Duplicate audio capture should deduplicate by path hash.
	dup, stored, err := svc.Capture(context.Background(), CaptureInput{
		Kind:     KindAudio,
		FilePath: `C:\Music\memo.m4a`,
		FileName: "memo.m4a",
		FileSize: 2048,
	})
	if err != nil || !stored || dup.ID != first.ID {
		t.Fatalf("expected deduplicated audio clip %q, got id=%q stored=%v err=%v", first.ID, dup.ID, stored, err)
	}

	if _, err := svc.Select(context.Background(), first.ID, SelectCopyOnly); err != nil {
		t.Fatalf("Select KindAudio: %v", err)
	}
	if len(cb.files) != 1 || cb.files[0] != `C:\Music\memo.m4a` {
		t.Fatalf("Select KindAudio wrote files=%v, want [C:\\Music\\memo.m4a]", cb.files)
	}
}

func TestDuplicateLinkTrimsSurroundingWhitespace(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	store := newFakeStore()
	cb := &fakeClipboard{}
	svc := NewService(ServiceOptions{
		Store:     store,
		Clipboard: cb,
		Now:       func() time.Time { return now },
	})

	first, stored, err := svc.Capture(context.Background(), CaptureInput{Text: "https://example.com/path"})
	if err != nil || !stored {
		t.Fatalf("first Capture: stored=%v err=%v", stored, err)
	}

	now = now.Add(time.Minute)
	second, stored, err := svc.Capture(context.Background(), CaptureInput{Text: "  https://example.com/path\n"})
	if err != nil || !stored {
		t.Fatalf("second Capture: stored=%v err=%v", stored, err)
	}
	if second.ID != first.ID {
		t.Fatalf("expected trimmed URL to deduplicate to %q, got %q", first.ID, second.ID)
	}
	if second.Kind != KindLink || second.URL != "https://example.com/path" || second.Text != "https://example.com/path" {
		t.Fatalf("unexpected Link clip: %+v", second)
	}

	items, err := svc.List(context.Background(), Filter{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 deduplicated clip, got %d: %+v", len(items), items)
	}

	if _, err := svc.Select(context.Background(), second.ID, SelectCopyOnly); err != nil {
		t.Fatalf("Select: %v", err)
	}
	if cb.text != "https://example.com/path" {
		t.Fatalf("expected trimmed URL written to clipboard, got %q", cb.text)
	}
}
