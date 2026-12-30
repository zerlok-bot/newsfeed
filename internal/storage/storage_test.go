package storage

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zerlok/newsfeed/internal/domain"
)

var noon = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

func openTemp(t *testing.T) (*DB, string) {
	t.Helper()
	if testing.Short() {
		t.Skip("needs a database file")
	}
	path := filepath.Join(t.TempDir(), "with space #1.db")
	db, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return db, path
}

func (db *DB) count(t *testing.T, table string) int {
	t.Helper()
	var n int
	if err := db.sql.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func addFeed(t *testing.T, db *DB, url string) domain.SourceID {
	t.Helper()
	id, err := db.AddSource(t.Context(), domain.Source{Kind: domain.KindFeed, URL: url})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func post(t *testing.T, guid, url string) domain.Post {
	t.Helper()
	article, err := domain.NormalizeURL(url)
	if err != nil {
		t.Fatal(err)
	}
	return domain.Post{Entry: domain.Entry{GUID: guid, Title: "Title of " + guid, URL: url}, Article: article}
}

func TestOpenSetsUpTheFile(t *testing.T) {
	db, path := openTemp(t)
	if matches, _ := filepath.Glob(filepath.Dir(path) + "/*.db"); !slices.Equal(matches, []string{path}) {
		t.Errorf("database files %v, want %s", matches, path)
	}
	for pragma, want := range map[string]string{
		"journal_mode": "wal",
		"auto_vacuum":  "2", // INCREMENTAL
		"foreign_keys": "1",
		"user_version": "1",
	} {
		var got string
		if err := db.sql.QueryRow("PRAGMA " + pragma).Scan(&got); err != nil || got != want {
			t.Errorf("%s = %q, %v, want %q", pragma, got, err, want)
		}
	}

	rows, err := db.sql.Query(`SELECT name FROM sqlite_schema WHERE type IN ('table', 'index') AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var got []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		got = append(got, name)
	}
	slices.Sort(got)
	want := []string{
		"article", "article_event_id", "article_url_norm", "event", "event_last_seen_at",
		"post", "post_article_id", "post_source_id_guid", "setting", "site_block", "source",
	}
	if !slices.Equal(got, want) {
		t.Errorf("schema %v, want %v", got, want)
	}
}

func TestReopenKeepsData(t *testing.T) {
	db, path := openTemp(t)
	addFeed(t, db, "https://example.com/feed")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	again, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := again.Close(); err != nil {
			t.Error(err)
		}
	})
	if n := again.count(t, "source"); n != 1 {
		t.Errorf("%d sources after reopening", n)
	}
}

func TestOpenRejectsANewerSchema(t *testing.T) {
	db, path := openTemp(t)
	if _, err := db.sql.Exec("PRAGMA user_version = 99"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if again, err := Open(t.Context(), path); err == nil {
		t.Error("opened a database of a newer version")
		if err := again.Close(); err != nil {
			t.Error(err)
		}
	}
}

func TestAddSource(t *testing.T) {
	db, _ := openTemp(t)
	want := domain.Source{
		Kind: domain.KindPage, URL: "https://example.com/releases", Interval: time.Hour,
		Selectors: domain.PageSelectors{Title: "h2", Link: "a"},
	}
	id, err := db.AddSource(t.Context(), want)
	if err != nil {
		t.Fatal(err)
	}
	want.ID = id
	if got, err := db.Sources(t.Context()); err != nil || !slices.Equal(got, []domain.Source{want}) {
		t.Errorf("got %+v, %v", got, err)
	}

	for name, src := range map[string]domain.Source{
		"same URL":               want,
		"page without selectors": {Kind: domain.KindPage, URL: "https://example.com/other"},
		"unknown kind":           {Kind: "reddit", URL: "https://example.com/r"},
	} {
		if _, err := db.AddSource(t.Context(), src); err == nil {
			t.Errorf("%s: stored", name)
		}
	}
	if n := db.count(t, "source"); n != 1 {
		t.Errorf("%d sources", n)
	}
}

func TestSavePosts(t *testing.T) {
	db, _ := openTemp(t)
	first, second := addFeed(t, db, "https://a.example/feed"), addFeed(t, db, "https://b.example/feed")
	validators := domain.Validators{ETag: `"v1"`, LastModified: "yesterday"}

	steps := []struct {
		name            string
		source          domain.SourceID
		posts           []domain.Post
		added           int
		posts_, article int
	}{
		{"new posts", first, []domain.Post{post(t, "1", "https://www.example.com/a"), post(t, "2", "https://example.com/b")}, 2, 2, 2},
		{"same posts again", first, []domain.Post{post(t, "1", "https://example.com/a"), post(t, "2", "https://example.com/b")}, 0, 2, 2},
		{"seen post whose link changed", first, []domain.Post{post(t, "1", "https://example.com/moved")}, 0, 2, 2},
		{"same article from another source", second, []domain.Post{post(t, "1", "https://m.example.com/a?utm_source=x")}, 1, 3, 2},
		{"same entry twice in one fetch", second, []domain.Post{post(t, "9", "https://example.com/c"), post(t, "9", "https://example.com/c")}, 1, 4, 3},
	}
	for _, step := range steps {
		added, err := db.SavePosts(t.Context(), step.source, step.posts, validators, noon)
		if err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if posts, articles := db.count(t, "post"), db.count(t, "article"); added != step.added || posts != step.posts_ || articles != step.article {
			t.Errorf("%s: added %d, now %d posts and %d articles", step.name, added, posts, articles)
		}
	}

	var url string
	if err := db.sql.QueryRow(`SELECT url FROM article WHERE url_norm = 'https://example.com/a'`).Scan(&url); err != nil || url != "https://www.example.com/a" {
		t.Errorf("article link %q, %v", url, err)
	}
	sources, err := db.Sources(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if src := sources[0]; src.Validators != validators || !src.LastFetchedAt.Equal(noon) {
		t.Errorf("source state %+v", src)
	}
}

func TestSavePostsIsAtomic(t *testing.T) {
	db, _ := openTemp(t)
	const unknown = domain.SourceID(42) // breaks the foreign key of its posts
	_, err := db.SavePosts(t.Context(), unknown, []domain.Post{post(t, "1", "https://example.com/a")}, domain.Validators{}, noon)
	if err == nil || !strings.Contains(err.Error(), "FOREIGN KEY") {
		t.Errorf("got %v", err)
	}
	if n := db.count(t, "article"); n != 0 {
		t.Errorf("%d articles left behind", n)
	}
}

func TestMarks(t *testing.T) {
	db, _ := openTemp(t)
	id := addFeed(t, db, "https://example.com/feed")
	state := func() domain.Source {
		sources, err := db.Sources(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return sources[0]
	}
	for range 2 {
		if err := db.MarkFailed(t.Context(), id, noon); err != nil {
			t.Fatal(err)
		}
	}
	if src := state(); src.ErrorCount != 2 || !src.LastFetchedAt.Equal(noon) {
		t.Errorf("after failures: %+v", src)
	}
	later := noon.Add(time.Hour)
	if err := db.MarkUnchanged(t.Context(), id, later); err != nil {
		t.Fatal(err)
	}
	if src := state(); src.ErrorCount != 0 || !src.LastFetchedAt.Equal(later) {
		t.Errorf("after a success: %+v", src)
	}
}

func TestCascades(t *testing.T) {
	tests := map[string]struct {
		statement                string
		posts, articles, sources int
	}{
		"event takes its articles and posts": {"DELETE FROM event", 0, 0, 1},
		"source takes only its posts":        {"DELETE FROM source", 0, 1, 0},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			db, _ := openTemp(t)
			id := addFeed(t, db, "https://example.com/feed")
			if _, err := db.SavePosts(t.Context(), id, []domain.Post{post(t, "1", "https://example.com/a")}, domain.Validators{}, noon); err != nil {
				t.Fatal(err)
			}
			if _, err := db.sql.Exec(`
				INSERT INTO event (id, title_norm, first_seen_at, last_seen_at) VALUES (1, 'a', 0, 0);
				UPDATE article SET event_id = 1;` + tt.statement); err != nil {
				t.Fatal(err)
			}
			if p, a, s := db.count(t, "post"), db.count(t, "article"), db.count(t, "source"); p != tt.posts || a != tt.articles || s != tt.sources {
				t.Errorf("%d posts, %d articles, %d sources left", p, a, s)
			}
		})
	}
}

func TestBlockSite(t *testing.T) {
	db, _ := openTemp(t)
	for range 2 {
		if err := db.BlockSite(t.Context(), "example.com"); err != nil {
			t.Fatal(err)
		}
	}
	blocked, err := db.BlockedSites(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := blocked["example.com"]; !ok || len(blocked) != 1 {
		t.Errorf("blocked %v", blocked)
	}
}
