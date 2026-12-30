//go:build darwin

package platform

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/nsgo-dev/nsgo/apple"

	"gopaste/internal/domain/clip"
)

const (
	appKitFrameworkPath  = "/System/Library/Frameworks/AppKit.framework/AppKit"
	nsBitmapImageTypePNG = 4 // NSBitmapImageFileTypePNG
)

var (
	darwinIconOnce sync.Once
	darwinIconErr  error
)

func loadDarwinAppKit() error {
	darwinIconOnce.Do(func() {
		if _, err := purego.Dlopen(appKitFrameworkPath, purego.RTLD_LAZY|purego.RTLD_GLOBAL); err != nil {
			darwinIconErr = err
		}
	})
	return darwinIconErr
}

func makeNSString(s string) objc.ID {
	raw := append([]byte(s), 0)
	cls := objc.GetClass("NSString")
	if cls == 0 {
		return 0
	}
	res := objc.ID(cls).Send(objc.RegisterName("stringWithUTF8String:"), unsafe.Pointer(&raw[0]))
	runtime.KeepAlive(raw)
	return res
}

type darwinAppIcon struct{}

var _ clip.AppIcon = darwinAppIcon{}

// NewAppIcon returns the macOS source-application icon extractor backed by NSWorkspace.
func NewAppIcon() clip.AppIcon { return darwinAppIcon{} }

func (darwinAppIcon) ExtractIcon(ctx context.Context, sourceID string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(sourceID)
	if id == "" {
		return nil, errors.New("platform: empty source app id")
	}
	if err := loadDarwinAppKit(); err != nil {
		return nil, err
	}

	var data []byte
	var extractErr error
	apple.WithAutoreleasePool(func() {
		wsCls := objc.GetClass("NSWorkspace")
		if wsCls == 0 {
			extractErr = errors.New("platform: NSWorkspace unavailable")
			return
		}
		ws := objc.ID(wsCls).Send(objc.RegisterName("sharedWorkspace"))
		if ws == 0 {
			extractErr = errors.New("platform: NSWorkspace unavailable")
			return
		}
		nsID := makeNSString(id)
		if nsID == 0 {
			extractErr = errors.New("platform: NSString allocation failed")
			return
		}
		var appPath objc.ID
		if filepath.IsAbs(id) {
			appPath = nsID
		} else {
			appURL := ws.Send(objc.RegisterName("URLForApplicationWithBundleIdentifier:"), nsID)
			if appURL != 0 {
				appPath = appURL.Send(objc.RegisterName("path"))
			}
		}
		if appPath == 0 {
			extractErr = errors.New("platform: application not found for bundle id")
			return
		}
		icon := ws.Send(objc.RegisterName("iconForFile:"), appPath)
		if icon == 0 {
			extractErr = errors.New("platform: iconForFile returned nil")
			return
		}
		data, extractErr = nsImageToPNG(icon)
	})
	if extractErr != nil {
		return nil, extractErr
	}
	return data, nil
}

func nsImageToPNG(icon objc.ID) ([]byte, error) {
	tiff := icon.Send(objc.RegisterName("TIFFRepresentation"))
	if tiff == 0 {
		return nil, errors.New("platform: icon TIFFRepresentation failed")
	}
	repCls := objc.GetClass("NSBitmapImageRep")
	if repCls == 0 {
		return nil, errors.New("platform: NSBitmapImageRep unavailable")
	}
	rep := objc.ID(repCls).Send(objc.RegisterName("imageRepWithData:"), tiff)
	if rep == 0 {
		return nil, errors.New("platform: NSBitmapImageRep failed")
	}
	pngData := rep.Send(objc.RegisterName("representationUsingType:properties:"), uintptr(nsBitmapImageTypePNG), objc.ID(0))
	if pngData == 0 {
		return nil, errors.New("platform: PNG representation failed")
	}
	length := int(pngData.Send(objc.RegisterName("length")))
	if length <= 0 {
		return nil, errors.New("platform: empty PNG data")
	}
	ptr := objc.Send[unsafe.Pointer](pngData, objc.RegisterName("bytes"))
	if ptr == nil {
		return nil, errors.New("platform: nil PNG bytes")
	}
	return append([]byte(nil), unsafe.Slice((*byte)(ptr), length)...), nil
}
