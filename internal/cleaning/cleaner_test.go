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
	mutes   []time.Time // the times DeleteExpiredMutes was called with
	err     error
}

func (s *fakeStore) DeleteEvents(_ context.Context, before time.Time) (int, error) {
	s.cutoffs = append(s.cutoffs, before)
	return 0, s.err
}

func (s *fakeStore) DeleteExpiredMutes(_ context.Context, at time.Time) (int, error) {
	s.mutes = append(s.mutes, at)
	return 0, s.err
}

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	location, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return location
}

func TestRunCleansEveryDay(t *testing.T) {
	belgrade := zone(t, "Europe/Belgrade")
	// Belgrade moves from UTC+1 to UTC+2 in the night to March 29, at 02:00.
	belgradeDays := []time.Time{
		time.Date(2026, 3, 28, 3, 0, 0, 0, time.UTC),
		time.Date(2026, 3, 29, 2, 0, 0, 0, time.UTC),
		time.Date(2026, 3, 30, 2, 0, 0, 0, time.UTC),
	}
	tests := map[string]struct {
		schedule Schedule
		storeErr error
		want     []time.Time
	}{
		"across a clock change":              {Schedule{Hour: 4, Zone: belgrade}, nil, belgradeDays},
		"a failure doesn't end the schedule": {Schedule{Hour: 4, Zone: belgrade}, errors.New("disk full"), belgradeDays},
		"another time and zone": {Schedule{Hour: 23, Minute: 45, Zone: zone(t, "Asia/Tokyo")}, nil, []time.Time{
			time.Date(2026, 3, 27, 14, 45, 0, 0, time.UTC),
			time.Date(2026, 3, 28, 14, 45, 0, 0, time.UTC),
			time.Date(2026, 3, 29, 14, 45, 0, 0, time.UTC),
		}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			store := &fakeStore{err: tt.storeErr}
			synctest.Test(t, func(t *testing.T) {
				time.Sleep(time.Until(time.Date(2026, 3, 27, 12, 0, 0, 0, time.UTC)))
				ctx, cancel := context.WithTimeout(t.Context(), 3*24*time.Hour)
				defer cancel()
				cleaner := New(store, tt.schedule, slog.New(slog.DiscardHandler), time.Now)
				if err := errors.Join(cleaner.Run(ctx), cleaner.Close(t.Context())); err != nil {
					t.Error(err)
				}
			})
			var days []time.Time
			for _, cutoff := range store.cutoffs {
				days = append(days, cutoff.Add(domain.EventRetention).UTC().Truncate(time.Second))
			}
			if !slices.Equal(days, tt.want) {
				t.Errorf("cleaned at %v, want %v", days, tt.want)
			}
			for i, at := range store.mutes {
				if !at.Equal(store.cutoffs[i].Add(domain.EventRetention)) {
					t.Errorf("mutes cleaned as of %v", at)
				}
			}
			if len(store.mutes) != len(tt.want) {
				t.Errorf("mutes cleaned %d times", len(store.mutes))
			}
		})
	}
}

// slowStore takes a second to roll back when it is told to stop.
type slowStore struct{ rolledBack bool }

func (s *slowStore) DeleteEvents(ctx context.Context, _ time.Time) (int, error) {
	<-ctx.Done()
	time.Sleep(time.Second)
	s.rolledBack = true
	return 0, ctx.Err()
}

func (*slowStore) DeleteExpiredMutes(context.Context, time.Time) (int, error) { return 0, nil }

func TestCloseWaitsForACleanUpInProgress(t *testing.T) {
	tests := map[string]struct {
		limit          time.Duration
		want           error
		wantRolledBack bool
		wantTook       time.Duration
	}{
		"until it ends":              {time.Minute, nil, true, time.Second},
		"no longer than it may take": {time.Second / 2, context.DeadlineExceeded, false, time.Second / 2},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				store := &slowStore{}
				cleaner := New(store, Schedule{Hour: 4, Zone: time.UTC}, slog.New(slog.DiscardHandler), time.Now)
				ctx, cancel := context.WithTimeout(t.Context(), 24*time.Hour)
				defer cancel()
				if err := cleaner.Run(ctx); err != nil {
					t.Error(err)
				}

				closeCtx, cancelClose := context.WithTimeout(t.Context(), tt.limit)
				defer cancelClose()
				start := time.Now()
				if err := cleaner.Close(closeCtx); !errors.Is(err, tt.want) {
					t.Errorf("got %v, want %v", err, tt.want)
				}
				if took := time.Since(start); took != tt.wantTook || store.rolledBack != tt.wantRolledBack {
					t.Errorf("took %v, rolled back: %t", took, store.rolledBack)
				}
				time.Sleep(time.Minute) // lets the abandoned clean-up end
			})
		})
	}
}

func TestRunRejectsAnInvalidSchedule(t *testing.T) {
	for name, schedule := range map[string]Schedule{
		"hour": {Hour: 24, Zone: time.UTC},
		"zone": {Hour: 4},
	} {
		t.Run(name, func(t *testing.T) {
			cleaner := New(&fakeStore{}, schedule, slog.New(slog.DiscardHandler), time.Now)
			if err := cleaner.Run(t.Context()); err == nil {
				t.Error("accepted")
			}
			if err := cleaner.Close(t.Context()); err != nil {
				t.Errorf("close: %v", err)
			}
		})
	}
}
