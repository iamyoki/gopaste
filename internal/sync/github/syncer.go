// Package github implements clip.Syncer using GitHub OAuth Device Flow and
// single-commit snapshot updates via the GitHub REST / Git Data API (see ADR-0002).
package github

import (
	"context"

	"gopaste/internal/domain/clip"
)

const (
	// DefaultMaxAutoImageBytes caps images included in automatic background sync.
	DefaultMaxAutoImageBytes int64 = 10 << 20
	// DefaultMaxManualUploadBytes caps Video/File Clips uploaded manually.
	DefaultMaxManualUploadBytes int64 = 25 << 20
)

// Syncer implements clip.Syncer.
type Syncer struct {
	secrets clip.Secrets
}

// NewSyncer constructs a Syncer backed by the provided Secrets port.
func NewSyncer(secrets clip.Secrets) *Syncer {
	return &Syncer{secrets: secrets}
}

func (s *Syncer) PushSnapshot(_ context.Context, _ []clip.Clip) error {
	return clip.ErrNotConfigured
}

func (s *Syncer) PullSnapshot(_ context.Context) ([]clip.Clip, error) {
	return nil, clip.ErrNotConfigured
}

// UploadMedia validates the pre-upload size cap before sending Video or File
// source content on demand.
func (s *Syncer) UploadMedia(_ context.Context, c clip.Clip, maxBytes int64) error {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxManualUploadBytes
	}
	if c.FileSize > maxBytes {
		return clip.ErrFileTooLarge
	}
	return clip.ErrNotConfigured
}
