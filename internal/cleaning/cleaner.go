// Package cleaning deletes the news that has gone quiet and the mutes that have ended,
// once a day.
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

// Store keeps the events and mutes.
type Store interface {
	// DeleteEvents deletes the events last seen before the given time with all
	// that belongs to them, and returns how many there were.
	DeleteEvents(ctx context.Context, before time.Time) (int, error)
	// DeleteExpiredMutes deletes the mutes that have ended, and returns how many there
	// were.
	DeleteExpiredMutes(ctx context.Context, at time.Time) (int, error)
}

// Cleaner deletes the events past their retention and the ended mutes.
type Cleaner struct {
	store    Store
	schedule Schedule
	log      *slog.Logger
	now      func() time.Time

	scheduler gocron.Scheduler // set by Run, shut down by Close
}

// New builds a cleaner. now is the clock, normally time.Now.
func New(store Store, schedule Schedule, log *slog.Logger, now func() time.Time) *Cleaner {
	return &Cleaner{store: store, schedule: schedule, log: log, now: now}
}

// Run cleans up every day on schedule until ctx is cancelled, which also cancels a
// clean-up in progress. It fails if the schedule can't be set up; a failed clean-up
// is only logged, and the next day catches up. Close must follow.
func (c *Cleaner) Run(ctx context.Context) error {
	scheduler, err := gocron.NewScheduler(gocron.WithLocation(c.schedule.Zone))
	if err != nil {
		return fmt.Errorf("schedule clean-up: %w", err)
	}
	c.scheduler = scheduler
	_, err = scheduler.NewJob(
		gocron.DailyJob(1, gocron.NewAtTimes(gocron.NewAtTime(c.schedule.Hour, c.schedule.Minute, 0))),
		gocron.NewTask(func() { c.cleanAndLog(ctx) }),
	)
	if err != nil {
		return fmt.Errorf("schedule clean-up: %w", err)
	}
	scheduler.Start()
	<-ctx.Done()
	return nil
}

// Close shuts the schedule down after Run has returned. It waits until a clean-up in
// progress has ended or ctx is cancelled.
func (c *Cleaner) Close(ctx context.Context) error {
	if c.scheduler == nil { // Run failed before there was one
		return nil
	}
	return c.scheduler.ShutdownWithContext(ctx)
}

func (c *Cleaner) cleanAndLog(ctx context.Context) {
	events, mutes, err := c.Clean(ctx)
	switch {
	case ctx.Err() != nil: // the service is stopping; the next day catches up
	case err != nil:
		c.log.ErrorContext(ctx, "clean-up failed", "deleted_events", events, "deleted_mutes", mutes, "error", err)
	default:
		c.log.InfoContext(ctx, "cleaned up", "deleted_events", events, "deleted_mutes", mutes)
	}
}

// Clean deletes the old events and ended mutes now and returns how many there were. A
// failure of one doesn't keep the other.
func (c *Cleaner) Clean(ctx context.Context) (events, mutes int, err error) {
	now := c.now()
	mutes, mutesErr := c.store.DeleteExpiredMutes(ctx, now)
	events, eventsErr := c.store.DeleteEvents(ctx, now.Add(-domain.EventRetention))
	return events, mutes, errors.Join(mutesErr, eventsErr)
}
