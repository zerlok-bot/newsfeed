package storage

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/zerlok/newsfeed/internal/domain"
)

var (
	compromise = domain.RuleRef{Rule: 1, Word: 3}
	malicious  = domain.RuleRef{Rule: 1, Word: 8}
)

func strong(refs ...domain.RuleRef) []domain.RuleMatch {
	var matches []domain.RuleMatch
	for _, ref := range refs {
		matches = append(matches, domain.RuleMatch{Ref: ref, Grade: domain.Strong})
	}
	return matches
}

// critical returns a dated post whose title is its link, so that only posts with the
// same link share an event.
func critical(t *testing.T, guid, url string, at time.Time, matches []domain.RuleMatch) domain.Post {
	t.Helper()
	p := titled(t, url, url, "")
	p.Entry.GUID, p.Entry.PublishedAt, p.Critical = guid, at, matches
	return p
}

// addReadFeed adds a source whose first fetch is over.
func addReadFeed(t *testing.T, db *DB, url string) domain.SourceID {
	t.Helper()
	id := addFeed(t, db, url)
	save(t, db, id, noon.Add(-time.Hour))
	return id
}

// send takes the alerts due at the given time as sent, and returns their titles.
func send(t *testing.T, db *DB, at time.Time) []string {
	t.Helper()
	var titles []string
	for {
		alert, ok, err := db.NextAlert(t.Context(), at)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			return titles
		}
		titles = append(titles, alert.Title)
		if err := db.MarkAlertSent(t.Context(), alert.ID, 5, at); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSeededRules(t *testing.T) {
	db, _ := openTemp(t)
	rules, err := db.Rules(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	set, err := domain.NewRuleSet(rules)
	if err != nil {
		t.Fatal(err)
	}
	if got := set.Match("Ansible Galaxy compromise", ""); !slices.Equal(got, strong(compromise)) {
		t.Errorf("got %v", got)
	}
}

func TestNextAlert(t *testing.T) {
	db, _ := openTemp(t)
	source := addReadFeed(t, db, "https://feed.example/rss")
	p := critical(t, "1", "https://www.example.com/a", noon, strong(compromise))
	p.Entry.Title = "Ansible Galaxy compromise"
	save(t, db, source, noon, p)

	want := domain.Alert{
		ID: 1, Event: 1, Title: p.Entry.Title, URL: "https://www.example.com/a", Site: "example.com",
		Source: source, SourceURL: "https://feed.example/rss",
		Rule: compromise, RuleKind: domain.RuleTool, RuleValue: "ansible", WordValue: "compromise",
	}
	if got, ok, err := db.NextAlert(t.Context(), noon); err != nil || !ok || got != want {
		t.Fatalf("got %+v, %t, %v", got, ok, err)
	}
	if err := db.PostponeAlert(t.Context(), 1, noon.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := db.NextAlert(t.Context(), noon.Add(59*time.Second)); err != nil || ok {
		t.Errorf("postponed alert %+v, %v", got, err)
	}
	want.Attempts = 1
	if got, ok, err := db.NextAlert(t.Context(), noon.Add(time.Minute)); err != nil || !ok || got != want {
		t.Errorf("got %+v, %t, %v", got, ok, err)
	}
	if got := send(t, db, noon.Add(time.Minute)); len(got) != 1 {
		t.Errorf("sent %v", got)
	}
	if got, ok, err := db.Alert(t.Context(), 1); err != nil || !ok || got != want {
		t.Errorf("sent alert %+v, %t, %v", got, ok, err)
	}
	if _, ok, err := db.Alert(t.Context(), 2); err != nil || ok {
		t.Errorf("unknown alert: %t, %v", ok, err)
	}
}

func TestOneAlertPerEventAndDay(t *testing.T) {
	const url = "https://example.com/a"
	tests := map[string]struct {
		after time.Duration
		sent  bool // whether the first alert was sent before the second post
		want  int
	}{
		"within a day":               {domain.AlertPause - time.Second, true, 1},
		"after a day":                {domain.AlertPause, true, 2},
		"first alert still unsent":   {time.Hour, false, 1},
		"unsent for more than a day": {2 * domain.AlertPause, false, 1},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			db, _ := openTemp(t)
			source, other := addReadFeed(t, db, "https://feed.example/1"), addReadFeed(t, db, "https://feed.example/2")
			save(t, db, source, noon, critical(t, "1", url, noon, strong(compromise)))
			sent := 0
			if tt.sent {
				sent = len(send(t, db, noon))
			}
			later := noon.Add(tt.after)
			save(t, db, other, later, critical(t, "2", url, later, strong(malicious)))
			if sent += len(send(t, db, later)); sent != tt.want {
				t.Errorf("sent %d alerts, want %d", sent, tt.want)
			}
			db.check(t, 2, 1, 1) // the second post has joined the event
		})
	}
}

func TestMutes(t *testing.T) {
	const url = "https://www.example.com/a"
	tests := map[string]struct {
		target  domain.MuteTarget
		matches []domain.RuleMatch
		muted   bool
	}{
		"event":                            {domain.EventID(1), strong(compromise), true},
		"source":                           {domain.SourceID(2), strong(compromise), true},
		"site":                             {domain.Site("example.com"), strong(compromise), true},
		"tool and word":                    {compromise, strong(compromise), true},
		"another event":                    {domain.EventID(2), strong(compromise), false},
		"another source":                   {domain.SourceID(1), strong(compromise), false},
		"another site":                     {domain.Site("example.org"), strong(compromise), false},
		"another word":                     {malicious, strong(compromise), false},
		"one of two matches":               {compromise, strong(compromise, malicious), false},
		"title pattern":                    {domain.RuleRef{Rule: 10}, strong(domain.RuleRef{Rule: 10}), true},
		"tool alone doesn't mute the pair": {domain.RuleRef{Rule: 1}, strong(compromise), false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			db, _ := openTemp(t)
			if _, err := db.sql.Exec(`INSERT INTO rule (id, kind, value) VALUES (10, 'title_prefix', 'Breaking')`); err != nil {
				t.Fatal(err)
			}
			quiet, source := addReadFeed(t, db, "https://feed.example/1"), addReadFeed(t, db, "https://feed.example/2")
			save(t, db, quiet, noon, critical(t, "1", url, noon, nil), critical(t, "other", "https://example.net/", noon, nil))
			end := noon.Add(7 * day)
			if err := db.SaveMute(t.Context(), domain.Mute{Target: tt.target, Scope: domain.MuteAlerts, EndsAt: end}, noon); err != nil {
				t.Fatal(err)
			}

			during := end.Add(-time.Second)
			save(t, db, source, during, critical(t, "2", url, during, tt.matches))
			if got := len(send(t, db, during)); (got == 0) != tt.muted {
				t.Errorf("%d alerts during the mute, muted: %t", got, tt.muted)
			}
			if !tt.muted {
				return
			}
			save(t, db, source, end, critical(t, "3", url, end, tt.matches))
			if got := len(send(t, db, end)); got != 1 {
				t.Errorf("%d alerts after the mute", got)
			}
			if n := db.count(t, "mute"); n != 1 {
				t.Errorf("%d mutes", n)
			}
		})
	}
}

func TestMuteWhileAnAlertWaits(t *testing.T) {
	db, _ := openTemp(t)
	source := addReadFeed(t, db, "https://feed.example/1")
	save(t, db, source, noon,
		critical(t, "1", "https://example.com/a", noon, strong(compromise)),
		critical(t, "2", "https://example.org/b", noon, strong(compromise)))
	if err := db.SaveMute(t.Context(), domain.Mute{Target: domain.Site("example.com"), Scope: domain.MuteAlertsAndDigest}, noon); err != nil {
		t.Fatal(err)
	}
	if got := send(t, db, noon); !slices.Equal(got, []string{"https://example.org/b"}) {
		t.Errorf("sent %v", got)
	}
	if n := db.count(t, "alert"); n != 1 {
		t.Errorf("%d alerts left", n)
	}
}

func TestSaveMuteReplacesTheSameTarget(t *testing.T) {
	db, _ := openTemp(t)
	source := addReadFeed(t, db, "https://feed.example/1")
	save(t, db, source, noon, critical(t, "1", "https://example.com/a", noon, nil))
	for _, target := range []domain.MuteTarget{domain.EventID(1), source, domain.Site("example.com"), compromise, malicious} {
		for _, endsAt := range []time.Time{noon.Add(day), {}} {
			if err := db.SaveMute(t.Context(), domain.Mute{Target: target, Scope: domain.MuteAlerts, EndsAt: endsAt}, noon); err != nil {
				t.Fatal(err)
			}
		}
	}
	if all, forever := db.count(t, "mute"), db.count(t, "mute WHERE ends_at IS NULL"); all != 5 || forever != 5 {
		t.Errorf("%d mutes, %d without an end, want 5 and 5", all, forever)
	}
}

func TestDeleteExpiredMutes(t *testing.T) {
	db, _ := openTemp(t)
	for site, endsAt := range map[domain.Site]time.Time{
		"past.example": noon.Add(-time.Second), "now.example": noon, "future.example": noon.Add(time.Second), "forever.example": {},
	} {
		if err := db.SaveMute(t.Context(), domain.Mute{Target: site, Scope: domain.MuteAlerts, EndsAt: endsAt}, noon.Add(-day)); err != nil {
			t.Fatal(err)
		}
	}
	if deleted, err := db.DeleteExpiredMutes(t.Context(), noon); err != nil || deleted != 2 {
		t.Errorf("deleted %d, %v", deleted, err)
	}
	if n := db.count(t, "mute WHERE site IN ('future.example', 'forever.example')"); n != 2 {
		t.Errorf("%d of 2 active mutes left", n)
	}
}

func TestPossiblyCritical(t *testing.T) {
	borderline := domain.RuleMatch{Ref: malicious, Grade: domain.Borderline}
	tests := map[string]struct {
		matches        []domain.RuleMatch
		mute           domain.MuteTarget
		alerts, listed int
	}{
		"no match":                     {nil, nil, 0, 0},
		"borderline":                   {[]domain.RuleMatch{borderline}, nil, 0, 1},
		"strong":                       {strong(compromise), nil, 1, 0},
		"strong and borderline":        {append(strong(compromise), borderline), nil, 1, 0},
		"strong, muted":                {strong(compromise), compromise, 0, 0},
		"strong, muted and borderline": {append(strong(compromise), borderline), compromise, 0, 1},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			db, _ := openTemp(t)
			source := addReadFeed(t, db, "https://feed.example/1")
			if tt.mute != nil {
				if err := db.SaveMute(t.Context(), domain.Mute{Target: tt.mute, Scope: domain.MuteAlerts}, noon); err != nil {
					t.Fatal(err)
				}
			}
			// The second post must not list the event twice.
			save(t, db, source, noon,
				critical(t, "1", "https://example.com/a", noon, tt.matches), critical(t, "2", "https://example.com/a", noon, tt.matches))
			if alerts, listed := db.count(t, "alert"), db.count(t, "possibly_critical"); alerts != tt.alerts || listed != tt.listed {
				t.Errorf("%d alerts, %d listed, want %d and %d", alerts, listed, tt.alerts, tt.listed)
			}
		})
	}
}

func TestFirstFetchDoesNotAlert(t *testing.T) {
	db, _ := openTemp(t)
	source := addFeed(t, db, "https://feed.example/1")
	if err := db.MarkFailed(t.Context(), source, noon.Add(-time.Hour)); err != nil { // doesn't count as the first
		t.Fatal(err)
	}
	var old []domain.Post
	for i := range 20 {
		at := noon.Add(-time.Duration(i) * day)
		old = append(old, critical(t, fmt.Sprint(i), fmt.Sprintf("https://example.com/%d", i), at, strong(compromise)))
	}
	save(t, db, source, noon, old...)
	if alerts, listed := db.count(t, "alert"), db.count(t, "possibly_critical"); alerts != 0 || listed != len(old) {
		t.Errorf("%d alerts, %d events listed", alerts, listed)
	}

	// All posts of a quiet source are deleted after a month. Its next one is news.
	later := noon.Add(40 * day)
	if _, err := db.DeleteEvents(t.Context(), later.Add(-domain.EventRetention)); err != nil {
		t.Fatal(err)
	}
	if n := db.count(t, "post"); n != 0 {
		t.Fatalf("%d posts left", n)
	}
	save(t, db, source, later, critical(t, "new", "https://example.com/new", later, strong(compromise)))
	if got := send(t, db, later); len(got) != 1 {
		t.Errorf("sent %v", got)
	}
}

func TestOldUndatedEntryIsNotNew(t *testing.T) {
	undated := func(guid string) domain.Post {
		return critical(t, guid, "https://example.com/"+guid, time.Time{}, strong(compromise))
	}
	db, _ := openTemp(t)
	source := addReadFeed(t, db, "https://example.com/releases")
	save(t, db, source, noon, undated("old"), undated("removed"))
	if got := send(t, db, noon); len(got) != 2 {
		t.Fatalf("sent %v", got)
	}

	// The page is next read in full after its events are gone: until then it answers that
	// nothing has changed.
	later := noon.Add(40 * day)
	if _, err := db.DeleteEvents(t.Context(), later.Add(-domain.EventRetention)); err != nil {
		t.Fatal(err)
	}
	db.check(t, 0, 0, 0)
	for i := range 3 {
		save(t, db, source, later.Add(time.Duration(i)*time.Hour), undated("new"), undated("old"))
	}
	db.check(t, 1, 1, 1)
	if got := send(t, db, later); !slices.Equal(got, []string{"https://example.com/new"}) {
		t.Errorf("sent %v", got)
	}
	if n := db.count(t, "undated_entry"); n != 2 {
		t.Errorf("%d entries remembered, want the 2 still listed", n)
	}
}

// An event takes everything that refers to it along. A new event can get its id, and
// must not get its mute.
func TestEventTakesItsAlertsAndMutes(t *testing.T) {
	db, _ := openTemp(t)
	source := addReadFeed(t, db, "https://feed.example/1")
	save(t, db, source, noon, critical(t, "1", "https://example.com/a", noon, strong(compromise)))
	save(t, db, source, noon, critical(t, "2", "https://example.com/b", noon, []domain.RuleMatch{{Ref: compromise}}))
	if err := db.SaveMute(t.Context(), domain.Mute{Target: domain.EventID(1), Scope: domain.MuteAlerts}, noon); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DeleteEvents(t.Context(), noon.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"alert", "mute", "possibly_critical"} {
		if n := db.count(t, table); n != 0 {
			t.Errorf("%d rows in %s", n, table)
		}
	}
}

func TestAlertIsStoredWithItsPost(t *testing.T) {
	db, _ := openTemp(t)
	source := addReadFeed(t, db, "https://feed.example/1")
	if _, err := db.sql.Exec(`CREATE TRIGGER fail BEFORE INSERT ON alert BEGIN SELECT RAISE(ABORT, 'no luck'); END`); err != nil {
		t.Fatal(err)
	}
	p := critical(t, "1", "https://example.com/a", noon, strong(compromise))
	if _, err := db.SavePosts(t.Context(), source, []domain.Post{p}, domain.Validators{}, noon); err == nil {
		t.Error("no error")
	}
	db.check(t, 0, 0, 0)
}

// The migration must not take a source that is in use for a new one, nor forget which
// links its pages list.
func TestMigrationOfADatabaseInUse(t *testing.T) {
	if testing.Short() {
		t.Skip("needs a database file")
	}
	path := filepath.Join(t.TempDir(), "news.db")
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"migrations/0001_init.sql", "migrations/0002_event_title.sql"} {
		script, err := migrationFiles.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(string(script)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := conn.Exec(`
		PRAGMA user_version = 2;
		INSERT INTO source (id, kind, url, last_fetched_at, error_count) VALUES
			(1, 'feed', 'read', 100, 0), (2, 'feed', 'failing now', 100, 3), (3, 'feed', 'never worked', 100, 3), (4, 'feed', 'new', NULL, 0);
		INSERT INTO article (id, url_norm, url, site, title, summary, first_seen_at) VALUES (1, 'u', 'u', 's', 't', '', 50);
		INSERT INTO post (source_id, guid, article_id, published_at, fetched_at) VALUES (2, 'dated', 1, 40, 50), (2, 'undated', 1, NULL, 50);
	`); err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for table, want := range map[string]int{
		"source WHERE first_read_at IS NOT NULL AND id IN (1, 2)": 2,
		"source WHERE first_read_at IS NULL AND id IN (3, 4)":     2,
		"undated_entry WHERE source_id = 2 AND guid = 'undated'":  1,
		"undated_entry": 1,
	} {
		if n := db.count(t, table); n != want {
			t.Errorf("%d rows in %s, want %d", n, table, want)
		}
	}
}
