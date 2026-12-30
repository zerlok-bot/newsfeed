package sources

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zerlok/newsfeed/internal/domain"
)

// The telegram_*.html fixtures are pages saved from t.me/s/<name>, cut down to a
// few posts.

func TestParseChannel(t *testing.T) {
	type want struct {
		textStart, textEnd string
		date               time.Time
		preview            linkPreview
		photoStart         string
	}
	at := func(month time.Month, day, hour, minute, sec int) time.Time {
		return time.Date(2026, month, day, hour, minute, sec, 0, time.UTC)
	}
	tests := map[string]map[string]want{
		"telegram_durov.html": {
			// Quotes another post, whose text must not be taken for its own.
			"t.me/durov/573": {
				"💰 He actually paid $1,000,000 in Grams for @liar.\n\nhttps://fragment.com/username/liar\n\n", "damage his new brand.",
				at(11, 25, 12, 56, 51),
				linkPreview{"https://fragment.com/username/liar", "Fragment Auctions", "Buy @liar",
					"Check the current availability of @liar, a Telegram collectible username."},
				"",
			},
			"t.me/durov/575": {
				"🚨 iPhone users are being hacked", "older iOS versions:",
				at(11, 27, 23, 0, 4), linkPreview{}, "https://cdn4.telesco.pe/file/VirDi8sf",
			},
			"t.me/durov/580": {
				"Speed gains across Telegram apps in the last 7 weeks:\n\n💬 Chat updates — 5× faster\n🚀", "",
				at(12, 1, 19, 16, 53), linkPreview{}, "",
			},
		},
		"telegram_telegram.html": {
			// Has a video, whose thumbnail is not a photo.
			"t.me/telegram/441": {
				"Bot-to-Bot Communication. Bots are now able", "",
				at(5, 14, 16, 8, 31), linkPreview{}, "",
			},
			"t.me/telegram/452": {
				"Ephemeral Bot Messages. You can now send", "",
				at(7, 19, 17, 57, 31), linkPreview{}, "https://cdn1.telesco.pe/file/H5B9Bmki",
			},
		},
	}
	links := map[string][]string{
		"telegram_durov.html":    {"t.me/durov/573", "t.me/durov/575", "t.me/durov/578", "t.me/durov/580"},
		"telegram_telegram.html": {"t.me/telegram/441", "t.me/telegram/445", "t.me/telegram/452"},
	}
	for file, posts := range tests {
		got, err := parseChannel(fixture(t, file))
		if err != nil {
			t.Fatal(err)
		}
		byLink := map[string]channelPost{}
		var gotLinks []string
		for _, post := range got {
			byLink[post.link] = post
			gotLinks = append(gotLinks, post.link)
		}
		if !slices.Equal(gotLinks, links[file]) {
			t.Errorf("%s: got posts %v, want %v", file, gotLinks, links[file])
		}
		for link, want := range posts {
			t.Run(link, func(t *testing.T) {
				post := byLink[link]
				if !strings.HasPrefix(post.text, want.textStart) || !strings.HasSuffix(post.text, want.textEnd) {
					t.Errorf("text %q", post.text)
				}
				if !post.date.Equal(want.date) {
					t.Errorf("date %v, want %v", post.date, want.date)
				}
				if post.preview != want.preview {
					t.Errorf("preview %+v, want %+v", post.preview, want.preview)
				}
				if !strings.HasPrefix(post.photoURL, want.photoStart) || (want.photoStart == "") != (post.photoURL == "") {
					t.Errorf("photo %q, want %q...", post.photoURL, want.photoStart)
				}
			})
		}
	}
}

func TestParseChannelSkipsServiceMessages(t *testing.T) {
	message := func(class, id string) string {
		return `<div class="tgme_widget_message ` + class + `" data-post="news/` + id + `">
			<a class="tgme_widget_message_date"><time datetime="2026-12-30T10:00:00+00:00"></time></a></div>`
	}
	got, err := parseChannel(message("service_message", "1") + message("", "2"))
	if err != nil || len(got) != 1 || got[0].link != "t.me/news/2" {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestChannelPostEntry(t *testing.T) {
	tests := map[string]struct {
		post                channelPost
		title, summary, url string
	}{
		"text only": {
			channelPost{link: "t.me/news/1", text: "Headline\nMore text"},
			"Headline", "Headline\nMore text", "https://t.me/news/1",
		},
		"preview of an article": {
			channelPost{link: "t.me/news/2", text: "Look", preview: linkPreview{url: "https://example.com/a", title: "Article"}},
			"Article", "Look", "https://example.com/a",
		},
		"preview without text": {
			channelPost{link: "t.me/news/3", preview: linkPreview{url: "https://example.com/a", title: "Article", description: "About"}},
			"Article", "About", "https://example.com/a",
		},
		"preview of another post": {
			channelPost{link: "t.me/news/4", text: "See", preview: linkPreview{url: "http://t.me/other/9", title: "Other"}},
			"See", "See", "https://t.me/news/4",
		},
		"photo only": {
			channelPost{link: "t.me/news/5", photoURL: "https://cdn.example/1.jpg"},
			"t.me/news/5", "", "https://t.me/news/5",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got := tt.post.entry()
			if got.Title != tt.title || got.Summary != tt.summary || got.URL != tt.url ||
				got.GUID != tt.post.link || got.ImageURL != tt.post.photoURL {
				t.Errorf("got %+v", got)
			}
		})
	}
}

func TestTelegramFallback(t *testing.T) {
	const primary, fallback = "https://t.me/s/durov", "https://telegram.me/s/durov"
	channel := answer{status: 200, body: fixture(t, "telegram_durov.html"), header: map[string]string{"ETag": `"v2"`}}
	noPreview := answer{status: 200, body: fixture(t, "telegram_no_preview.html")}

	tests := map[string]struct {
		answers   map[string]answer
		requested []string
		wantETag  string
		wantErr   bool
	}{
		"primary works":        {map[string]answer{primary: channel}, []string{primary}, `"v2"`, false},
		"primary unreachable":  {map[string]answer{fallback: channel}, []string{primary, fallback}, "", false},
		"primary refuses":      {map[string]answer{primary: {status: 429}, fallback: channel}, []string{primary, fallback}, "", false},
		"both unreachable":     {nil, []string{primary, fallback}, "", true},
		"no preview on either": {map[string]answer{primary: noPreview, fallback: noPreview}, []string{primary, fallback}, "", true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			web := &fakeWeb{answers: tt.answers}
			got, err := web.read(t.Context(), domain.Source{
				Kind: domain.KindTelegram, URL: "https://t.me/durov", Validators: domain.Validators{ETag: `"v1"`},
			})
			if !slices.Equal(web.requested(), tt.requested) {
				t.Errorf("requested %v, want %v", web.requested(), tt.requested)
			}
			if len(web.requests) == 2 && web.requests[1].Header.Get("If-None-Match") != "" {
				t.Error("sent the primary host's validators to the fallback")
			}
			if tt.wantErr {
				if err == nil {
					t.Errorf("got %+v", got)
				}
				return
			}
			if err != nil || len(got.Entries) != 4 || got.Validators.ETag != tt.wantETag {
				t.Errorf("got %d entries, validators %+v, %v", len(got.Entries), got.Validators, err)
			}
		})
	}
}

func TestTelegramNoPreviewError(t *testing.T) {
	if _, err := parseChannel(fixture(t, "telegram_no_preview.html")); !errors.Is(err, errNoEntries) {
		t.Errorf("got %v", err)
	}
}

func TestChannelName(t *testing.T) {
	tests := map[string]string{
		"https://t.me/s/durov":        "durov",
		"https://t.me/durov":          "durov",
		"https://telegram.me/durov/":  "durov",
		"https://t.me/+AbCdEf":        "",
		"https://t.me/s/durov/573":    "",
		"https://example.com/s/durov": "",
	}
	for source, want := range tests {
		if got, err := channelName(source); got != want || (err != nil) != (want == "") {
			t.Errorf("%s: got %q, %v", source, got, err)
		}
	}
}
