// Command newsfeed polls news sources, stores their entries in SQLite and deletes old
// ones.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/zerlok/newsfeed/internal/cleaning"
	"github.com/zerlok/newsfeed/internal/fetching"
	"github.com/zerlok/newsfeed/internal/sources"
	"github.com/zerlok/newsfeed/internal/storage"
)

const (
	requestTimeout = 30 * time.Second

	// shutdownLimit bounds the wait for the workers to stop and close. A cancelled
	// request or transaction ends well within it, and it is shorter than the 10
	// seconds after which Docker kills a container.
	shutdownLimit = 5 * time.Second
)

func main() {
	cfg, err := parseFlags(os.Args[1:], os.Stderr)
	switch {
	case errors.Is(err, flag.ErrHelp):
		return
	case err != nil:
		os.Exit(2)
	}

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// After the first signal the default handling is back, so a second one ends the
	// process at once.
	context.AfterFunc(ctx, stop)

	if err := run(ctx, cfg, log); err != nil {
		log.Error("newsfeed stopped", "error", err)
		os.Exit(1)
	}
	log.Info("newsfeed stopped")
}

func run(ctx context.Context, cfg config, log *slog.Logger) (err error) {
	db, err := storage.Open(ctx, cfg.dbPath)
	if err != nil {
		if ctx.Err() != nil && onlyCancelled(err) {
			return nil
		}
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()

	readers := sources.Readers(&http.Client{Timeout: requestTimeout})

	log.Info("newsfeed started", "db", cfg.dbPath, "cleanup", cfg.cleanup)
	return runWorkers(ctx, shutdownLimit,
		namedWorker{"fetcher", fetching.New(db, readers, log, time.Now)},
		namedWorker{"clean-up", cleaning.New(db, cfg.cleanup, log, time.Now)},
	)
}
