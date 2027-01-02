package domain

import "time"

// MaxEntryAge matches the retention of stored posts. A feed can serve an entry
// again after its post was deleted, and an older entry would then look new.
const MaxEntryAge = EventRetention

// Entry is one item as a source served it.
type Entry struct {
	GUID    string // the source's own id for the entry
	Title   string
	Summary string // plain text
	URL     string // the article the entry points to, absolute
	// ImageURL is empty when the entry has no photo.
	ImageURL string
	// PublishedAt is zero when the source gives no date.
	PublishedAt time.Time
}

// Expired reports whether the entry is too old to store. An undated entry never
// expires.
func (e Entry) Expired(now time.Time) bool {
	return !e.PublishedAt.IsZero() && e.PublishedAt.Before(now.Add(-MaxEntryAge))
}

// Post is an entry that passed the checks and is ready to be stored with its
// article.
type Post struct {
	Entry   Entry
	Article ArticleURL
	// Critical are the rules that apply to the entry, the strong matches first.
	Critical []RuleMatch
}
