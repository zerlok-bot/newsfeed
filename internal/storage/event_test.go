package storage

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/zerlok/newsfeed/internal/domain"
)

const day = 24 * time.Hour

func titled(t *testing.T, url, title, text string) domain.Post {
	t.Helper()
	p := post(t, url, url)
	p.Entry.Title, p.Entry.Summary = title, text
	return p
}

func save(t *testing.T, db *DB, source domain.SourceID, at time.Time, posts ...domain.Post) {
	t.Helper()
	if _, err := db.SavePosts(t.Context(), source, posts, domain.Validators{}, at); err != nil {
		t.Fatal(err)
	}
}

// check compares the number of rows in the tables.
func (db *DB) check(t *testing.T, posts, articles, events int) {
	t.Helper()
	if p, a, e := db.count(t, "post"), db.count(t, "article"), db.count(t, "event"); p != posts || a != articles || e != events {
		t.Errorf("%d posts, %d articles, %d events, want %d, %d, %d", p, a, e, posts, articles, events)
	}
	if n := db.count(t, "article WHERE event_id IS NULL"); n != 0 {
		t.Errorf("%d articles without an event", n)
	}
}

func TestSecondArticleJoinsEvent(t *testing.T) {
	const (
		foldable = "Apple unveils a foldable iPhone"
		window   = domain.EventWindow
	)
	verge := titled(t, "https://www.theverge.com/1", foldable+" - The Verge", "")
	tests := map[string]struct {
		first, second domain.Post
		after         time.Duration
		events        int
	}{
		"outlet suffix": {verge, titled(t, "https://arstechnica.com/1", foldable+" | Ars Technica", ""), time.Hour, 1},
		"window edge":   {verge, titled(t, "https://arstechnica.com/1", foldable+" | Ars Technica", ""), window, 1},
		"after window":  {verge, titled(t, "https://arstechnica.com/1", foldable+" | Ars Technica", ""), window + time.Second, 2},
		"other story":   {verge, titled(t, "https://arstechnica.com/1", "EU fines Meta over ad rules", ""), time.Hour, 2},
		"same article":  {verge, titled(t, "https://theverge.com/1?utm_source=x", "New title", ""), 10 * day, 1},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			db, _ := openTemp(t)
			source := addFeed(t, db, "https://example.com/feed")
			save(t, db, source, noon, tt.first)
			save(t, db, source, noon.Add(tt.after), tt.second)

			articles := 2
			if tt.first.Article == tt.second.Article {
				articles = 1
			}
			db.check(t, 2, articles, tt.events)
			var title string
			var firstSeen, lastSeen int64
			if err := db.sql.QueryRow(`SELECT title, first_seen_at, last_seen_at FROM event ORDER BY id`).Scan(&title, &firstSeen, &lastSeen); err != nil {
				t.Fatal(err)
			}
			wantLast := noon
			if tt.events == 1 {
				wantLast = noon.Add(tt.after)
			}
			if title != tt.first.Entry.Title || firstSeen != noon.Unix() || lastSeen != wantLast.Unix() {
				t.Errorf("event %q seen from %d to %d", title, firstSeen, lastSeen)
			}
		})
	}
}

func TestArticlesWithTheSameDetailsJoin(t *testing.T) {
	var others []domain.Post
	for i := range 40 {
		others = append(others, titled(t, fmt.Sprintf("https://other.example/%d", i), fmt.Sprintf("Story %d from the city", i), "The band announced a concert."))
	}
	first := titled(t, "https://a.example/1", "Coldplay to play Belgrade's Ušće Park on 5 June", "The band announced the concert on Monday.")
	const text = "The British band will play at Ušće Park, the promoter said."
	tests := map[string]struct {
		title  string
		after  time.Duration
		events int // apart from the others
	}{
		"same details": {"Coldplay announce Belgrade concert for June 5", domain.EventWindow, 1},
		"after window": {"Coldplay announce Belgrade concert for June 5", domain.EventWindow + time.Second, 2},
		"other date":   {"Coldplay announce Belgrade concert for June 6", time.Hour, 2},
		"other city":   {"Coldplay announce Zagreb concert for June 5", time.Hour, 2},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			db, _ := openTemp(t)
			source := addFeed(t, db, "https://example.com/feed")
			save(t, db, source, noon, append(others, first)...)
			save(t, db, source, noon.Add(tt.after), titled(t, "https://b.example/1", tt.title, text))
			db.check(t, len(others)+2, len(others)+2, len(others)+tt.events)
		})
	}
}

func TestEveryJoinExtendsTheWindow(t *testing.T) {
	db, _ := openTemp(t)
	source := addFeed(t, db, "https://example.com/feed")
	for i := range 3 {
		save(t, db, source, noon.Add(time.Duration(i)*2*day),
			titled(t, fmt.Sprintf("https://example.com/%d", i), "Apple unveils a foldable iPhone", ""))
	}
	db.check(t, 3, 3, 1)
}

// The second batch revives an old event after the recent ones were read.
func TestOldEventIsRecentAgainWithinABatch(t *testing.T) {
	const title = "Apple unveils a foldable iPhone"
	db, _ := openTemp(t)
	source := addFeed(t, db, "https://example.com/feed")
	save(t, db, source, noon, titled(t, "https://a.example/1", title, ""))

	revived := titled(t, "https://a.example/1", title, "")
	revived.Entry.GUID = "another post"
	save(t, db, source, noon.Add(10*day),
		titled(t, "https://a.example/2", "EU fines Meta over ad rules", ""),
		revived,
		titled(t, "https://b.example/1", title, ""))
	db.check(t, 4, 3, 2)
}

func TestSamePostAgainDoesNotTouchItsEvent(t *testing.T) {
	db, _ := openTemp(t)
	source := addFeed(t, db, "https://example.com/feed")
	for _, at := range []time.Time{noon, noon.Add(day)} {
		save(t, db, source, at, post(t, "1", "https://example.com/a"))
	}
	if n := db.count(t, fmt.Sprintf("event WHERE last_seen_at = %d", noon.Unix())); n != 1 {
		t.Error("the event moved")
	}
}

func TestPostAndEventAreStoredTogether(t *testing.T) {
	for _, table := range []string{"event", "post"} {
		t.Run(table+" fails", func(t *testing.T) {
			db, _ := openTemp(t)
			source := addFeed(t, db, "https://example.com/feed")
			if _, err := db.sql.Exec(`CREATE TRIGGER fail BEFORE INSERT ON ` + table + ` BEGIN SELECT RAISE(ABORT, 'no luck'); END`); err != nil {
				t.Fatal(err)
			}
			_, err := db.SavePosts(t.Context(), source, []domain.Post{post(t, "1", "https://example.com/a")}, domain.Validators{}, noon)
			if err == nil || !strings.Contains(err.Error(), "no luck") {
				t.Errorf("got %v", err)
			}
			db.check(t, 0, 0, 0)
		})
	}
}

// addLegacyArticle stores an article with one post and no event, as the first
// released version did.
func addLegacyArticle(t *testing.T, db *DB, source domain.SourceID, url string, firstSeen, lastPost time.Time) {
	t.Helper()
	if _, err := db.sql.Exec(`
		INSERT INTO article (url_norm, url, site, title, summary, first_seen_at) VALUES (?1, ?1, 'example.com', 'Apple unveils a foldable iPhone', '', ?2);
		INSERT INTO post (source_id, guid, article_id, fetched_at) VALUES (?3, 'old ' || ?1, last_insert_rowid(), ?4)`,
		url, firstSeen.Unix(), int64(source), lastPost.Unix()); err != nil {
		t.Fatal(err)
	}
}

func TestArticleFromBeforeEventsGetsOne(t *testing.T) {
	const legacy = "https://example.com/legacy"
	tests := map[string]struct {
		before           []domain.Post
		articles, events int
	}{
		"new event":      {nil, 1, 1},
		"matching event": {[]domain.Post{titled(t, "https://example.org/a", "Apple unveils a foldable iPhone", "")}, 2, 1},
		"other event":    {[]domain.Post{titled(t, "https://example.org/a", "EU fines Meta over ad rules", "")}, 2, 2},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			db, _ := openTemp(t)
			source := addFeed(t, db, "https://example.com/feed")
			addLegacyArticle(t, db, source, legacy, noon.Add(-day), noon.Add(-day))
			save(t, db, source, noon, tt.before...)
			save(t, db, source, noon, post(t, "new", legacy))
			db.check(t, 2+len(tt.before), tt.articles, tt.events)
		})
	}
}

func TestDeleteEvents(t *testing.T) {
	db, _ := openTemp(t)
	source := addFeed(t, db, "https://example.com/feed")
	save(t, db, source, noon.Add(-31*day),
		titled(t, "https://example.com/old", "Apple unveils a foldable iPhone", ""),
		titled(t, "https://example.org/old", "Apple unveils a foldable iPhone", ""),
		titled(t, "https://example.com/revived", "EU fines Meta over ad rules", ""))
	save(t, db, source, noon.Add(-29*day), post(t, "again", "https://example.com/revived"))
	save(t, db, source, noon.Add(-30*day), post(t, "edge", "https://example.com/edge"))
	addLegacyArticle(t, db, source, "https://example.com/legacy-old", noon.Add(-40*day), noon.Add(-31*day))
	addLegacyArticle(t, db, source, "https://example.com/legacy-active", noon.Add(-40*day), noon.Add(-29*day))

	deleted, err := db.DeleteEvents(t.Context(), noon.Add(-domain.EventRetention))
	if err != nil || deleted != 1 {
		t.Errorf("deleted %d events, %v", deleted, err)
	}
	if posts, articles, events := db.count(t, "post"), db.count(t, "article"), db.count(t, "event"); posts != 4 || articles != 3 || events != 2 {
		t.Errorf("%d posts, %d articles, %d events left", posts, articles, events)
	}
	if n := db.count(t, "article WHERE url_norm LIKE '%old'"); n != 0 {
		t.Errorf("%d old articles left", n)
	}
}

func TestDeleteEventsShrinksTheFile(t *testing.T) {
	db, _ := openTemp(t)
	source := addFeed(t, db, "https://example.com/feed")
	var posts []domain.Post
	for i := range 50 {
		posts = append(posts, titled(t, fmt.Sprintf("https://example.com/%d", i), "", strings.Repeat("text ", 2000)))
	}
	save(t, db, source, noon, posts...)
	pragma := func(name string) (n int) {
		if err := db.sql.QueryRow("PRAGMA " + name).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := pragma("page_count")
	if _, err := db.DeleteEvents(t.Context(), noon.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if after, free := pragma("page_count"), pragma("freelist_count"); free != 0 || after > before/2 {
		t.Errorf("%d pages before, %d after with %d free", before, after, free)
	}
}
