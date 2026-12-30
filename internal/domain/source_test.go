package domain

import (
	"testing"
	"time"
)

func TestPollInterval(t *testing.T) {
	tests := map[string]struct {
		source Source
		want   time.Duration
	}{
		"default":            {Source{Kind: KindFeed}, 15 * time.Minute},
		"own interval":       {Source{Kind: KindFeed, Interval: time.Hour}, time.Hour},
		"feed can be faster": {Source{Kind: KindFeed, Interval: time.Minute}, time.Minute},
		"telegram can't":     {Source{Kind: KindTelegram, Interval: time.Minute}, 15 * time.Minute},
		"telegram slower":    {Source{Kind: KindTelegram, Interval: time.Hour}, time.Hour},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got := tt.source.PollInterval(); got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestParseSourceKind(t *testing.T) {
	for _, kind := range SourceKinds() {
		if got, err := ParseSourceKind(string(kind)); err != nil || got != kind {
			t.Errorf("%s: got %q, %v", kind, got, err)
		}
	}
	if got, err := ParseSourceKind("reddit"); err == nil {
		t.Errorf("unknown kind parsed as %q", got)
	}
}

func TestEntryExpired(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	tests := map[string]struct {
		published time.Time
		want      bool
	}{
		"undated":             {time.Time{}, false},
		"fresh":               {now.Add(-time.Hour), false},
		"exactly 30 days":     {now.Add(-MaxEntryAge), false},
		"just over 30 days":   {now.Add(-MaxEntryAge - time.Second), true},
		"dated in the future": {now.Add(time.Hour), false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got := (Entry{PublishedAt: tt.published}).Expired(now); got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}
