// Package integration runs the fetcher with its real readers and a real database
// against a local web server.
package integration

import (
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zerlok/newsfeed/internal/domain"
	"github.com/zerlok/newsfeed/internal/fetching"
	"github.com/zerlok/newsfeed/internal/sources"
	"github.com/zerlok/newsfeed/internal/storage"
)

const lastModified = "Wed, 30 Dec 2026 10:00:00 GMT"

// site serves pages by their public URL and answers 304 to a request whose
// validators match.
type site struct {
	mu       sync.Mutex
	pages    map[string]string
	etag     string
	statuses map[string]int // the last answer for each URL
}

func (s *site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	target := "https://" + r.Host + r.URL.RequestURI()
	page, ok := s.pages[target]
	status := http.StatusOK
	switch {
	case !ok:
		status = http.StatusNotFound
	case r.Header.Get("If-None-Match") == s.etag && r.Header.Get("If-Modified-Since") == lastModified:
		status = http.StatusNotModified
	}
	s.statuses[target] = status
	w.Header().Set("ETag", s.etag)
	w.Header().Set("Last-Modified", lastModified)
	w.WriteHeader(status)
	if status == http.StatusOK {
		if _, err := io.WriteString(w, page); err != nil {
			panic(err)
		}
	}
}

// toServer sends every request to the test server and keeps the original host in
// the Host header.
type toServer struct{ address string }

func (t toServer) RoundTrip(req *http.Request) (*http.Response, error) {
	local := req.Clone(req.Context())
	local.Host = req.URL.Host
	local.URL.Scheme, local.URL.Host = "http", t.address
	resp, err := http.DefaultTransport.RoundTrip(local)
	if err == nil {
		resp.Request = req
	}
	return resp, err
}

type world struct {
	t     *testing.T
	site  *site
	db    *storage.DB
	sql   *sql.DB
	fetch *fetching.Fetcher
	now   time.Time
}

func newWorld(t *testing.T) *world {
	t.Helper()
	if testing.Short() {
		t.Skip("needs a local server and a database file")
	}
	site := &site{pages: map[string]string{}, etag: `"v1"`, statuses: map[string]int{}}
	server := httptest.NewServer(site)
	t.Cleanup(server.Close)
	address, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "newsfeed.db")
	db, err := storage.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	reader, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := reader.Close(); err != nil {
			t.Error(err)
		}
	})

	w := &world{t: t, site: site, db: db, sql: reader, now: time.Date(2026, 12, 30, 20, 0, 0, 0, time.UTC)}
	readers := sources.Readers(&http.Client{Transport: toServer{address.Host}})
	w.fetch = fetching.New(db, readers, slog.New(slog.DiscardHandler), func() time.Time { return w.now })
	return w
}

func (w *world) add(src domain.Source, fixture string) {
	w.t.Helper()
	page, err := os.ReadFile(filepath.Join("..", "sources", "testdata", fixture))
	if err != nil {
		w.t.Fatal(err)
	}
	w.site.pages[src.URL] = string(page)
	if _, err := w.db.AddSource(w.t.Context(), src); err != nil {
		w.t.Fatal(err)
	}
}

// run fetches every source once, 15 minutes after the previous run.
func (w *world) run() (added int) {
	w.t.Helper()
	w.now = w.now.Add(domain.DefaultInterval)
	all, err := w.db.Sources(w.t.Context())
	if err != nil {
		w.t.Fatal(err)
	}
	for _, src := range all {
		n, err := w.fetch.Poll(w.t.Context(), src)
		if err != nil {
			w.t.Fatal(err)
		}
		added += n
	}
	return added
}

// posts lists the stored posts as "kind guid article".
func (w *world) posts() []string {
	w.t.Helper()
	rows, err := w.sql.Query(`
		SELECT source.kind || ' ' || post.guid || ' ' || article.url_norm
		FROM post JOIN source ON source.id = source_id JOIN article ON article.id = article_id
		ORDER BY post.id`)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var posts []string
	for rows.Next() {
		var post string
		if err := rows.Scan(&post); err != nil {
			w.t.Fatal(err)
		}
		posts = append(posts, post)
	}
	return posts
}

func (w *world) checkStatuses(want int) {
	w.t.Helper()
	for target, status := range w.site.statuses {
		if status != want {
			w.t.Errorf("%s answered %d, want %d", target, status, want)
		}
	}
}

func TestFetchTwice(t *testing.T) {
	w := newWorld(t)
	w.add(domain.Source{Kind: domain.KindFeed, URL: "https://example.com/feed"}, "feed.rss")
	w.add(domain.Source{Kind: domain.KindHN, URL: "https://hnrss.org/frontpage"}, "hnrss.xml")
	w.add(domain.Source{Kind: domain.KindTelegram, URL: "https://t.me/s/durov"}, "telegram_durov.html")
	w.add(domain.Source{
		Kind: domain.KindPage, URL: "https://example.com/releases",
		Selectors: domain.PageSelectors{Title: "article h2", Link: "article a.more"},
	}, "page.html")

	want := []string{
		"feed entry-1 https://example.com/news/1",
		"feed https://example.com/news/2 https://example.com/news/2",
		"feed https://example.com/news/3 https://example.com/news/3",
		"hn https://news.ycombinator.com/item?id=101 https://example.com/vec",
		"hn https://news.ycombinator.com/item?id=102 https://news.ycombinator.com/item?id=102",
		// The channel's other saved posts are more than 30 days old.
		"telegram t.me/durov/580 https://t.me/durov/580",
		"page https://example.com/releases/1 https://example.com/releases/1",
		"page https://example.com/releases/2 https://example.com/releases/2",
	}

	if added := w.run(); added != len(want) {
		t.Errorf("first run added %d posts, want %d", added, len(want))
	}
	w.checkStatuses(http.StatusOK)
	if got := w.posts(); !slices.Equal(got, want) {
		t.Errorf("first run stored\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	if added := w.run(); added != 0 {
		t.Errorf("second run added %d posts", added)
	}
	w.checkStatuses(http.StatusNotModified) // only a conditional request gets this

	// The servers change their validators, so the entries come again in full.
	w.site.etag = `"v2"`
	w.site.pages["https://example.com/feed"] = strings.Replace(w.site.pages["https://example.com/feed"],
		"</channel>", "<item><title>New</title><link>https://example.com/news/4</link></item></channel>", 1)
	if added := w.run(); added != 1 {
		t.Errorf("third run added %d posts, want 1", added)
	}
	w.checkStatuses(http.StatusOK)
	want = append(want, "feed https://example.com/news/4 https://example.com/news/4")
	if got := w.posts(); !slices.Equal(got, want) {
		t.Errorf("third run left\n%s", strings.Join(got, "\n"))
	}
}

func TestBlockedHostFromHackerNews(t *testing.T) {
	w := newWorld(t)
	w.add(domain.Source{Kind: domain.KindHN, URL: "https://hnrss.org/frontpage"}, "hnrss.xml")
	// The entry links to www.example.com.
	if err := w.db.BlockSite(t.Context(), "example.com"); err != nil {
		t.Fatal(err)
	}

	w.run()

	want := []string{"hn https://news.ycombinator.com/item?id=102 https://news.ycombinator.com/item?id=102"}
	if got := w.posts(); !slices.Equal(got, want) {
		t.Errorf("stored %v, want %v", got, want)
	}
	var articles int
	if err := w.sql.QueryRow(`SELECT count(*) FROM article`).Scan(&articles); err != nil || articles != 1 {
		t.Errorf("%d articles, %v", articles, err)
	}
}

func TestOneArticleFromThreeSources(t *testing.T) {
	const feed = `<rss version="2.0"><channel><item><title>%s</title><link>%s</link><guid>%s</guid></item></channel></rss>`
	const message = `<div class="tgme_widget_message" data-post="chips/7">
		<div class="js-message_text">Look at this</div>
		<a class="tgme_widget_message_link_preview" href="https://m.example.com/news/chip/?utm_source=telegram">
			<div class="link_preview_title">A new chip</div></a>
		<a class="tgme_widget_message_date"><time datetime="2026-12-30T19:00:00+00:00"></time></a></div>`
	w := newWorld(t)
	for _, src := range []struct {
		kind      domain.SourceKind
		url, page string
	}{
		{domain.KindFeed, "https://example.com/feed", fmt.Sprintf(feed, "Example presents its new chip", "https://www.example.com/news/chip", "1")},
		{domain.KindHN, "https://hnrss.org/frontpage", fmt.Sprintf(feed, "Example&apos;s chip is fast", "https://example.com/news/chip?ref=hn", "2")},
		{domain.KindTelegram, "https://t.me/s/chips", message},
	} {
		w.site.pages[src.url] = src.page
		if _, err := w.db.AddSource(t.Context(), domain.Source{Kind: src.kind, URL: src.url}); err != nil {
			t.Fatal(err)
		}
	}

	w.run()

	var posts, articles, events int
	if err := w.sql.QueryRow(`SELECT (SELECT count(*) FROM post), (SELECT count(*) FROM article), (SELECT count(*) FROM event)`).Scan(&posts, &articles, &events); err != nil {
		t.Fatal(err)
	}
	if posts != 3 || articles != 1 || events != 1 {
		t.Errorf("%d posts, %d articles, %d events, want 3, 1, 1", posts, articles, events)
	}
}
