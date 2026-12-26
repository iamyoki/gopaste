package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/core"

	"gopaste/internal/domain/clip"
)

// ScopeSecrets adapts NSGo's OS keychain Secrets API to clip.Secrets.
// core.Secrets Get/Set/Delete are safe to invoke from any goroutine.
type ScopeSecrets struct {
	secrets core.Secrets
}

var _ clip.Secrets = (*ScopeSecrets)(nil)

// NewScopeSecrets constructs a ScopeSecrets backed by cx.Secrets().
func NewScopeSecrets(cx *core.Scope) *ScopeSecrets {
	return &ScopeSecrets{secrets: cx.Secrets()}
}

func (s *ScopeSecrets) Get(ctx context.Context, key string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	val, ok, err := s.secrets.Get(key)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", nil
	}
	return val, nil
}

func (s *ScopeSecrets) Set(ctx context.Context, key, value string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.secrets.Set(key, value)
}

func (s *ScopeSecrets) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.secrets.Delete(key)
}
