//go:build windows

package platform

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"

	"gopaste/internal/domain/clip"
)

const (
	fileAttributeNormal  uint32  = 0x80
	shgfiIcon            uint32  = 0x00000100
	shgfiLargeIcon       uint32  = 0x00000000
	shgfiUseFileAttrs    uint32  = 0x00000010
	diMask               uint32  = 0x0001
	diNormal             uint32  = 0x0003
	fileIconFallbackSize int32   = 64
	smCXIcon             uintptr = 11
	smCYIcon             uintptr = 12
)

var (
	user32IconDLL        = windows.NewLazySystemDLL("user32.dll")
	procSHGetFileInfoW   = shell32DLL.NewProc("SHGetFileInfoW")
	procDestroyIcon      = user32IconDLL.NewProc("DestroyIcon")
	procDrawIconEx       = user32IconDLL.NewProc("DrawIconEx")
	procGetSystemMetrics = user32IconDLL.NewProc("GetSystemMetrics")
	procCreateDIBSection = gdi32DLL.NewProc("CreateDIBSection")
	procSelectObject     = gdi32DLL.NewProc("SelectObject")
)

type shFileInfoW struct {
	HIcon         uintptr
	IIcon         int32
	DwAttributes  uint32
	SzDisplayName [260]uint16
	SzTypeName    [80]uint16
}

type windowsFileIcon struct{}

var _ clip.FileIcon = windowsFileIcon{}

// NewFileIcon returns the Windows file-type icon extractor backed by
// SHGetFileInfoW with SHGFI_USEFILEATTRIBUTES so icons resolve even when the
// referenced file no longer exists on disk.
func NewFileIcon() clip.FileIcon { return windowsFileIcon{} }

func normalizeFileIconExt(ext string) string {
	e := strings.ToLower(strings.TrimSpace(ext))
	if e == "" {
		return ""
	}
	if !strings.HasPrefix(e, ".") {
		e = "." + e
	}
	return e
}

func (windowsFileIcon) ExtractFileIcon(ctx context.Context, ext string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	synthetic := "file" + normalizeFileIconExt(ext)
	namePtr, err := windows.UTF16PtrFromString(synthetic)
	if err != nil {
		return nil, err
	}

	var sfi shFileInfoW
	ret, _, _ := procSHGetFileInfoW.Call(
		uintptr(unsafe.Pointer(namePtr)),
		uintptr(fileAttributeNormal),
		uintptr(unsafe.Pointer(&sfi)),
		unsafe.Sizeof(sfi),
		uintptr(shgfiUseFileAttrs|shgfiIcon|shgfiLargeIcon),
	)
	if ret == 0 || sfi.HIcon == 0 {
		return nil, fmt.Errorf("platform: SHGetFileInfoW(%q) failed", synthetic)
	}
	defer procDestroyIcon.Call(sfi.HIcon)

	w, _, _ := procGetSystemMetrics.Call(smCXIcon)
	h, _, _ := procGetSystemMetrics.Call(smCYIcon)
	iconW, iconH := int32(w), int32(h)
	if iconW <= 0 || iconH <= 0 {
		iconW, iconH = fileIconFallbackSize, fileIconFallbackSize
	}
	return hiconToPNG(sfi.HIcon, int(iconW), int(iconH))
}

func drawIconToDIB(hicon uintptr, w, h int, flags uint32) ([]byte, error) {
	hdc, _, _ := procCreateCompatibleDC.Call(0)
	if hdc == 0 {
		return nil, errors.New("platform: CreateCompatibleDC failed")
	}
	defer procDeleteDC.Call(hdc)

	var bi bitmapInfo
	bi.Header.Size = uint32(unsafe.Sizeof(bi.Header))
	bi.Header.Width = int32(w)
	bi.Header.Height = -int32(h) // top-down DIB
	bi.Header.Planes = 1
	bi.Header.BitCount = 32
	bi.Header.Compression = biRGB

	var bits unsafe.Pointer
	dib, _, _ := procCreateDIBSection.Call(
		hdc,
		uintptr(unsafe.Pointer(&bi)),
		uintptr(dibRGBColors),
		uintptr(unsafe.Pointer(&bits)),
		0,
		0,
	)
	if dib == 0 || bits == nil {
		return nil, errors.New("platform: CreateDIBSection failed")
	}
	defer procDeleteObject.Call(dib)

	oldObj, _, _ := procSelectObject.Call(hdc, dib)
	defer procSelectObject.Call(hdc, oldObj)

	if ok, _, _ := procDrawIconEx.Call(
		hdc,
		0,
		0,
		hicon,
		uintptr(w),
		uintptr(h),
		0,
		0,
		uintptr(flags),
	); ok == 0 {
		return nil, errors.New("platform: DrawIconEx failed")
	}

	raw := unsafe.Slice((*byte)(bits), w*h*4)
	out := make([]byte, len(raw))
	copy(out, raw)
	return out, nil
}

func hiconToPNG(hicon uintptr, w, h int) ([]byte, error) {
	colorBuf, err := drawIconToDIB(hicon, w, h, diNormal)
	if err != nil {
		return nil, err
	}

	hasAlpha := false
	for i := 3; i < len(colorBuf); i += 4 {
		if colorBuf[i] != 0 {
			hasAlpha = true
			break
		}
	}

	var maskBuf []byte
	if !hasAlpha {
		maskBuf, _ = drawIconToDIB(hicon, w, h, diMask)
	}

	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(colorBuf); i += 4 {
		b, g, r, a := colorBuf[i], colorBuf[i+1], colorBuf[i+2], colorBuf[i+3]
		if !hasAlpha {
			if len(maskBuf) == len(colorBuf) && maskBuf[i] == 0 && maskBuf[i+1] == 0 && maskBuf[i+2] == 0 {
				a = 255
			} else if r != 0 || g != 0 || b != 0 {
				a = 255
			} else {
				a = 0
			}
		} else if a > 0 && a < 255 {
			r = uint8(min(int(r)*255/int(a), 255))
			g = uint8(min(int(g)*255/int(a), 255))
			b = uint8(min(int(b)*255/int(a), 255))
		}
		img.Pix[i] = r
		img.Pix[i+1] = g
		img.Pix[i+2] = b
		img.Pix[i+3] = a
	}

	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
