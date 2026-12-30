package domain

import (
	"errors"
	"testing"
)

func TestNormalizeURL(t *testing.T) {
	tests := map[string]struct{ raw, want, site string }{
		"already normal":          {"https://example.com/a", "https://example.com/a", "example.com"},
		"scheme and host case":    {"HTTPS://Example.COM/Path", "https://example.com/Path", "example.com"},
		"www prefix":              {"https://www.example.com/a", "https://example.com/a", "example.com"},
		"m prefix":                {"https://m.example.com/a", "https://example.com/a", "example.com"},
		"amp prefix":              {"https://amp.example.com/a", "https://example.com/a", "example.com"},
		"stacked prefixes":        {"https://www.m.example.com/a", "https://example.com/a", "example.com"},
		"other subdomain":         {"https://blog.example.com/a", "https://blog.example.com/a", "blog.example.com"},
		"prefix is the site":      {"https://amp.dev/a", "https://amp.dev/a", "amp.dev"},
		"prefix inside a label":   {"https://team.example.com/a", "https://team.example.com/a", "team.example.com"},
		"default port":            {"https://example.com:443/a", "https://example.com/a", "example.com"},
		"other port":              {"https://example.com:8443/a", "https://example.com:8443/a", "example.com"},
		"fragment":                {"https://example.com/a#part", "https://example.com/a", "example.com"},
		"trailing slash":          {"https://example.com/a/", "https://example.com/a", "example.com"},
		"root slash":              {"https://example.com/", "https://example.com", "example.com"},
		"utm parameters":          {"https://example.com/a?utm_source=x&utm_medium=y", "https://example.com/a", "example.com"},
		"listed parameters":       {"https://example.com/a?fbclid=1&gclid=2&ref=hn&source=rss", "https://example.com/a", "example.com"},
		"tracking parameter case": {"https://example.com/a?UTM_Source=x&FBCLID=1", "https://example.com/a", "example.com"},
		"similar name is kept":    {"https://example.com/a?reference=1&sources=2", "https://example.com/a?reference=1&sources=2", "example.com"},
		"parameters are sorted":   {"https://example.com/a?b=2&utm_campaign=z&a=1", "https://example.com/a?a=1&b=2", "example.com"},
		"repeated parameter":      {"https://example.com/a?t=2&t=1&a=0", "https://example.com/a?a=0&t=2&t=1", "example.com"},
		"semicolon in the query":  {"https://example.com/a?id=1;2", "https://example.com/a?id=1;2", "example.com"},
		"empty query":             {"https://example.com/a?", "https://example.com/a", "example.com"},
		"surrounding space":       {" https://example.com/a\n", "https://example.com/a", "example.com"},
		"all rules at once": {
			"HTTPS://WWW.Example.com/News/?utm_source=x&b=2&ref=y&a=1#top",
			"https://example.com/News?a=1&b=2", "example.com",
		},
		"Ask HN": {"https://news.ycombinator.com/item?id=1", "https://news.ycombinator.com/item?id=1", "news.ycombinator.com"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := NormalizeURL(tt.raw)
			if err != nil {
				t.Fatal(err)
			}
			if got.String() != tt.want || string(got.Site()) != tt.site {
				t.Errorf("got %q on %q, want %q on %q", got, got.Site(), tt.want, tt.site)
			}
			again, err := NormalizeURL(got.String())
			if err != nil || again != got {
				t.Errorf("normalizing twice gave %q, %v", again, err)
			}
		})
	}
}

func TestNormalizeURLRejects(t *testing.T) {
	for name, raw := range map[string]string{
		"empty":       "",
		"relative":    "/news/1",
		"no host":     "https:///news",
		"mail":        "mailto:editor@example.com",
		"script":      "javascript:void(0)",
		"unparseable": "https://exa mple.com/%zz",
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := NormalizeURL(raw); !errors.Is(err, ErrNotArticleURL) {
				t.Errorf("got %q, %v", got, err)
			}
		})
	}
}
