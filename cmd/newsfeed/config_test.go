package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/zerlok/newsfeed/internal/telegram/telegramtest"
)

// environment returns a getenv with valid secrets, apart from the given ones.
func environment(changed map[string]string) func(string) string {
	return func(name string) string {
		if value, ok := changed[name]; ok {
			return value
		}
		return map[string]string{tokenVariable: telegramtest.Token, chatIDVariable: fmt.Sprint(telegramtest.Owner)}[name]
	}
}

func TestParseConfig(t *testing.T) {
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
			cfg, err := parseConfig(tt.args, environment(nil), &output)
			if err != nil || output.Len() != 0 {
				t.Fatalf("error %v, output %q", err, output.String())
			}
			if cfg.dbPath != tt.wantDB || cfg.cleanup.String() != tt.wantCleanup {
				t.Errorf("got %s and %s, want %s and %s", cfg.dbPath, cfg.cleanup, tt.wantDB, tt.wantCleanup)
			}
		})
	}
}

func TestParseConfigRejectsInvalidValues(t *testing.T) {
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
			if _, err := parseConfig(tt.args, environment(nil), &output); err == nil {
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

func TestParseConfigRejectsInvalidSecrets(t *testing.T) {
	const secret = "s3cret"
	tests := map[string]struct {
		changed map[string]string
		want    []string
	}{
		"no token":              {map[string]string{tokenVariable: ""}, []string{tokenVariable}},
		"no chat id":            {map[string]string{chatIDVariable: ""}, []string{chatIDVariable}},
		"neither":               {map[string]string{tokenVariable: "", chatIDVariable: ""}, []string{tokenVariable, chatIDVariable}},
		"invalid token":         {map[string]string{tokenVariable: secret}, []string{tokenVariable}},
		"token with a new line": {map[string]string{tokenVariable: "1:" + secret + "\n"}, []string{tokenVariable}},
		"invalid chat id":       {map[string]string{chatIDVariable: secret}, []string{chatIDVariable}},
		"chat id of a group":    {map[string]string{chatIDVariable: "-100555"}, []string{chatIDVariable}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var output strings.Builder
			if _, err := parseConfig(nil, environment(tt.changed), &output); err == nil {
				t.Fatal("accepted")
			}
			if got := strings.Count(output.String(), "missing or invalid"); got != len(tt.want) {
				t.Errorf("%d errors in %q", got, output.String())
			}
			for _, want := range tt.want {
				if !strings.Contains(output.String(), want) {
					t.Errorf("%s not in %q", want, output.String())
				}
			}
			for _, hidden := range []string{secret, "100555", telegramtest.Token} {
				if strings.Contains(output.String(), hidden) {
					t.Errorf("a secret is in %q", output.String())
				}
			}
		})
	}
}

func TestConfigHidesSecrets(t *testing.T) {
	cfg, err := parseConfig(nil, environment(nil), &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"%v", "%+v", "%#v", "%s", "%d", "%x"} {
		for _, text := range []string{fmt.Sprintf(format, cfg), fmt.Sprintf(format, cfg.telegram)} {
			if strings.Contains(text, telegramtest.Token) || strings.Contains(text, fmt.Sprint(telegramtest.Owner)) {
				t.Errorf("%s shows a secret: %s", format, text)
			}
		}
	}
}
