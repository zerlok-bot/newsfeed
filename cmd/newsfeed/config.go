package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"time"
	_ "time/tzdata" // the host may have no time zone database

	"github.com/zerlok/newsfeed/internal/cleaning"
)

// config holds the settings of the service.
type config struct {
	dbPath  string
	cleanup cleaning.Schedule
}

// parseFlags reads the settings from the command line. It also writes what is wrong
// with them to output.
func parseFlags(args []string, output io.Writer) (config, error) {
	flags := flag.NewFlagSet("newsfeed", flag.ContinueOnError)
	flags.SetOutput(output)
	dbPath := flags.String("db", "newsfeed.db", "path to the SQLite database, created if missing")
	cleanupAt := flags.String("cleanup-at", "04:00", "time of the daily clean-up, as 24-hour HH:MM")
	cleanupZone := flags.String("cleanup-zone", "Europe/Belgrade", "IANA time zone of -cleanup-at")
	if err := flags.Parse(args); err != nil {
		return config{}, err // already written by Parse
	}

	cleanup, err := parseSchedule(*cleanupAt, *cleanupZone)
	if err != nil {
		_, _ = fmt.Fprintln(output, err)
		return config{}, err
	}
	return config{dbPath: *dbPath, cleanup: cleanup}, nil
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
