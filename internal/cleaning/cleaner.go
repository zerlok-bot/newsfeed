// Package cleaning deletes the news that has gone quiet, once a night.
package cleaning

import (
	"context"
	"fmt"
	"log/slog"
	"time"
	_ "time/tzdata" // the host may have no time zone database

	"github.com/go-co-op/gocron/v2"

	"github.com/zerlok/newsfeed/internal/domain"
)

const (
	timeZone  = "Europe/Belgrade"
	nightHour = 4
)

// Store keeps the events.
type Store interface {
	// DeleteEvents deletes the events last seen before the given time with all
	// that belongs to them, and returns how many there were.
	DeleteEvents(ctx context.Context, before time.Time) (int, error)
}

// Cleaner deletes the events past their retention.
type Cleaner struct {
	store Store
	log   *slog.Logger
	now   func() time.Time
}

// New builds a cleaner. now is the clock, normally time.Now.
func New(store Store, log *slog.Logger, now func() time.Time) *Cleaner {
	return &Cleaner{store: store, log: log, now: now}
}

// Run cleans up every night at 04:00 Belgrade time until ctx is cancelled. It
// fails only if the schedule can't be set up.
func (c *Cleaner) Run(ctx context.Context) error {
	zone, err := time.LoadLocation(timeZone)
	if err != nil {
		return fmt.Errorf("schedule clean-up: %w", err)
	}
	scheduler, err := gocron.NewScheduler(gocron.WithLocation(zone))
	if err != nil {
		return fmt.Errorf("schedule clean-up: %w", err)
	}
	_, err = scheduler.NewJob(
		gocron.DailyJob(1, gocron.NewAtTimes(gocron.NewAtTime(nightHour, 0, 0))),
		gocron.NewTask(func() { c.cleanAndLog(ctx) }),
	)
	if err == nil {
		scheduler.Start()
		<-ctx.Done()
	}
	if stopErr := scheduler.Shutdown(); stopErr != nil {
		c.log.Warn("clean-up schedule didn't stop cleanly", "error", stopErr)
	}
	if err != nil {
		return fmt.Errorf("schedule clean-up: %w", err)
	}
	return nil
}

func (c *Cleaner) cleanAndLog(ctx context.Context) {
	deleted, err := c.Clean(ctx)
	switch {
	case ctx.Err() != nil: // the service is stopping; the next night catches up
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
