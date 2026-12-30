// Package domain holds the news feed's entities and rules. It knows nothing
// about HTTP, feed formats or SQL.
package domain

import (
	"fmt"
	"slices"
	"time"
)

// SourceID identifies a stored source.
type SourceID int64

// SourceKind says how a source is read.
type SourceKind string

const (
	KindFeed     SourceKind = "feed"
	KindHN       SourceKind = "hn"
	KindTelegram SourceKind = "telegram"
	KindPage     SourceKind = "page"
)

// SourceKinds returns every known kind.
func SourceKinds() []SourceKind {
	return []SourceKind{KindFeed, KindHN, KindTelegram, KindPage}
}

// ParseSourceKind rejects a kind this version doesn't know.
func ParseSourceKind(s string) (SourceKind, error) {
	if kind := SourceKind(s); slices.Contains(SourceKinds(), kind) {
		return kind, nil
	}
	return "", fmt.Errorf("unknown source kind %q", s)
}

const (
	// DefaultInterval applies to a source that sets no interval of its own.
	DefaultInterval = 15 * time.Minute

	// minTelegramInterval exists because Telegram's rate limits for channel
	// previews are undocumented.
	minTelegramInterval = 15 * time.Minute
)

// Source is one place news comes from.
type Source struct {
	ID        SourceID
	Kind      SourceKind
	URL       string
	Interval  time.Duration
	Selectors PageSelectors // set only for KindPage
	// Validators of the last response whose entries were stored.
	Validators Validators
	// LastFetchedAt is zero for a source that was never fetched.
	LastFetchedAt time.Time
	// ErrorCount is the number of failed fetches in a row.
	ErrorCount int
}

// PollInterval is the time to leave between two fetches of the source.
func (s Source) PollInterval() time.Duration {
	interval := s.Interval
	if interval <= 0 {
		interval = DefaultInterval
	}
	if s.Kind == KindTelegram {
		interval = max(interval, minTelegramInterval)
	}
	return interval
}

// PageSelectors are the CSS selectors that find the entries of a watched page.
// The n-th title belongs to the n-th link.
type PageSelectors struct {
	Title string
	Link  string
}

// Validators let a server answer that a resource hasn't changed.
type Validators struct {
	ETag         string
	LastModified string
}
