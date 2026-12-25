//go:build windows

package platform

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"runtime"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	"golang.org/x/sys/windows"

	"gopaste/internal/domain/clip"
)

const (
	roInitMultithreaded = 1
	rpcEChangedMode     = 0x80010106
	asyncStatusStarted  = 0
	asyncStatusComplete = 1
	asyncStatusCanceled = 2
	asyncStatusError    = 3
	asyncPollInterval   = 2 * time.Millisecond
)

var (
	combaseDLL                    = windows.NewLazySystemDLL("combase.dll")
	procRoInitialize              = combaseDLL.NewProc("RoInitialize")
	procRoUninitialize            = combaseDLL.NewProc("RoUninitialize")
	procRoActivateInstance        = combaseDLL.NewProc("RoActivateInstance")
	procRoGetActivationFactory    = combaseDLL.NewProc("RoGetActivationFactory")
	procWindowsCreateString       = combaseDLL.NewProc("WindowsCreateString")
	procWindowsDeleteString       = combaseDLL.NewProc("WindowsDeleteString")
	procWindowsGetStringRawBuffer = combaseDLL.NewProc("WindowsGetStringRawBuffer")

	shcoreDLL                           = windows.NewLazySystemDLL("shcore.dll")
	procCreateStreamOverRandomAccessStr = shcoreDLL.NewProc("CreateStreamOverRandomAccessStream")

	// IIDs verified against Windows SDK 10.0.26100.0 winrt/um headers.
	iidIStream                     = mustGUID("{0000000c-0000-0000-C000-000000000046}")
	iidIClosable                   = mustGUID("{30d5a829-7fa4-4026-83bb-d75bae4ea99e}")
	iidIAsyncInfo                  = mustGUID("{00000036-0000-0000-C000-000000000046}")
	iidIRandomAccessStream         = mustGUID("{905a0fe1-bc53-11df-8c49-001e4fc686da}")
	iidIBitmapDecoderStatics       = mustGUID("{438ccb26-bcef-4e95-bad6-23a822e58d01}")
	iidIBitmapFrameWithSoftwareBmp = mustGUID("{fe287c9a-420c-4963-87ad-691436e08383}")
	iidIOcrEngineStatics           = mustGUID("{5bffa85a-3384-3540-9940-699120d428a8}")
	iidIOcrResult                  = mustGUID("{9bd235b2-175b-3d6a-92e2-388c206e2f63}")
)

func mustGUID(s string) windows.GUID {
	g, err := windows.GUIDFromString(s)
	if err != nil {
		panic(err)
	}
	return g
}

const (
	// IUnknown slots
	vtblQueryInterface = 0
	vtblRelease        = 2

	// IStream slots (inherits ISequentialStream: Read=3, Write=4; IStream: Seek=5)
	vtblStreamWrite = 4

	// IClosable slots (after IInspectable 0..5)
	vtblClosableClose = 6

	// IAsyncInfo slots (after IInspectable 0..5)
	vtblAsyncInfoStatus    = 7
	vtblAsyncInfoErrorCode = 8
	vtblAsyncInfoCancel    = 9
	vtblAsyncInfoClose     = 10

	// IAsyncOperation<T> slots (after IInspectable 0..5)
	vtblAsyncOpGetResults = 8

	// IRandomAccessStream slots (after IInspectable 0..5)
	vtblRASSeek = 11

	// IBitmapDecoderStatics slots (after IInspectable 0..5)
	vtblBitmapDecoderCreateAsync = 14

	// IBitmapFrameWithSoftwareBitmap slots (after IInspectable 0..5)
	vtblBitmapFrameGetSoftwareBitmapAsync = 6

	// IOcrEngineStatics slots (after IInspectable 0..5)
	vtblOcrStaticsTryCreateFromUserProfile = 10

	// IOcrEngine slots (after IInspectable 0..5)
	vtblOcrEngineRecognizeAsync = 6

	// IOcrResult slots (after IInspectable 0..5)
	vtblOcrResultGetText = 8
)

type comObject struct {
	vtbl *uintptr
}

func (o *comObject) method(slot int) uintptr {
	return *(*uintptr)(unsafe.Add(unsafe.Pointer(o.vtbl), uintptr(slot)*unsafe.Sizeof(uintptr(0))))
}

func (o *comObject) release() {
	if o == nil {
		return
	}
	syscall.SyscallN(o.method(vtblRelease), uintptr(unsafe.Pointer(o)))
}

func (o *comObject) queryInterface(iid *windows.GUID) (*comObject, error) {
	if o == nil {
		return nil, errors.New("platform: nil COM object")
	}
	var out *comObject
	hr, _, _ := syscall.SyscallN(
		o.method(vtblQueryInterface),
		uintptr(unsafe.Pointer(o)),
		uintptr(unsafe.Pointer(iid)),
		uintptr(unsafe.Pointer(&out)),
	)
	if hrFailed(hr) {
		return nil, hrErr("QueryInterface", hr)
	}
	if out == nil {
		return nil, errors.New("platform: QueryInterface returned nil")
	}
	return out, nil
}

func (o *comObject) closeIfClosable() {
	if o == nil {
		return
	}
	closable, err := o.queryInterface(&iidIClosable)
	if err != nil {
		return
	}
	defer closable.release()
	syscall.SyscallN(closable.method(vtblClosableClose), uintptr(unsafe.Pointer(closable)))
}

func hrFailed(hr uintptr) bool {
	return int32(hr) < 0
}

func hrErr(step string, hr uintptr) error {
	return fmt.Errorf("platform: winrt %s failed (HRESULT=0x%08x)", step, uint32(hr))
}

func newHString(s string) (uintptr, error) {
	u := utf16.Encode([]rune(s))
	if len(u) == 0 {
		return 0, nil
	}
	if err := procWindowsCreateString.Find(); err != nil {
		return 0, err
	}
	var h uintptr
	hr, _, _ := syscall.SyscallN(
		procWindowsCreateString.Addr(),
		uintptr(unsafe.Pointer(&u[0])),
		uintptr(len(u)),
		uintptr(unsafe.Pointer(&h)),
	)
	runtime.KeepAlive(u)
	runtime.KeepAlive(&h)
	if hrFailed(hr) {
		return 0, hrErr("WindowsCreateString", hr)
	}
	return h, nil
}

func freeHString(h uintptr) {
	if h != 0 {
		procWindowsDeleteString.Call(h)
	}
}

func hstringToString(h uintptr) string {
	if h == 0 {
		return ""
	}
	if err := procWindowsGetStringRawBuffer.Find(); err != nil {
		return ""
	}
	var length uint32
	ptr, _, _ := syscall.SyscallN(
		procWindowsGetStringRawBuffer.Addr(),
		h,
		uintptr(unsafe.Pointer(&length)),
	)
	runtime.KeepAlive(&length)
	if ptr == 0 || length == 0 {
		return ""
	}
	// The buffer is owned by WinRT outside Go's heap and kept alive by h.
	buf := *(**uint16)(unsafe.Pointer(&ptr))
	return string(utf16.Decode(unsafe.Slice(buf, length)))
}

func activateInstance(className string) (*comObject, error) {
	if err := procRoActivateInstance.Find(); err != nil {
		return nil, err
	}
	h, err := newHString(className)
	if err != nil {
		return nil, err
	}
	defer freeHString(h)
	var obj *comObject
	hr, _, _ := syscall.SyscallN(
		procRoActivateInstance.Addr(),
		h,
		uintptr(unsafe.Pointer(&obj)),
	)
	runtime.KeepAlive(&obj)
	if hrFailed(hr) {
		return nil, hrErr("RoActivateInstance("+className+")", hr)
	}
	if obj == nil {
		return nil, fmt.Errorf("platform: RoActivateInstance(%s) returned nil", className)
	}
	return obj, nil
}

func activationFactory(className string, iid *windows.GUID) (*comObject, error) {
	if err := procRoGetActivationFactory.Find(); err != nil {
		return nil, err
	}
	h, err := newHString(className)
	if err != nil {
		return nil, err
	}
	defer freeHString(h)
	var factory *comObject
	hr, _, _ := syscall.SyscallN(
		procRoGetActivationFactory.Addr(),
		h,
		uintptr(unsafe.Pointer(iid)),
		uintptr(unsafe.Pointer(&factory)),
	)
	runtime.KeepAlive(iid)
	runtime.KeepAlive(&factory)
	if hrFailed(hr) {
		return nil, hrErr("RoGetActivationFactory("+className+")", hr)
	}
	if factory == nil {
		return nil, fmt.Errorf("platform: RoGetActivationFactory(%s) returned nil", className)
	}
	return factory, nil
}

func awaitAsyncOp(ctx context.Context, op *comObject, step string) (*comObject, error) {
	info, err := op.queryInterface(&iidIAsyncInfo)
	if err != nil {
		return nil, fmt.Errorf("platform: %s query IAsyncInfo: %w", step, err)
	}
	defer func() {
		syscall.SyscallN(info.method(vtblAsyncInfoClose), uintptr(unsafe.Pointer(info)))
		info.release()
	}()

	ticker := time.NewTicker(asyncPollInterval)
	defer ticker.Stop()

	var status int32
	for {
		hr, _, _ := syscall.SyscallN(
			info.method(vtblAsyncInfoStatus),
			uintptr(unsafe.Pointer(info)),
			uintptr(unsafe.Pointer(&status)),
		)
		if hrFailed(hr) {
			return nil, hrErr(step+" get_Status", hr)
		}
		if status != asyncStatusStarted {
			break
		}
		select {
		case <-ctx.Done():
			syscall.SyscallN(info.method(vtblAsyncInfoCancel), uintptr(unsafe.Pointer(info)))
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}

	if status == asyncStatusCanceled {
		return nil, context.Canceled
	}
	if status == asyncStatusError {
		var code uint32
		syscall.SyscallN(
			info.method(vtblAsyncInfoErrorCode),
			uintptr(unsafe.Pointer(info)),
			uintptr(unsafe.Pointer(&code)),
		)
		return nil, hrErr(step, uintptr(code))
	}
	if status != asyncStatusComplete {
		return nil, fmt.Errorf("platform: winrt %s unexpected async status %d", step, status)
	}

	var result *comObject
	hr, _, _ := syscall.SyscallN(
		op.method(vtblAsyncOpGetResults),
		uintptr(unsafe.Pointer(op)),
		uintptr(unsafe.Pointer(&result)),
	)
	if hrFailed(hr) {
		return nil, hrErr(step+" GetResults", hr)
	}
	if result == nil {
		return nil, fmt.Errorf("platform: winrt %s GetResults returned nil", step)
	}
	return result, nil
}

func writeBytesToStream(ras *comObject, data []byte) error {
	if err := procCreateStreamOverRandomAccessStr.Find(); err != nil {
		return err
	}
	var stream *comObject
	hr, _, _ := syscall.SyscallN(
		procCreateStreamOverRandomAccessStr.Addr(),
		uintptr(unsafe.Pointer(ras)),
		uintptr(unsafe.Pointer(&iidIStream)),
		uintptr(unsafe.Pointer(&stream)),
	)
	runtime.KeepAlive(ras)
	runtime.KeepAlive(&iidIStream)
	runtime.KeepAlive(&stream)
	if hrFailed(hr) {
		return hrErr("CreateStreamOverRandomAccessStream", hr)
	}
	if stream == nil {
		return errors.New("platform: CreateStreamOverRandomAccessStream returned nil")
	}
	defer stream.release()

	offset := 0
	for offset < len(data) {
		var written uint32
		hr, _, _ := syscall.SyscallN(
			stream.method(vtblStreamWrite),
			uintptr(unsafe.Pointer(stream)),
			uintptr(unsafe.Pointer(&data[offset])),
			uintptr(len(data)-offset),
			uintptr(unsafe.Pointer(&written)),
		)
		if hrFailed(hr) {
			return hrErr("IStream.Write", hr)
		}
		if written == 0 {
			return errors.New("platform: IStream.Write wrote 0 bytes")
		}
		offset += int(written)
	}

	hr, _, _ = syscall.SyscallN(
		ras.method(vtblRASSeek),
		uintptr(unsafe.Pointer(ras)),
		0,
	)
	if hrFailed(hr) {
		return hrErr("IRandomAccessStream.Seek(0)", hr)
	}
	return nil
}

type windowsOCR struct{}

// NewOCR returns the Windows offline OCR adapter backed by WinRT OcrEngine.
func NewOCR() clip.OCR { return windowsOCR{} }

// preprocessForWinRTOCR prepares screenshots for Windows WinRT OcrEngine:
//   - Dark-mode images (mean luminance < 120) are inverted so dark glyphs sit on
//     a light background, which dramatically improves WinRT CJK accuracy.
//   - Small images (max edge < 2000 px) are upscaled 2x with bilinear filtering
//     so small UI/CJK strokes have enough pixel resolution.
//
// Invalid or very large images are returned unchanged.
func preprocessForWinRTOCR(imageData []byte) []byte {
	src, _, err := image.Decode(bytes.NewReader(imageData))
	if err != nil {
		return imageData
	}
	bounds := src.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 || w*h > 12_000_000 {
		return imageData
	}

	stepX := 1
	stepY := 1
	if w > 256 {
		stepX = w / 256
	}
	if h > 256 {
		stepY = h / 256
	}
	var sumLuma float64
	var samples int
	for y := bounds.Min.Y; y < bounds.Max.Y; y += stepY {
		for x := bounds.Min.X; x < bounds.Max.X; x += stepX {
			r, g, b, a := src.At(x, y).RGBA()
			if a == 0 {
				sumLuma += 255
			} else {
				rf := float64(r) / 257.0
				gf := float64(g) / 257.0
				bf := float64(b) / 257.0
				sumLuma += 0.299*rf + 0.587*gf + 0.114*bf
			}
			samples++
		}
	}
	invert := samples > 0 && (sumLuma/float64(samples)) < 120.0
	upscale := max(w, h) < 2000
	if !invert && !upscale {
		return imageData
	}

	dstW, dstH := w, h
	if upscale {
		dstW, dstH = w*2, h*2
	}
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	if upscale {
		// NearestNeighbor preserves crisp glyph strokes on screenshots and bitmap fonts.
		xdraw.NearestNeighbor.Scale(dst, dst.Bounds(), src, bounds, xdraw.Over, nil)
	} else {
		xdraw.Draw(dst, dst.Bounds(), src, bounds.Min, xdraw.Src)
	}
	if invert {
		for y := 0; y < dstH; y++ {
			row := dst.Pix[y*dst.Stride : y*dst.Stride+dstW*4]
			for i := 0; i < len(row); i += 4 {
				c := color.RGBA{R: 255 - row[i], G: 255 - row[i+1], B: 255 - row[i+2], A: 255}
				row[i], row[i+1], row[i+2], row[i+3] = c.R, c.G, c.B, c.A
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		return imageData
	}
	return buf.Bytes()
}

func (windowsOCR) Recognize(ctx context.Context, imageData []byte) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if len(imageData) == 0 {
		return "", errors.New("platform: empty image data")
	}
	imageData = preprocessForWinRTOCR(imageData)

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hr, _, _ := procRoInitialize.Call(roInitMultithreaded)
	if hr == 0 || hr == 1 { // S_OK or S_FALSE
		defer procRoUninitialize.Call()
	} else if uint32(hr) != rpcEChangedMode {
		return "", hrErr("RoInitialize", hr)
	}

	// Create OCR engine using the user's installed profile OCR language packs (see ADR-0003).
	ocrStatics, err := activationFactory("Windows.Media.Ocr.OcrEngine", &iidIOcrEngineStatics)
	if err != nil {
		return "", err
	}
	defer ocrStatics.release()

	var engine *comObject
	hr, _, _ = syscall.SyscallN(
		ocrStatics.method(vtblOcrStaticsTryCreateFromUserProfile),
		uintptr(unsafe.Pointer(ocrStatics)),
		uintptr(unsafe.Pointer(&engine)),
	)
	if hrFailed(hr) {
		return "", hrErr("OcrEngine.TryCreateFromUserProfileLanguages", hr)
	}
	if engine == nil {
		return "", errors.New("platform: no Windows OCR language pack installed for user profile languages")
	}
	defer engine.release()

	// Wrap image bytes in an InMemoryRandomAccessStream.
	memInsp, err := activateInstance("Windows.Storage.Streams.InMemoryRandomAccessStream")
	if err != nil {
		return "", err
	}
	defer memInsp.release()

	ras, err := memInsp.queryInterface(&iidIRandomAccessStream)
	if err != nil {
		return "", err
	}
	defer func() {
		ras.closeIfClosable()
		ras.release()
	}()

	if err := writeBytesToStream(ras, imageData); err != nil {
		return "", err
	}

	// Decode image bytes into a SoftwareBitmap.
	decStatics, err := activationFactory("Windows.Graphics.Imaging.BitmapDecoder", &iidIBitmapDecoderStatics)
	if err != nil {
		return "", err
	}
	defer decStatics.release()

	var opDecoder *comObject
	hr, _, _ = syscall.SyscallN(
		decStatics.method(vtblBitmapDecoderCreateAsync),
		uintptr(unsafe.Pointer(decStatics)),
		uintptr(unsafe.Pointer(ras)),
		uintptr(unsafe.Pointer(&opDecoder)),
	)
	if hrFailed(hr) {
		return "", hrErr("BitmapDecoder.CreateAsync", hr)
	}
	if opDecoder == nil {
		return "", errors.New("platform: BitmapDecoder.CreateAsync returned nil operation")
	}
	defer opDecoder.release()

	decoder, err := awaitAsyncOp(ctx, opDecoder, "BitmapDecoder.CreateAsync")
	if err != nil {
		return "", err
	}
	defer decoder.release()

	frame, err := decoder.queryInterface(&iidIBitmapFrameWithSoftwareBmp)
	if err != nil {
		return "", err
	}
	defer frame.release()

	var opBitmap *comObject
	hr, _, _ = syscall.SyscallN(
		frame.method(vtblBitmapFrameGetSoftwareBitmapAsync),
		uintptr(unsafe.Pointer(frame)),
		uintptr(unsafe.Pointer(&opBitmap)),
	)
	if hrFailed(hr) {
		return "", hrErr("GetSoftwareBitmapAsync", hr)
	}
	if opBitmap == nil {
		return "", errors.New("platform: GetSoftwareBitmapAsync returned nil operation")
	}
	defer opBitmap.release()

	softwareBitmap, err := awaitAsyncOp(ctx, opBitmap, "GetSoftwareBitmapAsync")
	if err != nil {
		return "", err
	}
	defer func() {
		softwareBitmap.closeIfClosable()
		softwareBitmap.release()
	}()

	// Run WinRT OCR.
	var opOcr *comObject
	hr, _, _ = syscall.SyscallN(
		engine.method(vtblOcrEngineRecognizeAsync),
		uintptr(unsafe.Pointer(engine)),
		uintptr(unsafe.Pointer(softwareBitmap)),
		uintptr(unsafe.Pointer(&opOcr)),
	)
	if hrFailed(hr) {
		return "", hrErr("OcrEngine.RecognizeAsync", hr)
	}
	if opOcr == nil {
		return "", errors.New("platform: OcrEngine.RecognizeAsync returned nil operation")
	}
	defer opOcr.release()

	ocrResultObj, err := awaitAsyncOp(ctx, opOcr, "OcrEngine.RecognizeAsync")
	if err != nil {
		return "", err
	}
	defer ocrResultObj.release()

	ocrResult, err := ocrResultObj.queryInterface(&iidIOcrResult)
	if err != nil {
		return "", err
	}
	defer ocrResult.release()

	var hText uintptr
	hr, _, _ = syscall.SyscallN(
		ocrResult.method(vtblOcrResultGetText),
		uintptr(unsafe.Pointer(ocrResult)),
		uintptr(unsafe.Pointer(&hText)),
	)
	if hrFailed(hr) {
		return "", hrErr("OcrResult.get_Text", hr)
	}
	defer freeHString(hText)

	return hstringToString(hText), nil
}
