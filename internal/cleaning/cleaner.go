// Package cleaning deletes the news that has gone quiet, once a day.
package cleaning

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/go-co-op/gocron/v2"

	"github.com/zerlok/newsfeed/internal/domain"
)

// Schedule is the time of day of the clean-up.
type Schedule struct {
	Hour, Minute uint
	Zone         *time.Location
}

func (s Schedule) String() string {
	return fmt.Sprintf("%02d:%02d %s", s.Hour, s.Minute, s.Zone)
}

// Store keeps the events.
type Store interface {
	// DeleteEvents deletes the events last seen before the given time with all
	// that belongs to them, and returns how many there were.
	DeleteEvents(ctx context.Context, before time.Time) (int, error)
}

// Cleaner deletes the events past their retention.
type Cleaner struct {
	store    Store
	schedule Schedule
	log      *slog.Logger
	now      func() time.Time
}

// New builds a cleaner. now is the clock, normally time.Now.
func New(store Store, schedule Schedule, log *slog.Logger, now func() time.Time) *Cleaner {
	return &Cleaner{store: store, schedule: schedule, log: log, now: now}
}

// Run cleans up every day on schedule until ctx is cancelled, then waits for a
// clean-up in progress to end. It fails if the schedule can't be set up or stopped;
// a failed clean-up is only logged, and the next day catches up.
func (c *Cleaner) Run(ctx context.Context) error {
	scheduler, err := gocron.NewScheduler(gocron.WithLocation(c.schedule.Zone))
	if err != nil {
		return fmt.Errorf("schedule clean-up: %w", err)
	}
	_, err = scheduler.NewJob(
		gocron.DailyJob(1, gocron.NewAtTimes(gocron.NewAtTime(c.schedule.Hour, c.schedule.Minute, 0))),
		gocron.NewTask(func() { c.cleanAndLog(ctx) }),
	)
	if err != nil {
		return errors.Join(fmt.Errorf("schedule clean-up: %w", err), scheduler.Shutdown())
	}
	scheduler.Start()
	<-ctx.Done()
	if err := scheduler.Shutdown(); err != nil {
		return fmt.Errorf("stop clean-up: %w", err)
	}
	return nil
}

func (c *Cleaner) cleanAndLog(ctx context.Context) {
	deleted, err := c.Clean(ctx)
	switch {
	case ctx.Err() != nil: // the service is stopping; the next day catches up
	case err != nil:
		c.log.ErrorContext(ctx, "clean-up failed", "deleted_events", deleted, "error", err)
	default:
		c.log.InfoContext(ctx, "cleaned up", "deleted_events", deleted)
	}
}

// Clean deletes the old events now and returns how many there were.
func (c *Cleaner) Clean(ctx context.Context) (int, error) {
	return c.store.DeleteEvents(ctx, c.now().Add(-domain.EventRetention))
}
