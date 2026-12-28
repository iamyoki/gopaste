//go:build !windows

package platform

import "gopaste/internal/domain/clip"

// NewClipboardReader returns nil on non-Windows platforms so the UI watcher
// uses NSGo's built-in System Clipboard API.
func NewClipboardReader() clip.ClipboardReader {
	return nil
}
