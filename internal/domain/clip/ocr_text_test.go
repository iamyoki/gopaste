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
