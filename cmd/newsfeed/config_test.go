package main

import (
	"strings"
	"testing"
)

func TestParseFlags(t *testing.T) {
	tests := map[string]struct {
		args        []string
		wantDB      string
		wantCleanup string
	}{
		"defaults": {nil, "newsfeed.db", "04:00 Europe/Belgrade"},
		"custom":   {[]string{"-db", "a.db", "-cleanup-at", "23:45", "-cleanup-zone", "Asia/Tokyo"}, "a.db", "23:45 Asia/Tokyo"},
		"midnight": {[]string{"-cleanup-at", "00:00", "-cleanup-zone", "UTC"}, "newsfeed.db", "00:00 UTC"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var output strings.Builder
			cfg, err := parseFlags(tt.args, &output)
			if err != nil || output.Len() != 0 {
				t.Fatalf("error %v, output %q", err, output.String())
			}
			if cfg.dbPath != tt.wantDB || cfg.cleanup.String() != tt.wantCleanup {
				t.Errorf("got %s and %s, want %s and %s", cfg.dbPath, cfg.cleanup, tt.wantDB, tt.wantCleanup)
			}
		})
	}
}

func TestParseFlagsRejectsInvalidValues(t *testing.T) {
	tests := map[string]struct {
		args []string
		want []string // parts of the message
	}{
		"hour out of range":   {[]string{"-cleanup-at", "24:00"}, []string{`-cleanup-at "24:00"`}},
		"minute out of range": {[]string{"-cleanup-at", "04:60"}, []string{`-cleanup-at "04:60"`}},
		"not a time":          {[]string{"-cleanup-at", "4am"}, []string{`-cleanup-at "4am"`}},
		"empty time":          {[]string{"-cleanup-at", ""}, []string{`-cleanup-at ""`}},
		"unknown zone":        {[]string{"-cleanup-zone", "Europe/Atlantis"}, []string{`-cleanup-zone "Europe/Atlantis"`}},
		"empty zone":          {[]string{"-cleanup-zone", ""}, []string{`-cleanup-zone ""`}},
		"both":                {[]string{"-cleanup-at", "x", "-cleanup-zone", "y"}, []string{`-cleanup-at "x"`, `-cleanup-zone "y"`}},
		"unknown flag":        {[]string{"-nope"}, []string{"-nope"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var output strings.Builder
			if _, err := parseFlags(tt.args, &output); err == nil {
				t.Fatal("accepted")
			}
			for _, want := range tt.want {
				if strings.Count(output.String(), want) != 1 {
					t.Errorf("output %q doesn't have %q once", output.String(), want)
				}
			}
		})
	}
}
