package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"time"
	_ "time/tzdata" // the host may have no time zone database

	"github.com/zerlok/newsfeed/internal/cleaning"
	"github.com/zerlok/newsfeed/internal/telegram"
)

// config holds the settings of the service.
type config struct {
	dbPath   string
	cleanup  cleaning.Schedule
	telegram telegram.Account
}

// Environment variables of the secrets. Flags would show them in the process list.
const (
	tokenVariable  = "NEWSFEED_TELEGRAM_TOKEN"
	chatIDVariable = "NEWSFEED_TELEGRAM_CHAT_ID"
)

// parseConfig reads the settings from the command line and the secrets from the
// environment. It also writes what is wrong with them to output, without quoting a
// secret.
func parseConfig(args []string, getenv func(string) string, output io.Writer) (config, error) {
	flags := flag.NewFlagSet("newsfeed", flag.ContinueOnError)
	flags.SetOutput(output)
	dbPath := flags.String("db", "newsfeed.db", "path to the SQLite database, created if missing")
	cleanupAt := flags.String("cleanup-at", "04:00", "time of the daily clean-up, as 24-hour HH:MM")
	cleanupZone := flags.String("cleanup-zone", "Europe/Belgrade", "IANA time zone of -cleanup-at")
	if err := flags.Parse(args); err != nil {
		return config{}, err // already written by Parse
	}

	cleanup, cleanupErr := parseSchedule(*cleanupAt, *cleanupZone)
	account, accountErr := parseAccount(getenv)
	if err := errors.Join(cleanupErr, accountErr); err != nil {
		_, _ = fmt.Fprintln(output, err)
		return config{}, err
	}
	return config{dbPath: *dbPath, cleanup: cleanup, telegram: account}, nil
}

// parseAccount requires both values: without them every alert would be lost unnoticed.
func parseAccount(getenv func(string) string) (telegram.Account, error) {
	account, err := telegram.ParseAccount(getenv(tokenVariable), getenv(chatIDVariable))
	var tokenErr, chatErr error
	if errors.Is(err, telegram.ErrInvalidToken) {
		tokenErr = fmt.Errorf("missing or invalid %s: %w", tokenVariable, telegram.ErrInvalidToken)
	}
	if errors.Is(err, telegram.ErrInvalidChatID) {
		chatErr = fmt.Errorf("missing or invalid %s: %w", chatIDVariable, telegram.ErrInvalidChatID)
	}
	return account, errors.Join(tokenErr, chatErr)
}

// parseSchedule reports every invalid value, not only the first one.
func parseSchedule(at, zone string) (cleaning.Schedule, error) {
	var atErr, zoneErr error
	clock, err := time.Parse("15:04", at)
	if err != nil {
		atErr = fmt.Errorf("invalid -cleanup-at %q: want a 24-hour time such as 04:00", at)
	}
	location, err := time.LoadLocation(zone)
	if err != nil || zone == "" { // LoadLocation takes an empty name for UTC
		zoneErr = fmt.Errorf("invalid -cleanup-zone %q: want an IANA time zone such as Europe/Belgrade", zone)
	}
	if err := errors.Join(atErr, zoneErr); err != nil {
		return cleaning.Schedule{}, err
	}
	return cleaning.Schedule{Hour: uint(clock.Hour()), Minute: uint(clock.Minute()), Zone: location}, nil
}
