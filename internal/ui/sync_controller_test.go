package ui

import (
	"testing"
	"time"
)

func TestSyncScheduleResolved(t *testing.T) {
	t.Run("defaults when unconfigured", func(t *testing.T) {
		debounce, minInterval, cooldown := (syncSchedule{}).resolved()
		if debounce != defaultSyncDebounce || minInterval != defaultSyncMinInterval || cooldown != defaultSyncManualCooldown {
			t.Fatalf("got (%v, %v, %v), want defaults (%v, %v, %v)",
				debounce, minInterval, cooldown,
				defaultSyncDebounce, defaultSyncMinInterval, defaultSyncManualCooldown)
		}
	})

	t.Run("clamps negative durations to zero when configured", func(t *testing.T) {
		s := syncSchedule{
			debounce:       -1 * time.Second,
			minInterval:    -2 * time.Second,
			manualCooldown: -3 * time.Second,
			configured:     true,
		}
		debounce, minInterval, cooldown := s.resolved()
		if debounce != 0 || minInterval != 0 || cooldown != 0 {
			t.Fatalf("got (%v, %v, %v), want all zero", debounce, minInterval, cooldown)
		}
	})

	t.Run("preserves configured positive values", func(t *testing.T) {
		s := syncSchedule{
			debounce:       250 * time.Millisecond,
			minInterval:    5 * time.Second,
			manualCooldown: 2 * time.Second,
			configured:     true,
		}
		debounce, minInterval, cooldown := s.resolved()
		if debounce != 250*time.Millisecond || minInterval != 5*time.Second || cooldown != 2*time.Second {
			t.Fatalf("got (%v, %v, %v), want (250ms, 5s, 2s)", debounce, minInterval, cooldown)
		}
	})
}

func TestNextAutoSyncDelay(t *testing.T) {
	base := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name           string
		now            time.Time
		lastAutoSyncAt time.Time
		rateLimitUntil time.Time
		minInterval    time.Duration
		want           time.Duration
	}{
		{
			name:        "first sync runs immediately",
			now:         base,
			minInterval: 60 * time.Second,
			want:        0,
		},
		{
			name:           "waits remaining minimum interval",
			now:            base.Add(20 * time.Second),
			lastAutoSyncAt: base,
			minInterval:    60 * time.Second,
			want:           40 * time.Second,
		},
		{
			name:           "rate limit backoff overrides shorter min interval",
			now:            base.Add(20 * time.Second),
			lastAutoSyncAt: base,
			rateLimitUntil: base.Add(90 * time.Second),
			minInterval:    60 * time.Second,
			want:           70 * time.Second,
		},
		{
			name:           "expired backoff and interval runs immediately",
			now:            base.Add(120 * time.Second),
			lastAutoSyncAt: base,
			rateLimitUntil: base.Add(90 * time.Second),
			minInterval:    60 * time.Second,
			want:           0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := nextAutoSyncDelay(tc.now, tc.lastAutoSyncAt, tc.rateLimitUntil, tc.minInterval)
			if got != tc.want {
				t.Fatalf("nextAutoSyncDelay() = %v, want %v", got, tc.want)
			}
		})
	}
}
