package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const testLimit = 5 * time.Second

var (
	errDisk    = errors.New("disk full")
	errNetwork = errors.New("network down")
)

// fails returns a part that fails by itself after a minute.
func fails(name string, err error) part {
	return part{name, func(context.Context) error {
		time.Sleep(time.Minute)
		return err
	}}
}

// stops returns a part that takes a second to stop when told to, then returns what
// result makes of the context's error.
func stops(name string, result func(cancelled error) error) part {
	return part{name, func(ctx context.Context) error {
		<-ctx.Done()
		time.Sleep(time.Second)
		return result(ctx.Err())
	}}
}

func cleanly(error) error { return nil }

func TestRunParts(t *testing.T) {
	const hour = time.Hour // when the service is told to stop
	tests := map[string]struct {
		parts    []part
		want     []error
		wantText string
		wantTook time.Duration
	}{
		"cancelling stops everything without an error": {
			parts: []part{
				stops("a", cleanly),
				stops("b", func(cancelled error) error { return cancelled }),
				stops("c", func(cancelled error) error { return fmt.Errorf("read: %w", cancelled) }),
			},
			wantTook: hour + time.Second,
		},
		"a failed part stops the others": {
			parts:    []part{fails("a", errDisk), stops("b", cleanly)},
			want:     []error{errDisk},
			wantText: "a: disk full",
			wantTook: time.Minute + time.Second,
		},
		"both errors are reported": {
			parts:    []part{fails("a", errDisk), stops("b", func(error) error { return errNetwork })},
			want:     []error{errDisk, errNetwork},
			wantText: "a: disk full\nb: network down",
			wantTook: time.Minute + time.Second,
		},
		"an error while stopping is reported": {
			parts:    []part{stops("a", func(cancelled error) error { return errors.Join(cancelled, errDisk) })},
			want:     []error{errDisk},
			wantText: "a: context canceled\ndisk full",
			wantTook: hour + time.Second,
		},
		"a part that ends on its own stops the others": {
			parts:    []part{fails("a", nil), stops("b", cleanly)},
			wantText: "a: ended on its own",
			wantTook: time.Minute + time.Second,
		},
		"a cancellation of its own is a failure": {
			parts:    []part{fails("a", context.Canceled), stops("b", cleanly)},
			wantText: "a: context canceled",
			wantTook: time.Minute + time.Second,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				defer time.AfterFunc(hour, cancel).Stop()
				start := time.Now()

				err := runParts(ctx, testLimit, tt.parts...)
				for _, want := range tt.want {
					if !errors.Is(err, want) {
						t.Errorf("got %v, want %v in it", err, want)
					}
				}
				if text := errorText(err); text != tt.wantText {
					t.Errorf("got %q, want %q", text, tt.wantText)
				}
				if took := time.Since(start); took != tt.wantTook {
					t.Errorf("took %v, want %v", took, tt.wantTook)
				}
			})
		})
	}
}

func TestRunPartsGivesUpOnAStuckPart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		defer close(release)
		stuck := part{"stuck", func(context.Context) error { <-release; return nil }}
		start := time.Now()

		err := runParts(t.Context(), testLimit, stuck, fails("a", errDisk), stops("b", cleanly))
		if want := "a: disk full\nstill running 5s after the stop: stuck"; errorText(err) != want {
			t.Errorf("got %q, want %q", errorText(err), want)
		}
		if took := time.Since(start); took != time.Minute+testLimit {
			t.Errorf("took %v", took)
		}
	})
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestRunStoppedWhileOpeningTheDatabase(t *testing.T) {
	cfg, err := parseFlags([]string{"-db", filepath.Join(t.TempDir(), "news.db")}, &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := run(ctx, cfg, slog.New(slog.DiscardHandler)); err != nil {
		t.Error(err)
	}
}
