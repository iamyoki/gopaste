//go:build windows

package platform

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"gopaste/internal/domain/clip"
)

const (
	appIconExtractSize  int32  = 64
	siigbfBiggerSizeOK  uint32 = 0x01
	siigbfIconOnly      uint32 = 0x04
	biRGB               uint32 = 0
	dibRGBColors        uint32 = 0
	coinitApartment     uint32 = 0x2
	comSOK              uint32 = 0x00000000
	comSFalse           uint32 = 0x00000001
	comRPCChangedMode   uint32 = 0x80010106
	shellItemImageGetFn        = 3 // IShellItemImageFactory::GetImage
	iUnknownReleaseFn          = 2 // IUnknown::Release
)

var (
	shell32DLL                      = windows.NewLazySystemDLL("shell32.dll")
	ole32DLL                        = windows.NewLazySystemDLL("ole32.dll")
	gdi32DLL                        = windows.NewLazySystemDLL("gdi32.dll")
	procSHCreateItemFromParsingName = shell32DLL.NewProc("SHCreateItemFromParsingName")
	procCoInitializeEx              = ole32DLL.NewProc("CoInitializeEx")
	procCoUninitialize              = ole32DLL.NewProc("CoUninitialize")
	procGetObjectW                  = gdi32DLL.NewProc("GetObjectW")
	procGetDIBits                   = gdi32DLL.NewProc("GetDIBits")
	procDeleteObject                = gdi32DLL.NewProc("DeleteObject")
	procCreateCompatibleDC          = gdi32DLL.NewProc("CreateCompatibleDC")
	procDeleteDC                    = gdi32DLL.NewProc("DeleteDC")

	iidIShellItemImageFactory = windows.GUID{
		Data1: 0xbcc18b79,
		Data2: 0xba16,
		Data3: 0x442f,
		Data4: [8]byte{0x80, 0xc4, 0x8a, 0x59, 0xc3, 0x0c, 0x46, 0x3b},
	}
)

type winSize struct {
	CX int32
	CY int32
}

type winBitmap struct {
	Type       int32
	Width      int32
	Height     int32
	WidthBytes int32
	Planes     uint16
	BitsPixel  uint16
	_          uint32
	Bits       uintptr
}

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type bitmapInfo struct {
	Header bitmapInfoHeader
	Colors [1]uint32
}

type comVtbl struct {
	vtbl *[16]uintptr
}

func comRelease(obj *comVtbl) {
	if obj == nil || obj.vtbl == nil {
		return
	}
	_, _, _ = syscall.SyscallN(obj.vtbl[iUnknownReleaseFn], uintptr(unsafe.Pointer(obj)))
}

type windowsAppIcon struct{}

var _ clip.AppIcon = windowsAppIcon{}

// NewAppIcon returns the Windows source-application icon extractor backed by
// IShellItemImageFactory (supporting both .exe paths and shell:AppsFolder AUMIDs).
func NewAppIcon() clip.AppIcon { return windowsAppIcon{} }

func appIconParsingName(sourceID string) string {
	id := strings.TrimSpace(sourceID)
	if id == "" {
		return ""
	}
	if filepath.IsAbs(id) {
		return id
	}
	if strings.HasPrefix(strings.ToLower(id), "shell:") {
		return id
	}
	// Packaged Windows apps report their AUMID in FrontmostAppInfo.ID.
	if strings.Contains(id, "!") {
		return `shell:AppsFolder\` + id
	}
	return id
}

func (windowsAppIcon) ExtractIcon(ctx context.Context, sourceID string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	parsingName := appIconParsingName(sourceID)
	if parsingName == "" {
		return nil, errors.New("platform: empty source app id")
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hrInit, _, _ := procCoInitializeEx.Call(0, uintptr(coinitApartment))
	needUninit := uint32(hrInit) == comSOK || uint32(hrInit) == comSFalse
	if !needUninit && uint32(hrInit) != comRPCChangedMode {
		return nil, fmt.Errorf("platform: CoInitializeEx failed: %#x", uint32(hrInit))
	}
	if needUninit {
		defer procCoUninitialize.Call()
	}

	namePtr, err := windows.UTF16PtrFromString(parsingName)
	if err != nil {
		return nil, err
	}
	var factory *comVtbl
	hr, _, _ := procSHCreateItemFromParsingName.Call(
		uintptr(unsafe.Pointer(namePtr)),
		0,
		uintptr(unsafe.Pointer(&iidIShellItemImageFactory)),
		uintptr(unsafe.Pointer(&factory)),
	)
	if int32(hr) < 0 || factory == nil {
		return nil, fmt.Errorf("platform: SHCreateItemFromParsingName(%q) failed: %#x", parsingName, uint32(hr))
	}
	defer comRelease(factory)

	// On 64-bit Windows, SIZE (two int32s, 8 bytes) is passed by value in a single register.
	sz := winSize{CX: appIconExtractSize, CY: appIconExtractSize}
	packedSize := uintptr(uint32(sz.CX)) | (uintptr(uint32(sz.CY)) << 32)
	var hbm uintptr
	hrGet, _, _ := syscall.SyscallN(
		factory.vtbl[shellItemImageGetFn],
		uintptr(unsafe.Pointer(factory)),
		packedSize,
		uintptr(siigbfIconOnly|siigbfBiggerSizeOK),
		uintptr(unsafe.Pointer(&hbm)),
	)
	if int32(hrGet) < 0 || hbm == 0 {
		return nil, fmt.Errorf("platform: IShellItemImageFactory.GetImage(%q) failed: %#x", parsingName, uint32(hrGet))
	}
	defer procDeleteObject.Call(hbm)

	return hbitmapToPNG(hbm)
}

func hbitmapToPNG(hbm uintptr) ([]byte, error) {
	var bm winBitmap
	ret, _, _ := procGetObjectW.Call(hbm, unsafe.Sizeof(bm), uintptr(unsafe.Pointer(&bm)))
	if ret == 0 || bm.Width <= 0 || bm.Height <= 0 {
		return nil, errors.New("platform: invalid icon bitmap")
	}
	w, h := int(bm.Width), int(bm.Height)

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

	buf := make([]byte, w*h*4)
	lines, _, _ := procGetDIBits.Call(
		hdc,
		hbm,
		0,
		uintptr(h),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&bi)),
		uintptr(dibRGBColors),
	)
	if lines == 0 {
		return nil, errors.New("platform: GetDIBits failed")
	}

	// Convert BGRA to NRGBA (un-premultiply if alpha channel is present; otherwise treat as opaque).
	hasAlpha := false
	for i := 3; i < len(buf); i += 4 {
		if buf[i] != 0 {
			hasAlpha = true
			break
		}
	}

	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(buf); i += 4 {
		b, g, r, a := buf[i], buf[i+1], buf[i+2], buf[i+3]
		if !hasAlpha {
			a = 255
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
