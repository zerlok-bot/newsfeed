package fetching

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zerlok/newsfeed/internal/domain"
)

// fakeStore keeps one fetch state per source, as the database does.
type fakeStore struct {
	sources []domain.Source
	blocked map[domain.Site]struct{}
	saved   []domain.Post
	rules   []domain.Rule
	// markErr makes every write fail.
	markErr error
}

func (s *fakeStore) Sources(context.Context) ([]domain.Source, error) {
	return slices.Clone(s.sources), nil
}

func (s *fakeStore) BlockedSites(context.Context) (map[domain.Site]struct{}, error) {
	return s.blocked, nil
}

func (s *fakeStore) Rules(context.Context) ([]domain.Rule, error) { return s.rules, nil }

func (s *fakeStore) SavePosts(_ context.Context, id domain.SourceID, posts []domain.Post, validators domain.Validators, at time.Time) (int, error) {
	s.saved = append(s.saved, posts...)
	return len(posts), s.update(id, func(src *domain.Source) {
		src.Validators, src.LastFetchedAt, src.ErrorCount = validators, at, 0
	})
}

func (s *fakeStore) MarkUnchanged(_ context.Context, id domain.SourceID, at time.Time) error {
	return s.update(id, func(src *domain.Source) { src.LastFetchedAt, src.ErrorCount = at, 0 })
}

func (s *fakeStore) MarkFailed(_ context.Context, id domain.SourceID, at time.Time) error {
	return s.update(id, func(src *domain.Source) { src.LastFetchedAt = at; src.ErrorCount++ })
}

func (s *fakeStore) update(id domain.SourceID, change func(*domain.Source)) error {
	if s.markErr != nil {
		return s.markErr
	}
	for i := range s.sources {
		if s.sources[i].ID == id {
			change(&s.sources[i])
		}
	}
	return nil
}

type readerFunc func(src domain.Source) (Reading, error)

func (f readerFunc) Read(_ context.Context, src domain.Source) (Reading, error) { return f(src) }

func newFetcher(store Store, read readerFunc, now func() time.Time) *Fetcher {
	readers := map[domain.SourceKind]Reader{}
	for _, kind := range domain.SourceKinds() {
		readers[kind] = read
	}
	return New(store, readers, slog.New(slog.DiscardHandler), now)
}

var noon = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

func TestPollFiltersEntries(t *testing.T) {
	store := &fakeStore{
		sources: []domain.Source{{ID: 1, Kind: domain.KindHN, ErrorCount: 3}},
		blocked: map[domain.Site]struct{}{"blocked.com": {}},
	}
	validators := domain.Validators{ETag: `"v1"`}
	fetcher := newFetcher(store, func(domain.Source) (Reading, error) {
		return Reading{Validators: validators, Entries: []domain.Entry{
			{GUID: "good", URL: "https://www.example.com/a/", PublishedAt: noon.Add(-time.Hour)},
			{GUID: "undated", URL: "https://example.com/b"},
			{GUID: "old", URL: "https://example.com/c", PublishedAt: noon.Add(-31 * 24 * time.Hour)},
			{GUID: "blocked", URL: "https://www.blocked.com/d"},
			{GUID: "broken", URL: "mailto:me@example.com"},
		}}, nil
	}, func() time.Time { return noon })

	added, err := fetcher.Poll(t.Context(), store.sources[0])
	if err != nil || added != 2 {
		t.Fatalf("added %d, %v", added, err)
	}
	var got []string
	for _, post := range store.saved {
		got = append(got, post.Entry.GUID+" "+post.Article.String())
	}
	if want := []string{"good https://example.com/a", "undated https://example.com/b"}; !slices.Equal(got, want) {
		t.Errorf("saved %v, want %v", got, want)
	}
	if src := store.sources[0]; src.Validators != validators || src.ErrorCount != 0 || !src.LastFetchedAt.Equal(noon) {
		t.Errorf("source state %+v", src)
	}
}

func TestPollOutcomes(t *testing.T) {
	down := errors.New("server is down")
	tests := map[string]struct {
		reading    Reading
		readErr    error
		wantErrors int
	}{
		"unchanged clears errors": {Reading{Unchanged: true}, nil, 0},
		"failure is counted":      {Reading{}, down, 3},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			validators := domain.Validators{ETag: `"v1"`}
			store := &fakeStore{sources: []domain.Source{{ID: 1, Kind: domain.KindFeed, ErrorCount: 2, Validators: validators}}}
			fetcher := newFetcher(store, func(domain.Source) (Reading, error) { return tt.reading, tt.readErr },
				func() time.Time { return noon })

			if _, err := fetcher.Poll(t.Context(), store.sources[0]); !errors.Is(err, tt.readErr) {
				t.Errorf("got %v, want %v", err, tt.readErr)
			}
			src := store.sources[0]
			if src.ErrorCount != tt.wantErrors || src.Validators != validators || !src.LastFetchedAt.Equal(noon) {
				t.Errorf("source state %+v", src)
			}
			if len(store.saved) != 0 {
				t.Errorf("saved %+v", store.saved)
			}
		})
	}
}

func TestPollCancelledIsNotAFailure(t *testing.T) {
	store := &fakeStore{sources: []domain.Source{{ID: 1, Kind: domain.KindFeed}}}
	ctx, cancel := context.WithCancel(t.Context())
	fetcher := newFetcher(store, func(domain.Source) (Reading, error) {
		cancel()
		return Reading{}, context.Canceled
	}, func() time.Time { return noon })

	if _, err := fetcher.Poll(ctx, store.sources[0]); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
	if src := store.sources[0]; src.ErrorCount != 0 || !src.LastFetchedAt.IsZero() {
		t.Errorf("source state %+v", src)
	}
}

// pollTimes runs the fetcher on a fake clock and returns when each source was
// polled, as time since the start.
func pollTimes(t *testing.T, store *fakeStore, runFor time.Duration) map[domain.SourceID][]time.Duration {
	polled := map[domain.SourceID][]time.Duration{}
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		fetcher := newFetcher(store, func(src domain.Source) (Reading, error) {
			polled[src.ID] = append(polled[src.ID], time.Since(start))
			return Reading{Unchanged: true}, nil
		}, time.Now)
		ctx, cancel := context.WithTimeout(t.Context(), runFor)
		defer cancel()
		if err := fetcher.Run(ctx); err != nil {
			t.Error(err)
		}
	})
	return polled
}

func TestRunSchedule(t *testing.T) {
	const minute = time.Minute
	tests := map[string]struct {
		store *fakeStore
		want  map[domain.SourceID][]time.Duration
	}{
		"each source on its own interval": {
			&fakeStore{sources: []domain.Source{
				{ID: 1, Kind: domain.KindFeed},
				{ID: 2, Kind: domain.KindFeed, Interval: 10 * minute},
			}},
			map[domain.SourceID][]time.Duration{1: {0, 15 * minute, 30 * minute}, 2: {0, 10 * minute, 20 * minute, 30 * minute}},
		},
		"telegram is staggered and never faster than 15 minutes": {
			&fakeStore{sources: []domain.Source{
				{ID: 1, Kind: domain.KindTelegram, Interval: minute},
				{ID: 2, Kind: domain.KindTelegram},
				{ID: 3, Kind: domain.KindFeed},
			}},
			map[domain.SourceID][]time.Duration{
				1: {0, 15 * minute, 30 * minute},
				2: {telegramGap, 15*minute + telegramGap, 30*minute + telegramGap},
				3: {0, 15 * minute, 30 * minute},
			},
		},
		"the interval holds when the store can't record the fetch": {
			&fakeStore{sources: []domain.Source{{ID: 1, Kind: domain.KindFeed}}, markErr: errors.New("disk full")},
			map[domain.SourceID][]time.Duration{1: {0, 15 * minute, 30 * minute}},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got := pollTimes(t, tt.store, 31*minute)
			for id, want := range tt.want {
				if !slices.Equal(got[id], want) {
					t.Errorf("source %d polled at %v, want %v", id, got[id], want)
				}
			}
		})
	}
}

func TestPollMatchesRules(t *testing.T) {
	store := &fakeStore{rules: []domain.Rule{
		{ID: 1, Kind: domain.RuleTitleRegex, Value: "("}, // must not stop the others
		{ID: 2, Kind: domain.RuleTool, Value: "ansible"},
		{ID: 3, Kind: domain.RuleWord, Value: "compromise"},
	}}
	read := func(domain.Source) (Reading, error) {
		return Reading{Entries: []domain.Entry{
			{GUID: "1", Title: "Ansible compromise", URL: "https://example.com/1"},
			{GUID: "2", Title: "Ansible", Summary: "No compromise", URL: "https://example.com/2"},
			{GUID: "3", Title: "Weather", URL: "https://example.com/3"},
		}}, nil
	}
	if added, err := newFetcher(store, read, func() time.Time { return noon }).Poll(t.Context(), domain.Source{ID: 1, Kind: domain.KindFeed}); err != nil || added != 3 {
		t.Fatalf("added %d, %v", added, err)
	}
	ref := domain.RuleRef{Rule: 2, Word: 3}
	for i, want := range [][]domain.RuleMatch{{{Ref: ref, Grade: domain.Strong}}, {{Ref: ref, Grade: domain.Borderline}}, nil} {
		if got := store.saved[i].Critical; !slices.Equal(got, want) {
			t.Errorf("post %d matches %v, want %v", i+1, got, want)
		}
	}
}
