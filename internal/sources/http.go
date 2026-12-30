// Package sources reads each kind of source over HTTP and turns its answer into
// entries.
package sources

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"github.com/zerlok/newsfeed/internal/domain"
	"github.com/zerlok/newsfeed/internal/fetching"
)

const (
	userAgent = "Mozilla/5.0 (compatible; feed reader)"

	maxBodyBytes = 10 << 20
)

var errNoEntries = errors.New("no entries found")

// Readers returns the reader of every source kind.
func Readers(client *http.Client) map[domain.SourceKind]fetching.Reader {
	return map[domain.SourceKind]fetching.Reader{
		domain.KindFeed:     Feed{client},
		domain.KindHN:       HackerNews{client},
		domain.KindTelegram: Telegram{client},
		domain.KindPage:     Page{client},
	}
}

type response struct {
	unchanged  bool
	body       string
	url        *url.URL // after redirects
	validators domain.Validators
}

// get requests a URL and lets the server answer "not modified" if it still
// matches the validators.
func get(ctx context.Context, client *http.Client, target string, validators domain.Validators) (response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return response{}, err
	}
	req.Header.Set("User-Agent", userAgent)
	if validators.ETag != "" {
		req.Header.Set("If-None-Match", validators.ETag)
	}
	if validators.LastModified != "" {
		req.Header.Set("If-Modified-Since", validators.LastModified)
	}

	resp, err := client.Do(req)
	if err != nil {
		return response{}, err
	}
	defer func() { _ = resp.Body.Close() }() // the body is only read, so nothing is lost

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotModified:
		return response{unchanged: true}, nil
	default:
		return response{}, fmt.Errorf("GET %s: %s", target, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
	if err != nil {
		return response{}, fmt.Errorf("GET %s: %w", target, err)
	}
	if len(body) > maxBodyBytes {
		return response{}, fmt.Errorf("GET %s: body is over %d bytes", target, maxBodyBytes)
	}
	return response{
		body: string(body),
		url:  resp.Request.URL,
		validators: domain.Validators{
			ETag:         resp.Header.Get("ETag"),
			LastModified: resp.Header.Get("Last-Modified"),
		},
	}, nil
}

// resolve makes a link absolute. A link that can't be parsed is returned as it
// is, for the URL normalization to reject.
func resolve(base *url.URL, link string) string {
	link = strings.TrimSpace(link)
	if link == "" {
		return ""
	}
	u, err := base.Parse(link)
	if err != nil {
		return link
	}
	return u.String()
}

func collapseSpace(s string) string { return strings.Join(strings.Fields(s), " ") }

// firstLine is the title of an entry that has only text.
func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return strings.TrimSpace(line)
}

// multilineText is the text of a selection with its <br> tags as line breaks.
func multilineText(s *goquery.Selection) string {
	s = s.Clone()
	s.Find("br").ReplaceWithHtml("\n")
	return strings.TrimSpace(s.Text())
}
