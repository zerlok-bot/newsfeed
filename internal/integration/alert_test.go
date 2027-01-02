package integration

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/zerlok/newsfeed/internal/alerting"
	"github.com/zerlok/newsfeed/internal/domain"
	"github.com/zerlok/newsfeed/internal/telegram"
	"github.com/zerlok/newsfeed/internal/telegram/telegramtest"
)

const (
	feedURL  = "https://feed.example/rss"
	otherURL = "https://other.example/rss"
)

// alertWorld adds the alerts and the bot, with a fake Telegram, to the world.
type alertWorld struct {
	*world
	telegram *telegramtest.Server
	bot      *telegram.Bot
	alerter  *alerting.Alerter
	version  int
	items    map[string]string
}

func newAlertWorld(t *testing.T) *alertWorld {
	t.Helper()
	w := &alertWorld{world: newWorld(t), telegram: telegramtest.NewServer(), items: map[string]string{}}
	account, err := telegram.ParseAccount(telegramtest.Token, fmt.Sprint(telegramtest.Owner))
	if err != nil {
		t.Fatal(err)
	}
	clock := func() time.Time { return w.now }
	log := slog.New(slog.DiscardHandler)
	if w.bot, err = telegram.New(account, w.db, w.telegram, log, clock); err != nil {
		t.Fatal(err)
	}
	w.alerter = alerting.New(w.db, w.bot, log, clock)
	for _, url := range []string{feedURL, otherURL} {
		if _, err := w.db.AddSource(t.Context(), domain.Source{Kind: domain.KindFeed, URL: url}); err != nil {
			t.Fatal(err)
		}
		w.publish(url, "Weather report", "", "https://weather.example"+strings.TrimPrefix(url, "https:/"))
	}
	w.run() // the first fetch of a source doesn't alert
	return w
}

// publish adds an item to a feed.
func (w *alertWorld) publish(feed, title, summary, link string) {
	w.items[feed] += fmt.Sprintf("<item><title>%s</title><description>%s</description><link>%s</link><pubDate>%s</pubDate></item>",
		title, summary, link, w.now.Format(time.RFC1123Z))
	w.serve(feed, `<rss version="2.0"><channel>`+w.items[feed]+`</channel></rss>`)
}

func (w *alertWorld) serve(url, page string) {
	w.version++
	w.site.etag = fmt.Sprintf(`"%d"`, w.version)
	w.site.pages[url] = page
}

// work runs a worker until done says so.
func (w *alertWorld) work(run func(context.Context) error, done func() bool) {
	w.t.Helper()
	ctx, cancel := context.WithCancel(w.t.Context())
	ended := make(chan error, 1)
	go func() { ended <- run(ctx) }()
	for start := time.Now(); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Since(start) > 20*time.Second {
			w.t.Error("nothing happened")
			break
		}
	}
	cancel()
	if err := <-ended; err != nil {
		w.t.Error(err)
	}
}

// fetchAndSend fetches every source, sends what alerts and returns the texts sent.
func (w *alertWorld) fetchAndSend() []string {
	w.t.Helper()
	before := len(w.telegram.Calls())
	w.run()
	w.work(w.alerter.Run, func() bool { return w.count("alert WHERE sent_at IS NULL") == 0 })
	var texts []string
	for _, call := range w.telegram.Calls()[before:] {
		if call.Method != "sendMessage" || call.Params["chat_id"] != fmt.Sprint(telegramtest.Owner) {
			w.t.Errorf("unexpected call %v", call)
		}
		texts = append(texts, call.Params["text"])
	}
	return texts
}

func (w *alertWorld) count(table string) (n int) {
	w.t.Helper()
	if err := w.sql.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

func (w *alertWorld) checkSent(what string, want int) {
	w.t.Helper()
	if sent := w.fetchAndSend(); len(sent) != want {
		w.t.Errorf("%s: sent %q, want %d", what, sent, want)
	}
}

func TestAlertOnceADay(t *testing.T) {
	w := newAlertWorld(t)
	w.publish(feedURL, "Ansible Galaxy compromise", "", "https://www.example.com/galaxy")
	sent := w.fetchAndSend()
	if len(sent) != 1 || !strings.Contains(sent[0], "<b>Ansible Galaxy compromise</b>") || !strings.Contains(sent[0], "ansible + compromise") {
		t.Fatalf("sent %q", sent)
	}
	events := w.count("event")

	w.publish(otherURL, "Malicious Ansible roles found", "", "https://example.com/galaxy")
	w.checkSent("same event", 0)
	if n := w.count("event"); n != events || w.count("post") != 4 {
		t.Errorf("%d events and %d posts, want %d and 4", n, w.count("post"), events)
	}

	w.now = w.now.Add(domain.AlertPause)
	w.publish(feedURL, "Ansible compromise, a day later", "", "https://example.com/galaxy?source=x#more")
	w.checkSent("next day", 1)
}

func TestMuteFromTheChat(t *testing.T) {
	w := newAlertWorld(t)
	w.publish(feedURL, "Ansible Galaxy compromise", "", "https://example.com/1")
	w.checkSent("first", 1)

	w.telegram.Press(telegramtest.Owner+1, 1, "mute:1:h:a:0") // a stranger's, which is ignored
	w.telegram.Press(telegramtest.Owner, 1, "mute:1:h:a:1w")
	w.work(w.bot.Run, func() bool { return w.count("mute") == 1 })
	if n := w.count("mute WHERE site = 'example.com' AND ends_at IS NOT NULL"); n != 1 {
		t.Fatal("the site isn't muted for a week")
	}

	w.publish(feedURL, "Red Hat on an exploit for Ansible", "", "https://example.com/2")
	w.checkSent("muted site", 0)
	w.publish(feedURL, "CVE-2026-1 affects Ansible", "", "https://example.org/3")
	w.checkSent("another site", 1)
	w.now = w.now.Add(7 * 24 * time.Hour)
	w.publish(feedURL, "New Ansible vulnerability in vault", "", "https://example.com/4")
	w.checkSent("after the mute", 1)
}

func TestBorderlineIsListed(t *testing.T) {
	w := newAlertWorld(t)
	w.publish(feedURL, "Weekly Ansible news", "Galaxy reports a compromise.", "https://example.com/1")
	w.checkSent("borderline", 0)
	if n := w.count("possibly_critical"); n != 1 {
		t.Errorf("%d events listed", n)
	}

	if _, err := w.sql.Exec(`UPDATE rule SET always_ask = 1 WHERE value = 'breach'`); err != nil {
		t.Fatal(err)
	}
	w.publish(feedURL, "Ansible breach", "", "https://example.com/2")
	w.checkSent("always ask", 0)
	if n := w.count("possibly_critical"); n != 2 {
		t.Errorf("%d events listed", n)
	}
}

func TestOldLinkOnAWatchedPage(t *testing.T) {
	const pageURL = "https://example.com/releases"
	w := newAlertWorld(t)
	if _, err := w.db.AddSource(t.Context(), domain.Source{
		Kind: domain.KindPage, URL: pageURL, Selectors: domain.PageSelectors{Title: "a", Link: "a"},
	}); err != nil {
		t.Fatal(err)
	}
	w.serve(pageURL, `<a href="/0">Hello</a>`)
	w.checkSent("first fetch", 0)
	const old = `<a href="/1">Ansible Galaxy compromise</a>`
	w.serve(pageURL, old)
	w.checkSent("new link", 1)

	w.now = w.now.Add(31 * 24 * time.Hour)
	if _, err := w.db.DeleteEvents(t.Context(), w.now.Add(-domain.EventRetention)); err != nil {
		t.Fatal(err)
	}
	if n := w.count("event"); n != 0 {
		t.Fatalf("%d events left", n)
	}
	w.serve(pageURL, old+`<a href="/2">Another Ansible exploit</a>`)
	if sent := w.fetchAndSend(); len(sent) != 1 || !strings.Contains(sent[0], "Another") {
		t.Errorf("sent %q", sent)
	}
}
