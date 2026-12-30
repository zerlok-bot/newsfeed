package sources

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"github.com/zerlok/newsfeed/internal/domain"
	"github.com/zerlok/newsfeed/internal/fetching"
)

// Page watches a page that has no feed. Its entries carry no date and are told
// apart by their link.
type Page struct {
	client *http.Client
}

func (r Page) Read(ctx context.Context, src domain.Source) (fetching.Reading, error) {
	resp, err := get(ctx, r.client, src.URL, src.Validators)
	if err != nil {
		return fetching.Reading{}, err
	}
	if resp.unchanged {
		return fetching.Reading{Unchanged: true}, nil
	}
	entries, err := parsePage(resp.body, resp.url, src.Selectors)
	if err != nil {
		return fetching.Reading{}, fmt.Errorf("page %s: %w", src.URL, err)
	}
	return fetching.Reading{Entries: entries, Validators: resp.validators}, nil
}

func parsePage(html string, pageURL *url.URL, selectors domain.PageSelectors) ([]domain.Entry, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return nil, err
	}
	// goquery matches nothing for an invalid selector, so that ends up here too.
	titles, links := doc.Find(selectors.Title), doc.Find(selectors.Link)
	if links.Length() == 0 {
		return nil, fmt.Errorf("%w: link selector %q matches nothing", errNoEntries, selectors.Link)
	}
	if titles.Length() != links.Length() {
		return nil, fmt.Errorf("selectors match %d titles but %d links", titles.Length(), links.Length())
	}

	var entries []domain.Entry
	for i := range links.Length() {
		link := resolve(pageURL, links.Eq(i).AttrOr("href", ""))
		if link == "" {
			continue
		}
		guid := link
		// The normalized link stays the same when a page varies its tracking
		// parameters.
		if article, err := domain.NormalizeURL(link); err == nil {
			guid = article.String()
		}
		entries = append(entries, domain.Entry{
			GUID:  guid,
			Title: collapseSpace(titles.Eq(i).Text()),
			URL:   link,
		})
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("%w: link selector %q matches no element with a href", errNoEntries, selectors.Link)
	}
	return entries, nil
}
