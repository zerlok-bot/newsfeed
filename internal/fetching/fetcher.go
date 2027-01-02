// Package fetching polls the sources and stores their new entries.
package fetching

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/zerlok/newsfeed/internal/domain"
)

const (
	// telegramGap spreads the channels out, so they don't hit Telegram in a burst.
	telegramGap = 20 * time.Second

	// maxIdle bounds the sleep, so a source added meanwhile is noticed soon.
	maxIdle = time.Minute
)

// Reading is what a source answered. Entries and Validators are empty when
// Unchanged is set.
type Reading struct {
	Unchanged  bool
	Entries    []domain.Entry
	Validators domain.Validators
}

// Reader reads one kind of source.
type Reader interface {
	Read(ctx context.Context, src domain.Source) (Reading, error)
}

// Store keeps sources, posts and the site block.
type Store interface {
	Sources(ctx context.Context) ([]domain.Source, error)
	BlockedSites(ctx context.Context) (map[domain.Site]struct{}, error)
	Rules(ctx context.Context) ([]domain.Rule, error)
	// SavePosts skips the posts the source already has and returns how many it
	// added. It also decides which of them alert.
	SavePosts(ctx context.Context, id domain.SourceID, posts []domain.Post, validators domain.Validators, at time.Time) (int, error)
	MarkUnchanged(ctx context.Context, id domain.SourceID, at time.Time) error
	MarkFailed(ctx context.Context, id domain.SourceID, at time.Time) error
}

// Fetcher polls every source on its own interval.
type Fetcher struct {
	store   Store
	readers map[domain.SourceKind]Reader
	log     *slog.Logger
	now     func() time.Time
}

// New builds a fetcher. now is the clock, normally time.Now.
func New(store Store, readers map[domain.SourceKind]Reader, log *slog.Logger, now func() time.Time) *Fetcher {
	return &Fetcher{store: store, readers: readers, log: log, now: now}
}

// Run polls the sources one at a time until ctx is cancelled. Errors of a
// source or the store are logged and tried again later, so they don't end it.
func (f *Fetcher) Run(ctx context.Context) error {
	// The attempts are also kept in memory: if the store can't record one, the
	// source must still wait for its interval.
	attempts := map[domain.SourceID]time.Time{}
	for ctx.Err() == nil {
		wait := maxIdle
		sources, err := f.store.Sources(ctx)
		if ctx.Err() != nil {
			break
		}
		if err != nil {
			f.log.ErrorContext(ctx, "can't list sources", "error", err)
		} else if src, dueAt, ok := nextDue(sources, attempts); ok {
			wait = min(dueAt.Sub(f.now()), maxIdle)
			if wait <= 0 {
				attempts[src.ID] = f.now()
				f.pollAndLog(ctx, src)
				continue
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
	return nil
}

// Close has nothing to release: Run keeps nothing open when it returns.
func (*Fetcher) Close(context.Context) error { return nil }

// nextDue picks the source to poll next and says when. Telegram channels also
// keep telegramGap between each other.
func nextDue(sources []domain.Source, attempts map[domain.SourceID]time.Time) (next domain.Source, dueAt time.Time, ok bool) {
	lastPoll := func(src domain.Source) time.Time {
		if attempt := attempts[src.ID]; attempt.After(src.LastFetchedAt) {
			return attempt
		}
		return src.LastFetchedAt
	}
	var telegramFrom time.Time
	for _, src := range sources {
		if last := lastPoll(src); src.Kind == domain.KindTelegram && !last.IsZero() {
			if from := last.Add(telegramGap); from.After(telegramFrom) {
				telegramFrom = from
			}
		}
	}
	for _, src := range sources {
		var due time.Time
		if last := lastPoll(src); !last.IsZero() {
			due = last.Add(src.PollInterval())
		}
		if src.Kind == domain.KindTelegram && due.Before(telegramFrom) {
			due = telegramFrom
		}
		if !ok || due.Before(dueAt) {
			next, dueAt, ok = src, due, true
		}
	}
	return next, dueAt, ok
}

func (f *Fetcher) pollAndLog(ctx context.Context, src domain.Source) {
	log := f.log.With("source", src.ID, "kind", src.Kind, "url", src.URL)
	added, err := f.Poll(ctx, src)
	switch {
	case ctx.Err() != nil: // stopped halfway, which says nothing about the source
	case err != nil:
		log.WarnContext(ctx, "fetch failed", "error", err)
	default:
		log.InfoContext(ctx, "fetched", "new_posts", added)
	}
}

// Poll fetches one source now and returns how many new posts it stored.
func (f *Fetcher) Poll(ctx context.Context, src domain.Source) (int, error) {
	at := f.now()
	reading, err := f.read(ctx, src)
	if err != nil {
		if ctx.Err() != nil {
			return 0, err
		}
		return 0, errors.Join(err, f.store.MarkFailed(ctx, src.ID, at))
	}
	if reading.Unchanged {
		return 0, f.store.MarkUnchanged(ctx, src.ID, at)
	}
	blocked, err := f.store.BlockedSites(ctx)
	if err != nil {
		return 0, err
	}
	rules, err := f.rules(ctx)
	if err != nil {
		return 0, err
	}
	posts := f.accept(ctx, src, reading.Entries, blocked, at)
	for i, post := range posts {
		posts[i].Critical = rules.Match(post.Entry.Title, post.Entry.Summary)
	}
	return f.store.SavePosts(ctx, src.ID, posts, reading.Validators, at)
}

// rules reads the rules anew for each fetch, so a changed one applies at once. An
// invalid rule must not stop the news, so it is only logged.
func (f *Fetcher) rules(ctx context.Context) (domain.RuleSet, error) {
	stored, err := f.store.Rules(ctx)
	if err != nil {
		return domain.RuleSet{}, err
	}
	rules, err := domain.NewRuleSet(stored)
	if err != nil {
		f.log.WarnContext(ctx, "invalid rules ignored", "error", err)
	}
	return rules, nil
}

func (f *Fetcher) read(ctx context.Context, src domain.Source) (Reading, error) {
	reader, ok := f.readers[src.Kind]
	if !ok {
		return Reading{}, fmt.Errorf("no reader for source kind %q", src.Kind)
	}
	return reader.Read(ctx, src)
}

// accept drops the entries that must not be stored. One bad entry doesn't fail
// the others.
func (f *Fetcher) accept(ctx context.Context, src domain.Source, entries []domain.Entry, blocked map[domain.Site]struct{}, now time.Time) []domain.Post {
	var posts []domain.Post
	for _, entry := range entries {
		if entry.Expired(now) {
			continue
		}
		article, err := domain.NormalizeURL(entry.URL)
		if err != nil {
			f.log.WarnContext(ctx, "entry skipped", "source", src.ID, "guid", entry.GUID, "error", err)
			continue
		}
		if _, isBlocked := blocked[article.Site()]; isBlocked {
			continue
		}
		posts = append(posts, domain.Post{Entry: entry, Article: article})
	}
	return posts
}
