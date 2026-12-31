package domain

import (
	"maps"
	"math"
	"slices"
	"testing"
)

func TestNormalizeTitle(t *testing.T) {
	tests := map[string]struct {
		title string
		site  Site
		want  string
	}{
		"case, punctuation and spaces": {"  “Hello”,   World! ", "example.com", "hello world"},
		"hyphen":                       {"Apple’s new chip - The Verge", "theverge.com", "apple s new chip"},
		"bar":                          {"Apple’s new chip | Ars Technica", "arstechnica.com", "apple s new chip"},
		"em dash":                      {"A new chip — Reuters", "reuters.com", "a new chip"},
		"en dash":                      {"A new chip – TechCrunch", "techcrunch.com", "a new chip"},
		"only the last segment":        {"Chips - a story - WIRED", "wired.com", "chips a story"},
		"word the host leaves out":     {"A new chip - BBC News", "bbc.co.uk", "a new chip"},
		"blog on a subdomain":          {"A new chip - The Cloudflare Blog", "blog.cloudflare.com", "a new chip"},
		"shortened name":               {"A new chip - The New York Times", "nytimes.com", "a new chip"},
		"initials":                     {"A new chip | Financial Times", "ft.com", "a new chip"},
		"host with a hyphen":           {"A new chip | The Decoder", "the-decoder.com", "a new chip"},
		"content":                      {"Go 1.26 - release notes", "go.dev", "go 1.26 release notes"},
		"content in title case":        {"Go 1.26 - Security Fixes", "theverge.com", "go 1.26 security fixes"},
		"one word starts like host":    {"Go 1.26 - tests", "t.me", "go 1.26 tests"},
		"another outlet":               {"A new chip - The Verge", "example.com", "a new chip the verge"},
		"hyphen inside a word":         {"A state-of-the-verge", "theverge.com", "a state of the verge"},
		"marks between digits":         {"v1.26.1 wins 2-1, 1,000 times.", "example.com", "v1.26.1 wins 2-1 1,000 times"},
		"language names":               {"C++, C# and #golang + C", "example.com", "c++ c# and golang c"},
		"cyrillic":                     {"Новый Чип — Хабр", "habr.com", "новый чип хабр"},
		"no words":                     {"⚡️!", "example.com", ""},
		"no site":                      {"A - B", "", "a b"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got := NormalizeTitle(tt.title, tt.site); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestTokenSetRatio(t *testing.T) {
	tests := map[string]struct {
		a, b string
		want float64
	}{
		"equal":              {"a new chip", "a new chip", 100},
		"order and repeats":  {"new chip new", "chip new", 100},
		"subset":             {"chip", "a new chip from apple", 100},
		"nothing shared":     {"abc", "xyz", 0},
		"both empty":         {"", "", 0},
		"one empty":          {"", "chip", 0},
		"one word each":      {"fuzzy was a bear", "fuzzy was a cat", 100 * 22.0 / 26}, // "a fuzzy was" against "a fuzzy was cat"
		"close, none shared": {"release", "releases", 100 * 14.0 / 15},                 // 7 letters in common
		"replacing is two":   {"abcd", "abxd", 75},                                     // not 87.5
		"counts runes":       {"новый чип", "новый чат", 100 * 2 * 7.0 / 18},           // not bytes
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			for _, got := range []float64{TokenSetRatio(tt.a, tt.b), TokenSetRatio(tt.b, tt.a)} {
				if math.Abs(got-tt.want) > 1e-9 {
					t.Errorf("got %v, want %v", got, tt.want)
				}
			}
		})
	}
}

func TestCVEIDs(t *testing.T) {
	got := CVEIDs("Fix for cve-2026-12345 and CVE-2026-0001", "CVE-2026-0001 again; not CVE-2026-123 or CVE-26-12345")
	if want := []string{"CVE-2026-0001", "CVE-2026-12345"}; !slices.Equal(slices.Sorted(maps.Keys(got)), want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
