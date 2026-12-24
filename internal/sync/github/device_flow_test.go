package github

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestDeviceFlowStartAndPoll(t *testing.T) {
	t.Run("handles authorization_pending and slow_down before succeeding", func(t *testing.T) {
		var attempts atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/login/device/code":
				if r.Method != http.MethodPost {
					t.Errorf("device code method = %s, want POST", r.Method)
				}
				if err := r.ParseForm(); err != nil {
					t.Errorf("ParseForm: %v", err)
				}
				if got := r.FormValue("client_id"); got != "test-client-id" {
					t.Errorf("client_id = %q, want test-client-id", got)
				}
				if got := r.FormValue("scope"); got != "repo" {
					t.Errorf("scope = %q, want repo", got)
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"device_code":      "dev-123",
					"user_code":        "ABCD-1234",
					"verification_uri": "https://github.com/login/device",
					"expires_in":       900,
					"interval":         1,
				})
			case "/login/oauth/access_token":
				if err := r.ParseForm(); err != nil {
					t.Errorf("ParseForm: %v", err)
				}
				if got := r.FormValue("device_code"); got != "dev-123" {
					t.Errorf("device_code = %q, want dev-123", got)
				}
				switch attempts.Add(1) {
				case 1:
					_ = json.NewEncoder(w).Encode(map[string]any{"error": "authorization_pending"})
				case 2:
					_ = json.NewEncoder(w).Encode(map[string]any{"error": "slow_down", "interval": 6})
				case 3:
					_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "gho_secret_token", "token_type": "bearer"})
				default:
					t.Errorf("unexpected extra poll attempt")
				}
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		syncer := NewSyncerWithConfig(nil, nil, Config{
			OAuthBaseURL: srv.URL,
			APIBaseURL:   srv.URL,
			ClientID:     "test-client-id",
			PollInterval: time.Millisecond,
		})

		code, err := syncer.StartDeviceFlow(context.Background())
		if err != nil {
			t.Fatalf("StartDeviceFlow: %v", err)
		}
		if code.UserCode != "ABCD-1234" || code.DeviceCode != "dev-123" || code.VerificationURI != "https://github.com/login/device" {
			t.Fatalf("unexpected device code: %+v", code)
		}

		var intervals []time.Duration
		tok, err := syncer.PollDeviceToken(context.Background(), code, func(next time.Duration) {
			intervals = append(intervals, next)
		})
		if err != nil {
			t.Fatalf("PollDeviceToken: %v", err)
		}
		if tok != "gho_secret_token" {
			t.Fatalf("token = %q, want gho_secret_token", tok)
		}
		if attempts.Load() != 3 {
			t.Fatalf("attempts = %d, want 3", attempts.Load())
		}
		if len(intervals) != 1 || intervals[0] < 5*time.Second {
			t.Fatalf("expected slow_down callback with >=5s interval, got %v", intervals)
		}
	})

	t.Run("returns ErrAccessDenied and ErrExpiredToken", func(t *testing.T) {
		for _, tc := range []struct {
			oauthErr string
			want     error
		}{
			{"access_denied", ErrAccessDenied},
			{"expired_token", ErrExpiredToken},
		} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"error": tc.oauthErr})
			}))
			syncer := NewSyncerWithConfig(nil, nil, Config{
				OAuthBaseURL: srv.URL,
				APIBaseURL:   srv.URL,
				ClientID:     "test-client-id",
				PollInterval: time.Millisecond,
			})
			_, err := syncer.PollDeviceToken(context.Background(), DeviceCode{DeviceCode: "dev-x", Interval: 1}, nil)
			srv.Close()
			if !errors.Is(err, tc.want) {
				t.Fatalf("oauthErr=%s got err=%v, want %v", tc.oauthErr, err, tc.want)
			}
		}
	})
}
