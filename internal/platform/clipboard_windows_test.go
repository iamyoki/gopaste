//go:build windows

package platform

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"testing"

	"gopaste/internal/domain/clip"
)

func TestWindowsClipboardReaderImplementsPort(t *testing.T) {
	var _ clip.ClipboardReader = NewClipboardReader()
}

func makeTestDIB(width, height, bpp int, topDown bool, fill []byte) []byte {
	stride := ((width*bpp + 31) / 32) * 4
	h := height
	if topDown {
		h = -height
	}
	buf := make([]byte, 40+stride*height)
	binary.LittleEndian.PutUint32(buf[0:4], 40)
	binary.LittleEndian.PutUint32(buf[4:8], uint32(int32(width)))
	binary.LittleEndian.PutUint32(buf[8:12], uint32(int32(h)))
	binary.LittleEndian.PutUint16(buf[12:14], 1)
	binary.LittleEndian.PutUint16(buf[14:16], uint16(bpp))
	binary.LittleEndian.PutUint32(buf[16:20], dibBiRGB)
	binary.LittleEndian.PutUint32(buf[20:24], uint32(stride*height))
	copy(buf[40:], fill)
	return buf
}

func TestDibToPNG24And32Bit(t *testing.T) {
	// 2x1 bottom-up 24-bit BGR: blue pixel, red pixel.
	dib24 := makeTestDIB(2, 1, 24, false, []byte{255, 0, 0, 0, 0, 255, 0, 0})
	pngBytes, err := dibToPNG(dib24)
	if err != nil {
		t.Fatalf("dibToPNG 24-bit failed: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatalf("png.Decode failed: %v", err)
	}
	if r, _, b, a := img.At(0, 0).RGBA(); r != 0 || b>>8 != 255 || a>>8 != 255 {
		t.Fatalf("pixel(0,0) = (%d,_,%d,%d), want blue opaque", r>>8, b>>8, a>>8)
	}
	if r, _, b, a := img.At(1, 0).RGBA(); r>>8 != 255 || b != 0 || a>>8 != 255 {
		t.Fatalf("pixel(1,0) = (%d,_,%d,%d), want red opaque", r>>8, b>>8, a>>8)
	}

	// 1x1 32-bit BI_RGB with reserved alpha=0 should decode opaque.
	dib32 := makeTestDIB(1, 1, 32, true, []byte{10, 20, 30, 0})
	png32, err := dibToPNG(dib32)
	if err != nil {
		t.Fatalf("dibToPNG 32-bit failed: %v", err)
	}
	img32, err := png.Decode(bytes.NewReader(png32))
	if err != nil {
		t.Fatalf("png.Decode 32-bit failed: %v", err)
	}
	r, g, b, a := img32.At(0, 0).RGBA()
	if r>>8 != 30 || g>>8 != 20 || b>>8 != 10 || a>>8 != 255 {
		t.Fatalf("pixel32(0,0) = (%d,%d,%d,%d), want (30,20,10,255)", r>>8, g>>8, b>>8, a>>8)
	}
}

func TestSelectValidatedImageBytesPriority(t *testing.T) {
	dib24 := makeTestDIB(1, 1, 24, false, []byte{0, 255, 0, 0})
	validPNG, err := dibToPNG(dib24)
	if err != nil {
		t.Fatalf("dibToPNG: %v", err)
	}
	validJPEG := []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10}
	validWebP := []byte("RIFF\x10\x00\x00\x00WEBPxxxx")
	validGIF := []byte("GIF89a\x01\x00")

	if got := selectValidatedImageBytes(validPNG, validJPEG, validWebP, validGIF, dib24); !bytes.Equal(got, validPNG) {
		t.Fatal("expected valid PNG to win priority")
	}
	if got := selectValidatedImageBytes([]byte("bad-png"), validJPEG, validWebP, validGIF, dib24); !bytes.Equal(got, validJPEG) {
		t.Fatal("expected valid JPEG fallback when PNG invalid")
	}
	if got := selectValidatedImageBytes(nil, nil, validWebP, validGIF, dib24); !bytes.Equal(got, validWebP) {
		t.Fatal("expected valid WebP fallback")
	}
	if got := selectValidatedImageBytes(nil, nil, nil, validGIF, dib24); !bytes.Equal(got, validGIF) {
		t.Fatal("expected valid GIF fallback")
	}
	if got := selectValidatedImageBytes(nil, nil, nil, nil, dib24); !bytes.HasPrefix(got, []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatal("expected DIB to convert to PNG")
	}
}

func TestDecodeWinUTF16Z(t *testing.T) {
	raw := []byte{'H', 0, 'i', 0, 0, 0, 'x', 0}
	if got := decodeWinUTF16Z(raw); got != "Hi" {
		t.Fatalf("decodeWinUTF16Z = %q, want Hi", got)
	}
}
