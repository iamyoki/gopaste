//go:build windows

package platform

import (
	"bytes"
	"context"
	"encoding/binary"
	"image/png"
	"os"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"gopaste/internal/domain/clip"
)

var (
	procOpenClipboard          = user32DLL.NewProc("OpenClipboard")
	procCloseClipboard         = user32DLL.NewProc("CloseClipboard")
	procGetClipboardData          = user32DLL.NewProc("GetClipboardData")
	procEnumClipboardFormats      = user32DLL.NewProc("EnumClipboardFormats")
	procGetClipboardFormatName    = user32DLL.NewProc("GetClipboardFormatNameW")
	procRegisterClipboardFmtW     = user32DLL.NewProc("RegisterClipboardFormatW")
	procIsClipboardFormatAvail    = user32DLL.NewProc("IsClipboardFormatAvailable")
	procSetLastError           = kernel32DLL.NewProc("SetLastError")
	procGlobalLock             = kernel32DLL.NewProc("GlobalLock")
	procGlobalUnlock           = kernel32DLL.NewProc("GlobalUnlock")
	procGlobalSize             = kernel32DLL.NewProc("GlobalSize")
	procMultiByteToWideChar    = kernel32DLL.NewProc("MultiByteToWideChar")
	procDragQueryFileW         = shell32DLL.NewProc("DragQueryFileW")

	fmtPNG        = sync.OnceValue(func() uintptr { return registerWinClipboardFormat("PNG") })
	fmtImagePNG   = sync.OnceValue(func() uintptr { return registerWinClipboardFormat("image/png") })
	fmtImageJPEG  = sync.OnceValue(func() uintptr { return registerWinClipboardFormat("image/jpeg") })
	fmtImageJPG   = sync.OnceValue(func() uintptr { return registerWinClipboardFormat("image/jpg") })
	fmtImageWebP  = sync.OnceValue(func() uintptr { return registerWinClipboardFormat("image/webp") })
	fmtImageGIF   = sync.OnceValue(func() uintptr { return registerWinClipboardFormat("image/gif") })
	fmtHistoryOpt = sync.OnceValue(func() uintptr { return registerWinClipboardFormat("CanIncludeInClipboardHistory") })
)

const (
	winCFText        uintptr = 1
	winCFDIB         uintptr = 8
	winCFUnicodeText uintptr = 13
	winCFHDrop       uintptr = 15
	winCFDIBV5       uintptr = 17

	maxClipboardReadBytes uintptr = 64 << 20 // 64 MiB per-format safety cap
)

var winPresenceSensitiveFormats = []string{
	"org.nspasteboard.ConcealedType",
	"org.nspasteboard.TransientType",
	"com.agilebits.onepassword",
	"ExcludeClipboardContentFromMonitorProcessing",
	"Clipboard Viewer Ignore",
	"x-kde-passwordManagerHint",
}

type windowsClipboardReader struct{}

var _ clip.ClipboardReader = windowsClipboardReader{}

// NewClipboardReader returns a synchronous, contention-safe Windows System
// Clipboard reader that handles multi-format images (CF_HDROP, PNG, image/png,
// image/jpeg, image/webp, image/gif, CF_DIBV5, CF_DIB) with OpenClipboard retry.
func NewClipboardReader() clip.ClipboardReader {
	return windowsClipboardReader{}
}

func registerWinClipboardFormat(name string) uintptr {
	ptr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0
	}
	id, _, _ := procRegisterClipboardFmtW.Call(uintptr(unsafe.Pointer(ptr)))
	return id
}

func isWinPresenceSensitive(name string) bool {
	for _, m := range winPresenceSensitiveFormats {
		if strings.EqualFold(name, m) {
			return true
		}
	}
	return false
}

func openWinClipboardRetry(ctx context.Context) bool {
	for attempt := 0; attempt < 8; attempt++ {
		if ctx.Err() != nil {
			return false
		}
		ok, _, _ := procOpenClipboard.Call(0)
		if ok != 0 {
			return true
		}
		time.Sleep(time.Duration(5+attempt*5) * time.Millisecond)
	}
	return false
}

func winFormatAvailable(format uintptr) bool {
	if format == 0 || procIsClipboardFormatAvail.Find() != nil {
		return false
	}
	ok, _, _ := procIsClipboardFormatAvail.Call(format)
	return ok != 0
}

func clipboardFormatNameW(format uintptr) string {
	if format < 0xc000 || format > 0xffff {
		return ""
	}
	var buf [256]uint16
	n, _, _ := procGetClipboardFormatName.Call(format, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

func readWinClipboardBytes(format uintptr) ([]byte, bool) {
	if format == 0 {
		return nil, false
	}
	h, _, _ := procGetClipboardData.Call(format)
	if h == 0 {
		return nil, false
	}
	size, _, _ := procGlobalSize.Call(h)
	if size == 0 || size > maxClipboardReadBytes {
		return nil, false
	}
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		return nil, false
	}
	defer procGlobalUnlock.Call(h)
	ptr := *(*unsafe.Pointer)(unsafe.Pointer(&p))
	src := unsafe.Slice((*byte)(ptr), int(size))
	dst := make([]byte, len(src))
	copy(dst, src)
	return dst, true
}

func readWinDropFiles(h uintptr) []string {
	count, _, _ := procDragQueryFileW.Call(h, ^uintptr(0), 0, 0)
	if count == 0 {
		return nil
	}
	paths := make([]string, 0, count)
	var buf []uint16
	for i := uintptr(0); i < count; i++ {
		length, _, _ := procDragQueryFileW.Call(h, i, 0, 0)
		if length == 0 {
			continue
		}
		if cap(buf) < int(length)+1 {
			buf = make([]uint16, length+1)
		} else {
			buf = buf[:length+1]
		}
		copied, _, _ := procDragQueryFileW.Call(h, i, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if copied == 0 {
			continue
		}
		paths = append(paths, syscall.UTF16ToString(buf[:copied]))
	}
	return paths
}

func (windowsClipboardReader) ReadSnapshot(ctx context.Context) (clip.ClipboardSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return clip.ClipboardSnapshot{}, err
	}

	var (
		sensitive   bool
		formatCount int
		dropPaths   []string
		validFiles  []string
		pngRaw      []byte
		jpegRaw     []byte
		webpRaw     []byte
		gifRaw      []byte
		dibRaw      []byte
		textRaw     []byte
		ansiRaw     []byte
		hasText     bool
		hasANSI     bool
		hasAnyImg   bool
		openFailed  bool
	)

	// OpenClipboard and CloseClipboard MUST run on the same OS thread.
	func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		if !openWinClipboardRetry(ctx) {
			openFailed = true
			return
		}
		defer procCloseClipboard.Call()

		// 1. Check sensitive format markers before reading payloads.
		optOutFmt := fmtHistoryOpt()
		hasOptOut := false
		for f := uintptr(0); ; {
			procSetLastError.Call(0)
			next, _, _ := procEnumClipboardFormats.Call(f)
			if next == 0 {
				break
			}
			f = next
			formatCount++
			if optOutFmt != 0 && f == optOutFmt {
				hasOptOut = true
			}
			if name := clipboardFormatNameW(f); name != "" && isWinPresenceSensitive(name) {
				sensitive = true
				return
			}
		}
		if hasOptOut {
			data, ok := readWinClipboardBytes(optOutFmt)
			// Fail closed on missing, truncated, or zero DWORD values.
			if !ok || len(data) < 4 || binary.LittleEndian.Uint32(data[:4]) == 0 {
				sensitive = true
				return
			}
		}

		// 2. Snapshot file paths (CF_HDROP). If all exist and are non-empty,
		// skip reading huge multi-megabyte in-memory image formats to minimize
		// lock hold time and mid-write races.
		if winFormatAvailable(winCFHDrop) {
			hasAnyImg = true
			if h, _, _ := procGetClipboardData.Call(winCFHDrop); h != 0 {
				dropPaths = readWinDropFiles(h)
				for _, p := range dropPaths {
					if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Size() > 0 {
						validFiles = append(validFiles, p)
					}
				}
			}
		}
		if len(validFiles) > 0 {
			return
		}

		// 3. Snapshot in-memory image formats (prefer lossless PNG, then encoded
		// web formats, then DIB). Track availability even if GetClipboardData
		// transiently returns 0 during delayed rendering.
		tryRead := func(format uintptr) ([]byte, bool) {
			if !winFormatAvailable(format) {
				return nil, false
			}
			hasAnyImg = true
			return readWinClipboardBytes(format)
		}
		if b, ok := tryRead(fmtPNG()); ok {
			pngRaw = b
		} else if b, ok := tryRead(fmtImagePNG()); ok {
			pngRaw = b
		} else if b, ok := tryRead(fmtImageJPEG()); ok {
			jpegRaw = b
		} else if b, ok := tryRead(fmtImageJPG()); ok {
			jpegRaw = b
		} else if b, ok := tryRead(fmtImageWebP()); ok {
			webpRaw = b
		} else if b, ok := tryRead(fmtImageGIF()); ok {
			gifRaw = b
		} else if b, ok := tryRead(winCFDIBV5); ok {
			dibRaw = b
		} else if b, ok := tryRead(winCFDIB); ok {
			dibRaw = b
		}

		// 4. Snapshot text only if nothing else was captured yet.
		if len(dropPaths) == 0 && !hasAnyImg {
			textRaw, hasText = readWinClipboardBytes(winCFUnicodeText)
			if !hasText {
				ansiRaw, hasANSI = readWinClipboardBytes(winCFText)
			}
		}
	}()

	if openFailed {
		return clip.ClipboardSnapshot{Busy: true}, nil
	}
	if sensitive {
		return clip.ClipboardSnapshot{Sensitive: true}, nil
	}
	if len(validFiles) > 0 {
		return clip.ClipboardSnapshot{Files: validFiles}, nil
	}

	// Decode/validate in-memory images off the clipboard lock.
	if img := selectValidatedImageBytes(pngRaw, jpegRaw, webpRaw, gifRaw, dibRaw); len(img) > 0 {
		return clip.ClipboardSnapshot{ImageData: img}, nil
	}
	if hasAnyImg || len(dropPaths) > 0 {
		// An image/file format was present but not yet readable (e.g. mid-write);
		// signal Busy so the watcher retries briefly instead of dropping it forever.
		return clip.ClipboardSnapshot{Busy: true}, nil
	}

	if hasText {
		return clip.ClipboardSnapshot{Text: decodeWinUTF16Z(textRaw)}, nil
	}
	if hasANSI {
		return clip.ClipboardSnapshot{Text: decodeWinANSI(ansiRaw)}, nil
	}
	if formatCount > 0 {
		// Non-empty clipboard with no readable payload yet (e.g. WeChat still
		// populating formats); let the watcher retry a bounded number of times.
		return clip.ClipboardSnapshot{Busy: true}, nil
	}
	return clip.ClipboardSnapshot{}, nil
}

func selectValidatedImageBytes(pngRaw, jpegRaw, webpRaw, gifRaw, dibRaw []byte) []byte {
	if len(pngRaw) > 0 {
		if _, err := png.DecodeConfig(bytes.NewReader(pngRaw)); err == nil {
			return pngRaw
		}
	}
	if len(jpegRaw) >= 3 && bytes.HasPrefix(jpegRaw, []byte{0xff, 0xd8, 0xff}) {
		return jpegRaw
	}
	if len(webpRaw) >= 12 && bytes.Equal(webpRaw[0:4], []byte("RIFF")) && bytes.Equal(webpRaw[8:12], []byte("WEBP")) {
		return webpRaw
	}
	if len(gifRaw) >= 6 && (bytes.HasPrefix(gifRaw, []byte("GIF87a")) || bytes.HasPrefix(gifRaw, []byte("GIF89a"))) {
		return gifRaw
	}
	if len(dibRaw) > 0 {
		if out, err := dibToPNG(dibRaw); err == nil && len(out) > 0 {
			return out
		}
	}
	return nil
}

func decodeWinUTF16Z(raw []byte) string {
	if len(raw) < 2 {
		return ""
	}
	units := make([]uint16, 0, len(raw)/2)
	for i := 0; i+1 < len(raw); i += 2 {
		u := binary.LittleEndian.Uint16(raw[i:])
		if u == 0 {
			break
		}
		units = append(units, u)
	}
	if len(units) == 0 {
		return ""
	}
	return string(utf16.Decode(units))
}

func decodeWinANSI(data []byte) string {
	if end := bytes.IndexByte(data, 0); end >= 0 {
		data = data[:end]
	}
	if len(data) == 0 {
		return ""
	}
	size, _, _ := procMultiByteToWideChar.Call(0, 0, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), 0, 0)
	if size == 0 {
		return ""
	}
	buf := make([]uint16, int(size))
	written, _, _ := procMultiByteToWideChar.Call(0, 0, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), uintptr(unsafe.Pointer(&buf[0])), size)
	if written == 0 {
		return ""
	}
	return string(utf16.Decode(buf[:written]))
}
