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
	"sync"
	"syscall"
	"time"

	"github.com/zerlok/newsfeed/internal/cleaning"
	"github.com/zerlok/newsfeed/internal/fetching"
	"github.com/zerlok/newsfeed/internal/sources"
	"github.com/zerlok/newsfeed/internal/storage"
)

const requestTimeout = 30 * time.Second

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
	defer stop()

	if err := run(ctx, cfg, log); err != nil {
		log.Error("newsfeed stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cfg config, log *slog.Logger) (err error) {
	db, err := storage.Open(ctx, cfg.dbPath)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()

	readers := sources.Readers(&http.Client{Timeout: requestTimeout})
	fetcher := fetching.New(db, readers, log, time.Now)

	cleaner := cleaning.New(db, cfg.cleanup, log, time.Now)

	log.Info("newsfeed started", "db", cfg.dbPath, "cleanup", cfg.cleanup)
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	var (
		parts    sync.WaitGroup
		cleanErr error
	)
	parts.Go(func() { fetcher.Run(ctx) })
	parts.Go(func() {
		defer stop() // without the clean-up the database would grow unnoticed
		cleanErr = cleaner.Run(ctx)
	})
	parts.Wait()
	return cleanErr
}
