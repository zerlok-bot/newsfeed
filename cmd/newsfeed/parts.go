package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// part is a piece of the service that works until its context is cancelled.
type part struct {
	name string
	run  func(ctx context.Context) error
}

// runParts runs the parts together until ctx is cancelled or one of them ends, then
// stops them all and waits for them, but no longer than limit. It returns the errors
// of all parts. Stopping because of the cancelled context is not an error; ending
// before that always is, because the service would go on without the part unnoticed.
func runParts(ctx context.Context, limit time.Duration, parts ...part) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()

	type result struct {
		name string
		err  error
	}
	results := make(chan result, len(parts)) // a part that outlives the limit can still end
	var running []string
	for _, p := range parts {
		running = append(running, p.name)
		go func() { results <- result{p.name, runPart(ctx, p)} }()
	}

	var (
		errs     []error
		stopping = ctx.Done()
		timeout  <-chan time.Time
	)
	for len(running) > 0 {
		select {
		case ended := <-results:
			running = slices.DeleteFunc(running, func(name string) bool { return name == ended.name })
			if ended.err != nil {
				errs = append(errs, ended.err)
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

func runPart(ctx context.Context, p part) error {
	err := p.run(ctx)
	stopped := ctx.Err() != nil
	switch {
	case stopped && (err == nil || onlyCancelled(err)):
		return nil
	case err == nil:
		return fmt.Errorf("%s: ended on its own", p.name)
	default:
		return fmt.Errorf("%s: %w", p.name, err)
	}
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
