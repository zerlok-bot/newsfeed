package domain

import (
	"cmp"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/PuerkitoBio/purell"
)

// ErrNotArticleURL means a link can't identify an article.
var ErrNotArticleURL = errors.New("not an absolute http(s) URL")

const purellFlags = purell.FlagsSafe |
	purell.FlagRemoveDotSegments |
	purell.FlagRemoveFragment |
	purell.FlagRemoveTrailingSlash

// mirrorPrefixes are the host labels under which a site serves the same article.
var mirrorPrefixes = []string{"www.", "m.", "amp."}

const trackingPrefix = "utm_"

var trackingParams = map[string]struct{}{
	"_hsenc":  {},
	"_hsmi":   {},
	"cmpid":   {},
	"dclid":   {},
	"fbclid":  {},
	"gbraid":  {},
	"gclid":   {},
	"igsh":    {},
	"igshid":  {},
	"mc_cid":  {},
	"mc_eid":  {},
	"mkt_tok": {},
	"msclkid": {},
	"ref":     {},
	"ref_src": {},
	"ref_url": {},
	"source":  {},
	"twclid":  {},
	"wbraid":  {},
	"yclid":   {},
}

// Site is a normalized host, the unit of the site block.
type Site string

// ArticleURL is a normalized URL: two links to the same article compare equal.
// Only NormalizeURL makes a usable one.
type ArticleURL struct {
	url  string
	site Site
}

func (u ArticleURL) String() string { return u.url }

// Site is the article's normalized host.
func (u ArticleURL) Site() Site { return u.site }

// NormalizeURL reduces a link to the form that identifies its article.
func NormalizeURL(raw string) (ArticleURL, error) {
	safe, err := purell.NormalizeURLString(strings.TrimSpace(raw), purellFlags)
	if err != nil {
		return ArticleURL{}, fmt.Errorf("%w: %w", ErrNotArticleURL, err)
	}
	u, err := url.Parse(safe)
	if err != nil {
		return ArticleURL{}, fmt.Errorf("%w: %w", ErrNotArticleURL, err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return ArticleURL{}, fmt.Errorf("%w: %q", ErrNotArticleURL, raw)
	}
	u.Host = trimMirrorPrefixes(u.Host)
	u.RawQuery = cleanQuery(u.RawQuery)
	u.ForceQuery = false
	return ArticleURL{url: u.String(), site: Site(u.Hostname())}, nil
}

func trimMirrorPrefixes(host string) string {
	for {
		trimmed := host
		for _, prefix := range mirrorPrefixes {
			// Without a dot the rest is a bare top-level domain: amp.dev is a
			// site of its own, not a mirror of "dev".
			if rest, ok := strings.CutPrefix(trimmed, prefix); ok && strings.Contains(rest, ".") {
				trimmed = rest
			}
		}
		if trimmed == host {
			return host
		}
		host = trimmed
	}
}

// cleanQuery works on the raw pairs, because url.Values would drop the ones it
// can't parse and make different articles look the same.
func cleanQuery(raw string) string {
	type param struct{ name, pair string }
	var kept []param
	for pair := range strings.SplitSeq(raw, "&") {
		if pair == "" {
			continue
		}
		name, _, _ := strings.Cut(pair, "=")
		if decoded, err := url.QueryUnescape(name); err == nil {
			name = decoded
		}
		if !isTracking(name) {
			kept = append(kept, param{name, pair})
		}
	}
	// Stable, because the order of a repeated parameter can carry meaning.
	slices.SortStableFunc(kept, func(a, b param) int { return cmp.Compare(a.name, b.name) })

	pairs := make([]string, len(kept))
	for i, p := range kept {
		pairs[i] = p.pair
	}
	return strings.Join(pairs, "&")
}

func isTracking(name string) bool {
	name = strings.ToLower(name)
	_, listed := trackingParams[name]
	return listed || strings.HasPrefix(name, trackingPrefix)
}
