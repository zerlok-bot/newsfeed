package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zerlok/newsfeed/internal/storage"
)

const testLimit = 5 * time.Second

var (
	errDisk    = errors.New("disk full")
	errNetwork = errors.New("network down")
)

// fakeWorker counts the calls of Close. Without a close function it has nothing to
// release.
type fakeWorker struct {
	name   string
	run    func(ctx context.Context) error
	close  func(ctx context.Context) error
	ended  bool // Run has returned
	closed int
}

func (w *fakeWorker) Run(ctx context.Context) error {
	defer func() { w.ended = true }()
	return w.run(ctx)
}

func (w *fakeWorker) Close(ctx context.Context) error {
	w.closed++
	switch {
	case !w.ended:
		return errors.New("closed while running")
	case ctx.Err() != nil:
		return errors.New("closed without any time left")
	case w.close == nil:
		return nil
	default:
		return w.close(ctx)
	}
}

func (w *fakeWorker) closing(close func(ctx context.Context) error) *fakeWorker {
	w.close = close
	return w
}

func named(workers []*fakeWorker) []namedWorker {
	var all []namedWorker
	for _, w := range workers {
		all = append(all, namedWorker{w.name, w})
	}
	return all
}

// fails returns a worker that fails by itself after a minute.
func fails(name string, err error) *fakeWorker {
	return &fakeWorker{name: name, run: func(context.Context) error {
		time.Sleep(time.Minute)
		return err
	}}
}

// stops returns a worker that takes a second to stop when told to, then returns what
// result makes of the context's error.
func stops(name string, result func(cancelled error) error) *fakeWorker {
	return &fakeWorker{name: name, run: func(ctx context.Context) error {
		<-ctx.Done()
		time.Sleep(time.Second)
		return result(ctx.Err())
	}}
}

func closesWith(err error) func(context.Context) error {
	return func(context.Context) error { return err }
}

// hangs is a Close that ends only when its time is over.
func hangs(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

func cleanly(error) error { return nil }

func TestRunWorkers(t *testing.T) {
	const hour = time.Hour // when the service is told to stop
	tests := map[string]struct {
		workers  []*fakeWorker
		want     []error
		wantText string
		wantTook time.Duration
	}{
		"cancelling stops everything without an error": {
			workers: []*fakeWorker{
				stops("a", cleanly),
				stops("b", func(cancelled error) error { return cancelled }),
				stops("c", func(cancelled error) error { return fmt.Errorf("read: %w", cancelled) }),
			},
			wantTook: hour + time.Second,
		},
		"a failed worker stops the others": {
			workers:  []*fakeWorker{fails("a", errDisk), stops("b", cleanly)},
			want:     []error{errDisk},
			wantText: "a: disk full",
			wantTook: time.Minute + time.Second,
		},
		"both errors are reported": {
			workers:  []*fakeWorker{fails("a", errDisk), stops("b", func(error) error { return errNetwork })},
			want:     []error{errDisk, errNetwork},
			wantText: "a: disk full\nb: network down",
			wantTook: time.Minute + time.Second,
		},
		"an error while stopping is reported": {
			workers:  []*fakeWorker{stops("a", func(cancelled error) error { return errors.Join(cancelled, errDisk) })},
			want:     []error{errDisk},
			wantText: "a: context canceled\ndisk full",
			wantTook: hour + time.Second,
		},
		"a worker that ends on its own stops the others": {
			workers:  []*fakeWorker{fails("a", nil), stops("b", cleanly)},
			wantText: "a: ended on its own",
			wantTook: time.Minute + time.Second,
		},
		"a cancellation of its own is a failure": {
			workers:  []*fakeWorker{fails("a", context.Canceled), stops("b", cleanly)},
			wantText: "a: context canceled",
			wantTook: time.Minute + time.Second,
		},
		"an error while closing is reported": {
			workers:  []*fakeWorker{stops("a", cleanly).closing(closesWith(errDisk)), stops("b", cleanly)},
			want:     []error{errDisk},
			wantText: "a: close: disk full",
			wantTook: hour + time.Second,
		},
		"errors of running and closing are both reported": {
			workers:  []*fakeWorker{fails("a", errDisk).closing(closesWith(errNetwork)), stops("b", cleanly)},
			want:     []error{errDisk, errNetwork},
			wantText: "a: disk full\na: close: network down",
			wantTook: time.Minute + time.Second,
		},
		"a close that hangs is given up after a signal": {
			workers:  []*fakeWorker{stops("a", cleanly).closing(hangs), stops("b", cleanly)},
			wantText: "still running 5s after the stop: a",
			wantTook: hour + testLimit,
		},
		"a close that hangs neither hides the failure nor delays the others": {
			workers:  []*fakeWorker{fails("a", errDisk).closing(hangs), stops("b", cleanly)},
			want:     []error{errDisk},
			wantText: "a: disk full\nstill running 5s after the stop: a",
			wantTook: time.Minute + testLimit,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				defer time.AfterFunc(hour, cancel).Stop()
				start := time.Now()

				err := runWorkers(ctx, testLimit, named(tt.workers)...)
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
				for _, w := range tt.workers {
					if w.closed != 1 {
						t.Errorf("%s closed %d times", w.name, w.closed)
					}
				}
			})
		})
	}
}

func TestRunWorkersGivesUpOnAStuckWorker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		defer close(release)
		stuck := &fakeWorker{name: "stuck", run: func(context.Context) error { <-release; return nil }}
		failed, stopped := fails("a", errDisk), stops("b", cleanly)
		start := time.Now()

		err := runWorkers(t.Context(), testLimit, named([]*fakeWorker{stuck, failed, stopped})...)
		if want := "a: disk full\nstill running 5s after the stop: stuck"; errorText(err) != want {
			t.Errorf("got %q, want %q", errorText(err), want)
		}
		if took := time.Since(start); took != time.Minute+testLimit {
			t.Errorf("took %v", took)
		}
		if stuck.closed != 0 || failed.closed != 1 || stopped.closed != 1 {
			t.Errorf("closed %d, %d and %d times, want 0, 1 and 1", stuck.closed, failed.closed, stopped.closed)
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
	cfg, err := parseConfig([]string{"-db", filepath.Join(t.TempDir(), "news.db")}, environment(nil), &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := run(ctx, cfg, slog.New(slog.DiscardHandler)); err != nil {
		t.Error(err)
	}
}

func TestRunRejectsAnInvalidRule(t *testing.T) {
	if testing.Short() {
		t.Skip("needs a database file")
	}
	path := filepath.Join(t.TempDir(), "news.db")
	db, err := storage.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(`INSERT INTO rule (kind, value) VALUES ('title_regex', 'a(b')`); err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	cfg, err := parseConfig([]string{"-db", path}, environment(nil), &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), cfg, slog.New(slog.DiscardHandler)); err == nil || !strings.Contains(err.Error(), `title_regex "a(b"`) {
		t.Errorf("got %v", err)
	}
}
