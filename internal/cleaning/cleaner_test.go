package cleaning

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

type fakeStore struct {
	cutoffs []time.Time
	err     error
}

func (s *fakeStore) DeleteEvents(_ context.Context, before time.Time) (int, error) {
	s.cutoffs = append(s.cutoffs, before)
	return 0, s.err
}

func TestRunCleansEveryNight(t *testing.T) {
	for name, storeErr := range map[string]error{"success": nil, "a failure doesn't end the schedule": errors.New("disk full")} {
		t.Run(name, func(t *testing.T) {
			store := &fakeStore{err: storeErr}
			synctest.Test(t, func(t *testing.T) {
				// Belgrade moves from UTC+1 to UTC+2 in the night to March 29.
				time.Sleep(time.Until(time.Date(2026, 3, 27, 12, 0, 0, 0, time.UTC)))
				ctx, cancel := context.WithTimeout(t.Context(), 3*24*time.Hour)
				defer cancel()
				if err := New(store, slog.New(slog.DiscardHandler), time.Now).Run(ctx); err != nil {
					t.Error(err)
				}
			})
			var nights []time.Time
			for _, cutoff := range store.cutoffs {
				nights = append(nights, cutoff.Add(domain.EventRetention).UTC().Truncate(time.Second))
			}
			want := []time.Time{
				time.Date(2026, 3, 28, 3, 0, 0, 0, time.UTC),
				time.Date(2026, 3, 29, 2, 0, 0, 0, time.UTC),
				time.Date(2026, 3, 30, 2, 0, 0, 0, time.UTC),
			}
			if !slices.Equal(nights, want) {
				t.Errorf("cleaned at %v, want %v", nights, want)
			}
		})
	}
}
