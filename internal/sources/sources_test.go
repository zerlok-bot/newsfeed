package sources

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zerlok/newsfeed/internal/domain"
	"github.com/zerlok/newsfeed/internal/fetching"
)

// fakeWeb answers requests by URL without a network. A missing URL is a
// connection error.
type fakeWeb struct {
	answers  map[string]answer
	requests []*http.Request
}

type answer struct {
	status int
	header map[string]string
	body   string
}

func (w *fakeWeb) RoundTrip(req *http.Request) (*http.Response, error) {
	w.requests = append(w.requests, req)
	a, ok := w.answers[req.URL.String()]
	if !ok {
		return nil, errors.New("connection refused")
	}
	header := http.Header{}
	for name, value := range a.header {
		header.Set(name, value)
	}
	return &http.Response{
		StatusCode: a.status,
		Status:     http.StatusText(a.status),
		Header:     header,
		Body:       io.NopCloser(strings.NewReader(a.body)),
		Request:    req,
	}, nil
}

func (w *fakeWeb) requested() []string {
	var urls []string
	for _, req := range w.requests {
		urls = append(urls, req.URL.String())
	}
	return urls
}

func (w *fakeWeb) read(ctx context.Context, src domain.Source) (fetching.Reading, error) {
	return Readers(&http.Client{Transport: w})[src.Kind].Read(ctx, src)
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

var pageSelectors = domain.PageSelectors{Title: "article h2", Link: "article a.more"}

func TestReadersCoverEveryKind(t *testing.T) {
	readers := Readers(http.DefaultClient)
	for _, kind := range domain.SourceKinds() {
		if readers[kind] == nil {
			t.Errorf("no reader for %q", kind)
		}
	}
}

func TestReadEntries(t *testing.T) {
	tests := map[string]struct {
		source  domain.Source
		fixture string
		want    []domain.Entry
	}{
		"rss": {
			domain.Source{Kind: domain.KindFeed, URL: "https://example.com/feed"}, "feed.rss",
			[]domain.Entry{
				{GUID: "entry-1", Title: "Tea & biscuits", Summary: "First.\nSecond.", URL: "https://example.com/news/1",
					PublishedAt: time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)},
				{GUID: "https://example.com/news/2", Title: "Without a guid", URL: "https://example.com/news/2"},
				{GUID: "https://example.com/news/3", Title: "Only a permalink and text",
					Summary: "Only a permalink and text", URL: "https://example.com/news/3"},
			},
		},
		"atom": {
			domain.Source{Kind: domain.KindFeed, URL: "https://example.com/atom"}, "feed.atom",
			[]domain.Entry{
				{GUID: "urn:example:1", Title: "Atom entry", Summary: "Body", URL: "https://example.com/atom/1",
					PublishedAt: time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)},
			},
		},
		"hnrss": {
			domain.Source{Kind: domain.KindHN, URL: "https://hnrss.org/frontpage"}, "hnrss.xml",
			[]domain.Entry{
				{GUID: "https://news.ycombinator.com/item?id=101", Title: "Why Vec<T> grows by doubling",
					URL:         "https://www.example.com/vec?utm_source=hn",
					PublishedAt: time.Date(2026, 12, 30, 17, 52, 33, 0, time.UTC)},
				{GUID: "https://news.ycombinator.com/item?id=102", Title: "Ask HN: How do you read the news?",
					Summary: "I follow too many feeds.\nWhat works for you?",
					URL:     "https://news.ycombinator.com/item?id=102", PublishedAt: time.Date(2026, 12, 30, 19, 56, 3, 0, time.UTC)},
			},
		},
		"page": {
			domain.Source{Kind: domain.KindPage, URL: "https://example.com/releases", Selectors: pageSelectors}, "page.html",
			[]domain.Entry{
				{GUID: "https://example.com/releases/1", Title: "First release", URL: "https://example.com/releases/1?utm_source=list"},
				{GUID: "https://example.com/releases/2", Title: "Second release", URL: "https://example.com/releases/2"},
			},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			web := &fakeWeb{answers: map[string]answer{
				tt.source.URL: {200, map[string]string{"ETag": `"v1"`, "Last-Modified": "yesterday"}, fixture(t, tt.fixture)},
			}}
			got, err := web.read(t.Context(), tt.source)
			if err != nil {
				t.Fatal(err)
			}
			if want := (domain.Validators{ETag: `"v1"`, LastModified: "yesterday"}); got.Validators != want {
				t.Errorf("validators %+v", got.Validators)
			}
			if !slices.Equal(got.Entries, tt.want) {
				t.Errorf("got  %+v\nwant %+v", got.Entries, tt.want)
			}
		})
	}
}

func TestReadSendsValidators(t *testing.T) {
	for _, src := range []domain.Source{
		{Kind: domain.KindFeed, URL: "https://example.com/feed"},
		{Kind: domain.KindHN, URL: "https://hnrss.org/frontpage"},
		{Kind: domain.KindTelegram, URL: "https://t.me/s/durov"},
		{Kind: domain.KindPage, URL: "https://example.com/releases", Selectors: pageSelectors},
	} {
		t.Run(string(src.Kind), func(t *testing.T) {
			web := &fakeWeb{answers: map[string]answer{src.URL: {status: 304}}}
			src.Validators = domain.Validators{ETag: `"v1"`, LastModified: "yesterday"}
			got, err := web.read(t.Context(), src)
			if err != nil || !got.Unchanged {
				t.Fatalf("got %+v, %v", got, err)
			}
			header := web.requests[0].Header
			if header.Get("If-None-Match") != `"v1"` || header.Get("If-Modified-Since") != "yesterday" {
				t.Errorf("sent %v", header)
			}
		})
	}
}

func TestReadFails(t *testing.T) {
	feed := domain.Source{Kind: domain.KindFeed, URL: "https://example.com/feed"}
	page := domain.Source{Kind: domain.KindPage, URL: "https://example.com/releases", Selectors: pageSelectors}
	withSelectors := func(title, link string) domain.Source {
		src := page
		src.Selectors = domain.PageSelectors{Title: title, Link: link}
		return src
	}
	tests := map[string]struct {
		source domain.Source
		answer answer
	}{
		"server error":          {feed, answer{status: 500, body: fixture(t, "feed.rss")}},
		"not a feed":            {feed, answer{status: 200, body: "<html><body>Moved</body></html>"}},
		"empty feed body":       {feed, answer{status: 200}},
		"oversized body":        {feed, answer{status: 200, body: strings.Repeat(" ", maxBodyBytes+1)}},
		"page markup changed":   {page, answer{status: 200, body: "<html><body>New look</body></html>"}},
		"titles without a link": {withSelectors("h2", "article:first-of-type a"), answer{status: 200, body: fixture(t, "page.html")}},
		"links without a href":  {withSelectors("h2", "h2"), answer{status: 200, body: fixture(t, "page.html")}},
		"invalid selector":      {withSelectors("h2", "a[["), answer{status: 200, body: fixture(t, "page.html")}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			web := &fakeWeb{answers: map[string]answer{tt.source.URL: tt.answer}}
			if got, err := web.read(t.Context(), tt.source); err == nil {
				t.Errorf("got %+v", got)
			}
		})
	}
}
