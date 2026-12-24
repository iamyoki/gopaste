package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"gopaste/internal/domain/clip"
)

var (
	// ErrAuthorizationPending means the user has not completed authorization yet.
	ErrAuthorizationPending = errors.New("github sync: authorization pending")
	// ErrSlowDown means GitHub asked the client to slow down polling.
	ErrSlowDown = errors.New("github sync: slow down polling")
	// ErrExpiredToken means the device_code expired before authorization completed.
	ErrExpiredToken = errors.New("github sync: device code expired")
	// ErrAccessDenied means the user declined authorization in the browser.
	ErrAccessDenied = errors.New("github sync: access denied")
	// ErrNotAuthenticated means no GitHub token is stored in Secrets.
	ErrNotAuthenticated = errors.New("github sync: not authenticated")
)

const deviceFlowGrantType = "urn:ietf:params:oauth:grant-type:device_code"

// DeviceCode holds the response from GitHub's /login/device/code endpoint.
type DeviceCode struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

type tokenResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	Scope       string `json:"scope"`
	Error       string `json:"error"`
	ErrorDesc   string `json:"error_description"`
	Interval    int    `json:"interval"`
}

// StartDeviceFlow initiates GitHub OAuth Device Flow and returns the code the
// user should enter at VerificationURI.
func (s *Syncer) StartDeviceFlow(ctx context.Context) (DeviceCode, error) {
	if strings.TrimSpace(s.cfg.ClientID) == "" {
		return DeviceCode{}, clip.ErrNotConfigured
	}
	form := url.Values{
		"client_id": {s.cfg.ClientID},
		"scope":     {"repo"},
	}
	endpoint := strings.TrimRight(s.cfg.OAuthBaseURL, "/") + "/login/device/code"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return DeviceCode{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := s.httpClient().Do(req)
	if err != nil {
		return DeviceCode{}, fmt.Errorf("github sync: start device flow: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return DeviceCode{}, fmt.Errorf("github sync: read device code response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return DeviceCode{}, fmt.Errorf("github sync: device code HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var dc DeviceCode
	if err := json.Unmarshal(body, &dc); err != nil {
		return DeviceCode{}, fmt.Errorf("github sync: parse device code response: %w", err)
	}
	if dc.DeviceCode == "" || dc.UserCode == "" {
		return DeviceCode{}, fmt.Errorf("github sync: incomplete device code response: %s", strings.TrimSpace(string(body)))
	}
	if dc.Interval <= 0 {
		dc.Interval = 5
	}
	return dc, nil
}

// ExchangeDeviceCode performs a single poll against /login/oauth/access_token.
// On ErrSlowDown, nextInterval holds the advised backoff interval.
func (s *Syncer) ExchangeDeviceCode(ctx context.Context, deviceCode string) (string, time.Duration, error) {
	if strings.TrimSpace(s.cfg.ClientID) == "" {
		return "", 0, clip.ErrNotConfigured
	}
	form := url.Values{
		"client_id":   {s.cfg.ClientID},
		"device_code": {deviceCode},
		"grant_type":  {deviceFlowGrantType},
	}
	endpoint := strings.TrimRight(s.cfg.OAuthBaseURL, "/") + "/login/oauth/access_token"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := s.httpClient().Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("github sync: poll token: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", 0, fmt.Errorf("github sync: read token response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", 0, fmt.Errorf("github sync: token HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var tr tokenResponse
	if err := json.Unmarshal(body, &tr); err != nil {
		return "", 0, fmt.Errorf("github sync: parse token response: %w", err)
	}
	if tr.AccessToken != "" {
		return tr.AccessToken, 0, nil
	}
	switch tr.Error {
	case "authorization_pending":
		return "", 0, ErrAuthorizationPending
	case "slow_down":
		var next time.Duration
		if tr.Interval > 0 {
			next = time.Duration(tr.Interval) * time.Second
		}
		return "", next, ErrSlowDown
	case "expired_token":
		return "", 0, ErrExpiredToken
	case "access_denied":
		return "", 0, ErrAccessDenied
	case "":
		return "", 0, errors.New("github sync: empty token response")
	default:
		if tr.ErrorDesc != "" {
			return "", 0, fmt.Errorf("github sync: oauth error %s: %s", tr.Error, tr.ErrorDesc)
		}
		return "", 0, fmt.Errorf("github sync: oauth error %s", tr.Error)
	}
}

// PollDeviceToken polls GitHub until the user completes authorization, declines,
// the code expires, or ctx is cancelled. When GitHub responds with slow_down,
// onSlowDown (if non-nil) is invoked with the recommended interval.
func (s *Syncer) PollDeviceToken(ctx context.Context, code DeviceCode, onSlowDown func(time.Duration)) (string, error) {
	interval := time.Duration(code.Interval) * time.Second
	if interval <= 0 {
		interval = 5 * time.Second
	}
	waitInterval := interval
	if s.cfg.PollInterval > 0 {
		waitInterval = s.cfg.PollInterval
	}

	var deadline time.Time
	if code.ExpiresIn > 0 {
		deadline = time.Now().Add(time.Duration(code.ExpiresIn) * time.Second)
	}

	for {
		if !deadline.IsZero() && time.Now().After(deadline) {
			return "", ErrExpiredToken
		}
		timer := time.NewTimer(waitInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return "", ctx.Err()
		case <-timer.C:
		}

		token, suggested, err := s.ExchangeDeviceCode(ctx, code.DeviceCode)
		if err == nil {
			return token, nil
		}
		switch {
		case errors.Is(err, ErrAuthorizationPending):
			continue
		case errors.Is(err, ErrSlowDown):
			if suggested > interval {
				interval = suggested
			} else {
				interval += 5 * time.Second
			}
			if s.cfg.PollInterval == 0 {
				waitInterval = interval
			}
			if onSlowDown != nil {
				onSlowDown(interval)
			}
			continue
		default:
			return "", err
		}
	}
}
