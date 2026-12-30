//go:build !windows && !darwin

package platform

import "gopaste/internal/domain/clip"

// NewFileIcon returns nil on unsupported platforms.
func NewFileIcon() clip.FileIcon { return nil }
