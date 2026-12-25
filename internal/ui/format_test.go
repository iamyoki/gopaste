package ui

import (
	"reflect"
	"testing"

	"gopaste/internal/domain/clip"
)

func TestFilterVisibleKinds(t *testing.T) {
	clips := []clip.Clip{
		{Kind: clip.KindFile},
		{Kind: clip.KindImage},
		{Kind: clip.KindText},
		{Kind: clip.KindImage},
	}
	got := filterVisibleKinds(clips)
	want := []clip.Kind{"", clip.KindText, clip.KindImage, clip.KindFile}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("filterVisibleKinds() = %v, want %v", got, want)
	}

	empty := filterVisibleKinds(nil)
	if !reflect.DeepEqual(empty, []clip.Kind{""}) {
		t.Fatalf("filterVisibleKinds(nil) = %v, want [\"\"]", empty)
	}
}

func TestRowPreviewText(t *testing.T) {
	tests := []struct {
		name string
		clip clip.Clip
		want string
	}{
		{
			name: "collapses whitespace for text",
			clip: clip.Clip{Kind: clip.KindText, Text: "hello \n\t world"},
			want: "hello world",
		},
		{
			name: "link prefers URL",
			clip: clip.Clip{Kind: clip.KindLink, URL: "https://example.com", Text: "fallback"},
			want: "https://example.com",
		},
		{
			name: "image without OCR returns empty string",
			clip: clip.Clip{Kind: clip.KindImage, FileName: "shot.png"},
			want: "",
		},
		{
			name: "file prefers FileName over FilePath",
			clip: clip.Clip{Kind: clip.KindFile, FileName: "doc.pdf", FilePath: "/tmp/doc.pdf"},
			want: "doc.pdf",
		},
		{
			name: "empty fallback uses kind name",
			clip: clip.Clip{Kind: clip.KindAudio},
			want: "audio",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := rowPreviewText(tc.clip); got != tc.want {
				t.Fatalf("rowPreviewText() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestKindFilterTestID(t *testing.T) {
	if got := kindFilterTestID(""); got != "filter-all" {
		t.Fatalf("kindFilterTestID(\"\") = %q, want filter-all", got)
	}
	if got := kindFilterTestID(clip.KindImage); got != "filter-image" {
		t.Fatalf("kindFilterTestID(image) = %q, want filter-image", got)
	}
}
