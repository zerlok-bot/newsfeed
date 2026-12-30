package sources

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/mmcdole/gofeed"

	"github.com/zerlok/newsfeed/internal/domain"
	"github.com/zerlok/newsfeed/internal/fetching"
)

// maxSummaryRunes keeps feeds that put whole articles in an entry from filling
// the database.
const maxSummaryRunes = 2000

// Feed reads RSS and Atom.
type Feed struct {
	client *http.Client
}

func (r Feed) Read(ctx context.Context, src domain.Source) (fetching.Reading, error) {
	return readFeed(ctx, r.client, src, feedEntry)
}

// HackerNews reads a feed of hnrss.org. The article is the linked page, and the
// discussion is only the entry's id. An Ask HN post links to its own discussion,
// so it is its own article.
type HackerNews struct {
	client *http.Client
}

func (r HackerNews) Read(ctx context.Context, src domain.Source) (fetching.Reading, error) {
	return readFeed(ctx, r.client, src, hackerNewsEntry)
}

type entryMapper func(item *gofeed.Item, feedURL *url.URL) domain.Entry

func readFeed(ctx context.Context, client *http.Client, src domain.Source, toEntry entryMapper) (fetching.Reading, error) {
	resp, err := get(ctx, client, src.URL, src.Validators)
	if err != nil {
		return fetching.Reading{}, err
	}
	if resp.unchanged {
		return fetching.Reading{Unchanged: true}, nil
	}
	feed, err := gofeed.NewParser().ParseString(resp.body)
	if err != nil {
		return fetching.Reading{}, fmt.Errorf("parse feed %s: %w", src.URL, err)
	}
	var entries []domain.Entry
	for _, item := range feed.Items {
		if entry := toEntry(item, resp.url); entry.GUID != "" {
			entries = append(entries, entry)
		}
	}
	return fetching.Reading{Entries: entries, Validators: resp.validators}, nil
}

func feedEntry(item *gofeed.Item, feedURL *url.URL) domain.Entry {
	link := item.Link
	if link == "" && strings.HasPrefix(item.GUID, "http") {
		link = item.GUID // RSS allows a permalink guid instead of a link
	}
	summary := plainText(cmp.Or(item.Description, item.Content))
	return domain.Entry{
		GUID:        cmp.Or(item.GUID, link),
		Title:       cmp.Or(collapseSpace(plainText(item.Title)), firstLine(summary)),
		Summary:     truncate(summary, maxSummaryRunes),
		URL:         resolve(feedURL, link),
		PublishedAt: publishedAt(item),
	}
}

func hackerNewsEntry(item *gofeed.Item, feedURL *url.URL) domain.Entry {
	entry := feedEntry(item, feedURL)
	// hnrss puts the author's text, if any, before a rule and its own
	// boilerplate (article and comments URLs, points) after it.
	text, _, hasText := strings.Cut(item.Description, "<hr>")
	if !hasText {
		text = ""
	}
	entry.Summary = truncate(plainText(text), maxSummaryRunes)
	// Titles on HN are plain text, where "Vec<T>" is not a tag.
	entry.Title = collapseSpace(item.Title)
	return entry
}

func publishedAt(item *gofeed.Item) time.Time {
	for _, t := range []*time.Time{item.PublishedParsed, item.UpdatedParsed} {
		if t != nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

func plainText(html string) string {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return strings.TrimSpace(html)
	}
	doc.Find("script, style").Remove()
	doc.Find("p, div, li").BeforeHtml("\n")
	return multilineText(doc.Selection)
}

func truncate(s string, maxRunes int) string {
	if runes := []rune(s); len(runes) > maxRunes {
		return string(runes[:maxRunes])
	}
	return s
}
