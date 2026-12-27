package platform

import "os"

import "gopaste/internal/domain/clip"

type osFileAccess struct{}

var _ clip.FileAccess = osFileAccess{}

// NewFileAccess returns a host-filesystem implementation of clip.FileAccess.
func NewFileAccess() clip.FileAccess { return osFileAccess{} }

func (osFileAccess) ReadFile(path string) ([]byte, error) {
	return os.ReadFile(path)
}

func (osFileAccess) StatFile(path string) (int64, bool) {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return 0, false
	}
	return info.Size(), true
}
