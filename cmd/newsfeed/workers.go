package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// worker is a piece of the service that works until it is told to stop.
type worker interface {
	// Run works until ctx is cancelled, or fails.
	Run(ctx context.Context) error

	// Close releases what Run has set up. It is called once, after Run has returned,
	// whether or not Run failed, so it needs no protection against a second call or
	// a concurrent Run. A Run that outlives the time to stop is abandoned without it.
	// Its ctx is not the one of Run: it is cancelled only when that time is over, and
	// Close must not go on after that.
	Close(ctx context.Context) error
}

// namedWorker is a worker with the name its errors are reported under.
type namedWorker struct {
	name string
	worker
}

// runWorkers runs the workers together until ctx is cancelled or one of them ends,
// then stops and closes them all. It waits for that no longer than limit, which
// covers both steps. It returns the errors of all workers. Stopping because of the
// cancelled context is not an error; ending before that always is, because the
// service would go on without the worker unnoticed.
func runWorkers(ctx context.Context, limit time.Duration, workers ...namedWorker) error {
	closeCtx, expire := context.WithCancel(context.WithoutCancel(ctx))
	defer expire()
	ctx, stop := context.WithCancel(ctx)
	defer stop()

	type result struct {
		name   string
		err    error
		closed bool
	}
	// Each worker sends two results, and one that outlives the limit can still send them.
	results := make(chan result, 2*len(workers))
	var running []string
	for _, w := range workers {
		running = append(running, w.name)
		go func() {
			// Sent before Close, so that a slow Close doesn't delay the stop of the
			// others or hide why the worker failed.
			results <- result{name: w.name, err: runWorker(ctx, w)}
			results <- result{name: w.name, err: closeWorker(closeCtx, w), closed: true}
		}()
	}

	var (
		errs     []error
		stopping = ctx.Done()
		timeout  <-chan time.Time
	)
	for len(running) > 0 {
		select {
		case res := <-results:
			if res.closed {
				running = slices.DeleteFunc(running, func(name string) bool { return name == res.name })
			}
			if res.err != nil {
				errs = append(errs, res.err)
				stop()
			}
		case <-stopping:
			stopping = nil
			timeout = time.After(limit)
		case <-timeout:
			errs = append(errs, fmt.Errorf("still running %s after the stop: %s", limit, strings.Join(running, ", ")))
			return errors.Join(errs...)
		}
	}
	return errors.Join(errs...)
}

func runWorker(ctx context.Context, w namedWorker) error {
	err := w.Run(ctx)
	stopped := ctx.Err() != nil
	switch {
	case stopped && (err == nil || onlyCancelled(err)):
		return nil
	case err == nil:
		return fmt.Errorf("%s: ended on its own", w.name)
	default:
		return fmt.Errorf("%s: %w", w.name, err)
	}
}

func closeWorker(ctx context.Context, w namedWorker) error {
	if err := w.Close(ctx); err != nil {
		return fmt.Errorf("%s: close: %w", w.name, err)
	}
	return nil
}

// onlyCancelled tells whether err is nothing but a cancelled context. Unlike
// errors.Is, it doesn't overlook another error joined with it.
func onlyCancelled(err error) bool {
	if err == context.Canceled {
		return true
	}
	switch err := err.(type) {
	case interface{ Unwrap() error }:
		return onlyCancelled(err.Unwrap())
	case interface{ Unwrap() []error }:
		return !slices.ContainsFunc(err.Unwrap(), func(err error) bool { return !onlyCancelled(err) })
	default:
		return false
	}
}
