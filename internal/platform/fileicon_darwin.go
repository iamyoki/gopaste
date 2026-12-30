//go:build darwin

package platform

import (
	"context"
	"errors"
	"strings"

	"github.com/ebitengine/purego/objc"
	"github.com/nsgo-dev/nsgo/apple"

	"gopaste/internal/domain/clip"
)

type darwinFileIcon struct{}

var _ clip.FileIcon = darwinFileIcon{}

// NewFileIcon returns the macOS file-type icon extractor backed by NSWorkspace.
func NewFileIcon() clip.FileIcon { return darwinFileIcon{} }

func (darwinFileIcon) ExtractFileIcon(ctx context.Context, ext string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := loadDarwinAppKit(); err != nil {
		return nil, err
	}
	fileType := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ext)), ".")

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
		nsType := makeNSString(fileType)
		if nsType == 0 {
			extractErr = errors.New("platform: NSString allocation failed")
			return
		}
		icon := ws.Send(objc.RegisterName("iconForFileType:"), nsType)
		if icon == 0 {
			extractErr = errors.New("platform: iconForFileType returned nil")
			return
		}
		data, extractErr = nsImageToPNG(icon)
	})
	if extractErr != nil {
		return nil, extractErr
	}
	return data, nil
}
