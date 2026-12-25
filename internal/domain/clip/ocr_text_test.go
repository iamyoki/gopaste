package clip

import (
	"context"
	"testing"
	"time"
)

func TestNormalizeOCRText(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "empty and whitespace only",
			in:   "   \t \n  \r\n ",
			want: "",
		},
		{
			name: "mixed cjk and ascii example",
			in:   "Link 4 弓 中 前 。 Goog le",
			want: "Link 4 弓中前。Goog le",
		},
		{
			name: "pure cjk ideographs",
			in:   "你 好   世 界",
			want: "你好世界",
		},
		{
			name: "cjk punctuation and brackets",
			in:   "（ 2026 年 ） ： 「 测 试 ， 成 功 ！ 」",
			want: "（2026 年）：「测试，成功！」",
		},
		{
			name: "ascii words preserve spaces",
			in:   "Final Verified Text\nInvoice #2026-991",
			want: "Final Verified Text\nInvoice #2026-991",
		},
		{
			name: "multiline preserves newlines and trims trailing spaces",
			in:   "第 一 行   \r\n第 二 行\t \n\nLink to docs  ",
			want: "第一行\n第二行\n\nLink to docs",
		},
		{
			name: "cjk ascii boundary keeps space",
			in:   "使 用 Go 语 言 开 发",
			want: "使用 Go 语言开发",
		},
		{
			name: "fullwidth latin and digits collapse adjacent cjk spaces",
			in:   "Ａ Ｂ Ｃ 测 试",
			want: "ＡＢＣ测试",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := NormalizeOCRText(tc.in); got != tc.want {
				t.Fatalf("NormalizeOCRText(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestServiceRecognizeAndUpdateOCRNormalizeText(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	media := newFakeMediaStore()
	now := time.Now().UTC()

	svc := NewService(ServiceOptions{
		Store: store,
		Media: media,
		OCR:   &fakeOCR{text: "Link 4 弓 中 前 。 Goog le  \n第 二 行  "},
		Now:   func() time.Time { return now },
	})

	c, stored, err := svc.Capture(ctx, CaptureInput{
		Kind:      KindImage,
		ImageData: []byte("fake-png"),
	})
	if err != nil || !stored {
		t.Fatalf("Capture: stored=%v err=%v", stored, err)
	}

	got, err := svc.RecognizeOCR(ctx, c.ID)
	if err != nil {
		t.Fatalf("RecognizeOCR: %v", err)
	}
	const wantRecognized = "Link 4 弓中前。Goog le\n第二行"
	if got.OCRText != wantRecognized {
		t.Fatalf("RecognizeOCR OCRText = %q, want %q", got.OCRText, wantRecognized)
	}

	updated, err := svc.UpdateOCR(ctx, c.ID, "你 好 ， 世 界 ！")
	if err != nil {
		t.Fatalf("UpdateOCR: %v", err)
	}
	if updated.OCRText != "你好，世界！" {
		t.Fatalf("UpdateOCR OCRText = %q, want %q", updated.OCRText, "你好，世界！")
	}
}

type fakeStructuredOCR struct {
	res OCRResult
	err error
}

func (f *fakeStructuredOCR) Recognize(_ context.Context, _ []byte) (string, error) {
	return f.res.Text, f.err
}

func (f *fakeStructuredOCR) RecognizeStructured(_ context.Context, _ []byte) (OCRResult, error) {
	return f.res, f.err
}

func TestNormalizeOCRBlocks(t *testing.T) {
	got := NormalizeOCRBlocks([]OCRBlock{
		{Text: "你 好", X: -0.1, Y: 0.2, Width: 0.4, Height: 0.1},
		{Text: "  ", X: 0.1, Y: 0.1, Width: 0.2, Height: 0.1},
		{Text: "zero-w", X: 0.1, Y: 0.1, Width: 0, Height: 0.1},
		{Text: "clamped", X: 0.8, Y: 0.9, Width: 0.5, Height: 0.3},
		{Text: "outside", X: 1.2, Y: 0.1, Width: 0.2, Height: 0.1},
	})
	if len(got) != 2 {
		t.Fatalf("len(NormalizeOCRBlocks) = %d, want 2 (%+v)", len(got), got)
	}
	if got[0].Text != "你好" || got[0].X != 0 || got[0].Width != 0.30000000000000004 {
		if got[0].Text != "你好" || got[0].X != 0 || got[0].Width < 0.299 || got[0].Width > 0.301 {
			t.Fatalf("block[0] = %+v, want Text=你好 X=0 Width≈0.3", got[0])
		}
	}
	if got[1].Text != "clamped" || got[1].X != 0.8 || got[1].Y != 0.9 || got[1].Width < 0.199 || got[1].Width > 0.201 || got[1].Height < 0.099 || got[1].Height > 0.101 {
		t.Fatalf("block[1] = %+v, want clamped within [0,1]", got[1])
	}
}

func TestServiceRecognizeStructuredOCR(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	media := newFakeMediaStore()
	now := time.Now().UTC()

	svc := NewService(ServiceOptions{
		Store: store,
		Media: media,
		OCR: &fakeStructuredOCR{
			res: OCRResult{
				Text: "",
				Blocks: []OCRBlock{
					{Text: "Hello World", X: 0.1, Y: 0.2, Width: 0.3, Height: 0.1},
					{Text: "中 文 标 题", X: 0.1, Y: 0.5, Width: 0.4, Height: 0.1},
				},
			},
		},
		Now: func() time.Time { return now },
	})

	c, stored, err := svc.Capture(ctx, CaptureInput{
		Kind:      KindImage,
		ImageData: []byte("fake-png-struct"),
	})
	if err != nil || !stored {
		t.Fatalf("Capture: stored=%v err=%v", stored, err)
	}

	got, err := svc.RecognizeOCR(ctx, c.ID)
	if err != nil {
		t.Fatalf("RecognizeOCR: %v", err)
	}
	if got.OCRText != "Hello World\n中文标题" {
		t.Fatalf("OCRText = %q, want %q", got.OCRText, "Hello World\n中文标题")
	}
	if len(got.OCRBlocks) != 2 {
		t.Fatalf("len(OCRBlocks) = %d, want 2", len(got.OCRBlocks))
	}
	if got.OCRBlocks[1].Text != "中文标题" {
		t.Fatalf("OCRBlocks[1].Text = %q, want 中文标题", got.OCRBlocks[1].Text)
	}
}
