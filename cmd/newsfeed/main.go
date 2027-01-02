// Command newsfeed polls news sources, stores their entries in SQLite, alerts about the
// critical ones on Telegram and deletes old ones.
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

	"github.com/zerlok/newsfeed/internal/alerting"
	"github.com/zerlok/newsfeed/internal/cleaning"
	"github.com/zerlok/newsfeed/internal/domain"
	"github.com/zerlok/newsfeed/internal/fetching"
	"github.com/zerlok/newsfeed/internal/sources"
	"github.com/zerlok/newsfeed/internal/storage"
	"github.com/zerlok/newsfeed/internal/telegram"
)

const (
	requestTimeout = 30 * time.Second

	// shutdownLimit bounds the wait for the workers to stop and close. A cancelled
	// request or transaction ends well within it, and it is shorter than the 10
	// seconds after which Docker kills a container.
	shutdownLimit = 5 * time.Second
)

func main() {
	cfg, err := parseConfig(os.Args[1:], os.Getenv, os.Stderr)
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

	if err := checkRules(ctx, db); err != nil {
		if ctx.Err() != nil && onlyCancelled(err) {
			return nil
		}
		return err
	}
	bot, err := telegram.New(cfg.telegram, db, http.DefaultTransport, log, time.Now)
	if err != nil {
		return err
	}
	readers := sources.Readers(&http.Client{Timeout: requestTimeout})

	log.Info("newsfeed started", "db", cfg.dbPath, "cleanup", cfg.cleanup)
	return runWorkers(ctx, shutdownLimit,
		namedWorker{"fetcher", fetching.New(db, readers, log, time.Now)},
		namedWorker{"clean-up", cleaning.New(db, cfg.cleanup, log, time.Now)},
		namedWorker{"alerts", alerting.New(db, bot, log, time.Now)},
		namedWorker{"telegram bot", bot},
	)
}

// checkRules fails on an invalid rule: the service would go on without it.
func checkRules(ctx context.Context, db *storage.DB) error {
	rules, err := db.Rules(ctx)
	if err != nil {
		return err
	}
	_, err = domain.NewRuleSet(rules)
	return err
}
