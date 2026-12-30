package sources

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/zerlok/newsfeed/internal/domain"
	"github.com/zerlok/newsfeed/internal/fetching"
)

const (
	telegramHost         = "t.me"
	telegramFallbackHost = "telegram.me"
)

var (
	channelPath        = regexp.MustCompile(`^/(?:s/)?([A-Za-z][A-Za-z0-9_]+)/?$`)
	backgroundImageURL = regexp.MustCompile(`background-image:\s*url\(['"]?([^'")]+)['"]?\)`)
)

// Telegram reads the public preview page of a channel, t.me/s/<name>. It needs
// no Telegram account.
type Telegram struct {
	client *http.Client
}

// channelPost is a post as the preview page shows it.
type channelPost struct {
	link     string // t.me/<name>/<id>
	text     string
	date     time.Time
	preview  linkPreview
	photoURL string // the first photo, if any
}

// linkPreview is the card Telegram adds for a link in a post. Its fields are
// empty when the post has none.
type linkPreview struct {
	url         string
	siteName    string
	title       string
	description string
}

func (r Telegram) Read(ctx context.Context, src domain.Source) (fetching.Reading, error) {
	name, err := channelName(src.URL)
	if err != nil {
		return fetching.Reading{}, err
	}
	reading, err := r.readFrom(ctx, telegramHost, name, src.Validators)
	if err == nil || ctx.Err() != nil {
		return reading, err
	}
	// The stored validators came from the main host, so they aren't sent to the
	// fallback, and the fallback's own aren't stored.
	reading, fallbackErr := r.readFrom(ctx, telegramFallbackHost, name, domain.Validators{})
	if fallbackErr != nil {
		return fetching.Reading{}, errors.Join(err, fallbackErr)
	}
	reading.Validators = domain.Validators{}
	return reading, nil
}

func (r Telegram) readFrom(ctx context.Context, host, name string, validators domain.Validators) (fetching.Reading, error) {
	page := "https://" + host + "/s/" + name
	resp, err := get(ctx, r.client, page, validators)
	if err != nil {
		return fetching.Reading{}, err
	}
	if resp.unchanged {
		return fetching.Reading{Unchanged: true}, nil
	}
	posts, err := parseChannel(resp.body)
	if err != nil {
		return fetching.Reading{}, fmt.Errorf("channel %s: %w", page, err)
	}
	entries := make([]domain.Entry, len(posts))
	for i, post := range posts {
		entries[i] = post.entry()
	}
	return fetching.Reading{Entries: entries, Validators: resp.validators}, nil
}

func channelName(source string) (string, error) {
	u, err := url.Parse(source)
	if err != nil {
		return "", err
	}
	match := channelPath.FindStringSubmatch(u.Path)
	if match == nil || (u.Host != telegramHost && u.Host != telegramFallbackHost) {
		return "", fmt.Errorf("not a Telegram channel: %s", source)
	}
	return match[1], nil
}

// parseChannel returns the posts of a preview page, oldest first. A page without
// any is an error: either the channel has no public preview, in which case t.me
// shows its contact page, or the markup changed.
func parseChannel(html string) ([]channelPost, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return nil, err
	}
	var posts []channelPost
	// "Channel created" and similar notices are messages too.
	doc.Find(".tgme_widget_message[data-post]").Not(".service_message").Each(func(_ int, message *goquery.Selection) {
		if post, ok := parseMessage(message); ok {
			posts = append(posts, post)
		}
	})
	if len(posts) == 0 {
		return nil, fmt.Errorf("%w: no public preview or unknown markup", errNoEntries)
	}
	return posts, nil
}

func parseMessage(message *goquery.Selection) (channelPost, bool) {
	date, err := time.Parse(time.RFC3339, message.Find(".tgme_widget_message_date time").AttrOr("datetime", ""))
	if err != nil {
		return channelPost{}, false
	}
	preview := message.Find(".tgme_widget_message_link_preview").First()
	return channelPost{
		link: telegramHost + "/" + message.AttrOr("data-post", ""),
		// A quoted post has a text element of its own, without this js- class.
		text: multilineText(message.Find(".js-message_text").First()),
		date: date.UTC(),
		preview: linkPreview{
			url:         preview.AttrOr("href", ""),
			siteName:    collapseSpace(preview.Find(".link_preview_site_name").Text()),
			title:       collapseSpace(preview.Find(".link_preview_title").Text()),
			description: multilineText(preview.Find(".link_preview_description")),
		},
		photoURL: backgroundImage(message.Find(".tgme_widget_message_photo_wrap").First()),
	}, true
}

func backgroundImage(s *goquery.Selection) string {
	match := backgroundImageURL.FindStringSubmatch(s.AttrOr("style", ""))
	if match == nil {
		return ""
	}
	return match[1]
}

// entry maps a post to the article it is about: the previewed page, or the post
// itself when it has no preview of an outside page.
func (p channelPost) entry() domain.Entry {
	entry := domain.Entry{
		GUID:        p.link,
		Title:       cmp.Or(firstLine(p.text), p.link),
		Summary:     p.text,
		URL:         "https://" + p.link,
		ImageURL:    p.photoURL,
		PublishedAt: p.date,
	}
	if article, err := domain.NormalizeURL(p.preview.url); err == nil && !isTelegram(article.Site()) {
		entry.URL = p.preview.url
		entry.Title = cmp.Or(p.preview.title, entry.Title)
		entry.Summary = cmp.Or(p.text, p.preview.description)
	}
	return entry
}

func isTelegram(site domain.Site) bool {
	return site == telegramHost || site == telegramFallbackHost
}
