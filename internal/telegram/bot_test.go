package telegram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf16"

	"github.com/zerlok/newsfeed/internal/alerting"
	"github.com/zerlok/newsfeed/internal/domain"
	"github.com/zerlok/newsfeed/internal/telegram/telegramtest"
)

var example = domain.Alert{
	ID: 12, Event: 1, Title: "Ansible Galaxy compromise", URL: "https://www.example.com/a", Site: "example.com",
	Source: 3, SourceURL: "https://feed.example/rss?key=private",
	Rule: domain.RuleRef{Rule: 1, Word: 5}, RuleKind: domain.RuleTool, RuleValue: "ansible", WordValue: "compromise",
}

type fakeStore struct {
	mutes []domain.Mute
	err   error
}

func (*fakeStore) Alert(_ context.Context, id domain.AlertID) (domain.Alert, bool, error) {
	return example, id == example.ID, nil
}

func (s *fakeStore) SaveMute(_ context.Context, mute domain.Mute, _ time.Time) error {
	if s.err == nil {
		s.mutes = append(s.mutes, mute)
	}
	return s.err
}

type world struct {
	server *telegramtest.Server
	store  *fakeStore
	log    strings.Builder
	bot    *Bot
}

func newWorld(t *testing.T) *world {
	t.Helper()
	acc, err := ParseAccount(telegramtest.Token, fmt.Sprint(telegramtest.Owner))
	if err != nil {
		t.Fatal(err)
	}
	w := &world{server: telegramtest.NewServer(), store: &fakeStore{}}
	w.bot, err = New(acc, w.store, w.server, slog.New(slog.NewTextHandler(&w.log, nil)), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// during runs the bot while do works. It must be called in a synctest bubble.
func (w *world) during(t *testing.T, do func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error)
	go func() { done <- errors.Join(w.bot.Run(ctx), w.bot.Close(t.Context())) }()
	do()
	synctest.Wait()
	cancel()
	start := time.Now()
	if err := <-done; err != nil {
		t.Error(err)
	}
	if took := time.Since(start); took != 0 {
		t.Errorf("took %v to stop", took)
	}
}

func (w *world) checkNoSecrets(t *testing.T, texts ...string) {
	t.Helper()
	for _, text := range append(texts, w.log.String()) {
		if strings.Contains(text, telegramtest.Token) || strings.Contains(text, fmt.Sprint(telegramtest.Owner)) {
			t.Errorf("a secret is in %q", text)
		}
	}
}

func TestSendAlert(t *testing.T) {
	w := newWorld(t)
	id, err := w.bot.SendAlert(t.Context(), example)
	if err != nil || id != 1 {
		t.Fatalf("message %d, %v", id, err)
	}
	call := w.server.Calls()[0]
	const want = "<b>Ansible Galaxy compromise</b>\n\nSite: example.com\nSource: feed.example/rss\nRule: ansible + compromise"
	if call.Params["text"] != want || call.Params["parse_mode"] != "HTML" || call.Params["chat_id"] != fmt.Sprint(telegramtest.Owner) {
		t.Errorf("sent %v", call.Params)
	}
	buttons := fmt.Sprint(call.Keyboard())
	if buttons != "[[{Open https://www.example.com/a } {More  more:12} {Mute  mute:12:e:a}]]" {
		t.Errorf("buttons %s", buttons)
	}
}

func TestAlertTextIsSafe(t *testing.T) {
	long := strings.Repeat("😀", 5000)
	tests := map[string]struct {
		change func(*domain.Alert)
		want   string
	}{
		"title":         {func(a *domain.Alert) { a.Title = "<a href=\"x\">&\nlook</a>" }, "<b>&lt;a href=&#34;x&#34;&gt;&amp; look&lt;/a&gt;</b>"},
		"rule":          {func(a *domain.Alert) { a.RuleKind, a.RuleValue = domain.RuleTitleRegex, "<b>.*" }, "Rule: title matches &lt;b&gt;.*"},
		"source":        {func(a *domain.Alert) { a.SourceURL = "https://a.example/<i>" }, "Source: a.example/&lt;i&gt;"},
		"invalid UTF-8": {func(a *domain.Alert) { a.Title = "a\xffb" }, "<b>a�b</b>"},
		"no title":      {func(a *domain.Alert) { a.Title = " " }, "<b>(no title)</b>"},
		"everything is long": {func(a *domain.Alert) {
			a.Title, a.URL, a.SourceURL, a.Site, a.RuleValue, a.WordValue = long, long, long, domain.Site(long), long, long
		}, "…</b>"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			alert := example
			tt.change(&alert)
			text := alertText(alert, "Link: "+shorten(alert.URL, maxURL))
			if !strings.Contains(text, tt.want) {
				t.Errorf("%q has no %q", text, tt.want)
			}
			if n := len(utf16.Encode([]rune(text))); n > 4096 {
				t.Errorf("%d characters", n)
			}
		})
	}
}

func TestSendAlertFailures(t *testing.T) {
	type response = telegramtest.Response
	tests := map[string]struct {
		response *response
		err      error
		wait     time.Duration
	}{
		"rate limit": {response: &response{ErrorCode: 429, Description: "Too Many Requests", Parameters: map[string]int{"retry_after": 7}}, wait: 7 * time.Second},
		"rejected":   {response: &response{ErrorCode: 400, Description: fmt.Sprintf("chat %d not found", telegramtest.Owner)}},
		"bad token":  {response: &response{ErrorCode: 401, Description: "Unauthorized"}},
		"unreachable": {err: &url.Error{
			Op: "Post", URL: "https://api.telegram.org/bot" + telegramtest.Token + "/sendMessage", Err: errors.New("no route for " + telegramtest.Token),
		}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.server.Respond = func(telegramtest.Call) (*response, error) { return tt.response, tt.err }
			_, err := w.bot.SendAlert(t.Context(), example)
			if err == nil {
				t.Fatal("no error")
			}
			w.checkNoSecrets(t, err.Error())
			var busy *alerting.BusyError
			if errors.As(err, &busy) != (tt.wait > 0) || busy != nil && busy.RetryAfter != tt.wait {
				t.Errorf("got %#v", err)
			}
		})
	}
}

func TestLinkThatNoButtonTakes(t *testing.T) {
	w := newWorld(t)
	w.server.Respond = func(call telegramtest.Call) (*telegramtest.Response, error) {
		if strings.Contains(call.Params["reply_markup"], `"url"`) {
			return &telegramtest.Response{ErrorCode: http.StatusBadRequest, Description: "Bad Request: BUTTON_URL_INVALID"}, nil
		}
		return nil, nil
	}
	if _, err := w.bot.SendAlert(t.Context(), example); err != nil {
		t.Fatal(err)
	}
	if calls := w.server.Calls(); len(calls) != 2 || !strings.HasSuffix(calls[1].Params["text"], "Link: "+example.URL) {
		t.Errorf("calls %v", calls)
	}
}

func TestMuteFlow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		press := func(data string) []telegramtest.Call {
			before := len(w.server.Calls())
			w.server.Press(telegramtest.Owner, 42, data)
			synctest.Wait()
			return w.server.Calls()[before:]
		}
		w.during(t, func() {
			calls := press("mute:12:e:a")
			const keyboard = "[[{✓ Event  mute:12:e:a} {Source  mute:12:s:a} {Site  mute:12:h:a} {Rule  mute:12:r:a}]" +
				" [{✓ Alerts only  mute:12:e:a} {Alerts and digest  mute:12:e:d}]" +
				" [{1 day  mute:12:e:a:1d} {1 week  mute:12:e:a:1w} {1 month  mute:12:e:a:1m} {Forever  mute:12:e:a:0}]" +
				" [{Back  back:12}]]"
			if len(calls) != 2 || calls[0].Method != "editMessageText" || calls[0].Params["message_id"] != "42" || calls[1].Method != "answerCallbackQuery" {
				t.Fatalf("calls %v", calls)
			}
			if got := fmt.Sprint(calls[0].Keyboard()); got != keyboard {
				t.Errorf("keyboard\n%s\nwant\n%s", got, keyboard)
			}

			calls = press("mute:12:r:d")
			if got := fmt.Sprint(calls[0].Keyboard()); !strings.Contains(got, "✓ Rule") || !strings.Contains(got, "✓ Alerts and digest") || strings.Contains(got, "✓ Event") {
				t.Errorf("keyboard %s", got)
			}
			if len(w.store.mutes) != 0 {
				t.Errorf("muted before the last choice: %v", w.store.mutes)
			}

			calls = press("mute:12:r:d:1w")
			until := time.Now().Add(7 * 24 * time.Hour)
			if want := (domain.Mute{Target: example.Rule, Scope: domain.MuteAlertsAndDigest, EndsAt: until}); len(w.store.mutes) != 1 || w.store.mutes[0] != want {
				t.Errorf("mutes %v, want %v", w.store.mutes, want)
			}
			if text := calls[0].Params["text"]; !strings.HasSuffix(text, "Muted until "+until.UTC().Format("2006-01-02 15:04 UTC")+": rule ansible + compromise (alerts and digest)") {
				t.Errorf("text %q", text)
			}
			if got := fmt.Sprint(calls[0].Keyboard()); !strings.Contains(got, "Open") {
				t.Errorf("keyboard %s", got)
			}
		})
	})
}

func TestEveryMuteChoice(t *testing.T) {
	now := time.Now()
	for target, wantTarget := range map[string]domain.MuteTarget{"e": example.Event, "s": example.Source, "h": example.Site, "r": example.Rule} {
		for scope, wantScope := range map[string]domain.MuteScope{"a": domain.MuteAlerts, "d": domain.MuteAlertsAndDigest} {
			for length, want := range map[string]time.Duration{"1d": 24 * time.Hour, "1w": 7 * 24 * time.Hour, "1m": 30 * 24 * time.Hour, "0": 0} {
				w := newWorld(t)
				w.bot.now = func() time.Time { return now }
				button, ok := parseButton("mute:12:" + target + ":" + scope + ":" + length)
				if !ok {
					t.Fatal("not understood")
				}
				if _, err := w.bot.mute(t.Context(), 1, example, button); err != nil {
					t.Fatal(err)
				}
				mute := domain.Mute{Target: wantTarget, Scope: wantScope}
				if want > 0 {
					mute.EndsAt = now.Add(want)
				}
				if w.store.mutes[0] != mute {
					t.Errorf("%s %s %s: got %v, want %v", target, scope, length, w.store.mutes[0], mute)
				}
			}
		}
	}
}

func TestPressAnswers(t *testing.T) {
	tests := map[string]struct {
		data, answer string
		storeErr     error
	}{
		"more":            {"more:12", "digest", nil},
		"deleted event":   {"more:99", "deleted", nil},
		"unknown button":  {"dance:12", "not supported", nil},
		"no data":         {"", "not supported", nil},
		"unknown target":  {"mute:12:x:a", "not supported", nil},
		"unknown length":  {"mute:12:e:a:9y", "not supported", nil},
		"failed mute":     {"mute:12:e:a:1d", "try again", errors.New("disk full")},
		"successful mute": {"mute:12:e:a:1d", "Muted", nil},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.store.err = tt.storeErr
				w.during(t, func() { w.server.Press(telegramtest.Owner, 1, tt.data) })
				calls := w.server.Calls()
				if len(calls) == 0 {
					t.Fatal("no answer")
				}
				last := calls[len(calls)-1]
				if last.Method != "answerCallbackQuery" || !strings.Contains(last.Params["text"], tt.answer) {
					t.Errorf("answer %v, want %q in it", last, tt.answer)
				}
			})
		})
	}
}

func TestOnlyTheOwnerIsHeard(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const stranger = telegramtest.Owner + 1
		w := newWorld(t)
		w.during(t, func() {
			w.server.Write(stranger, "/start")
			w.server.Press(stranger, 1, "more:12")
			w.server.Press(stranger, 1, "mute:12:e:a:0")
			w.server.Press(-telegramtest.Owner, 1, "mute:12:e:a:0")
		})
		if calls := w.server.Calls(); len(calls) != 0 || len(w.store.mutes) != 0 || w.log.Len() != 0 {
			t.Errorf("calls %v, mutes %v, log %q", calls, w.store.mutes, w.log.String())
		}
	})
}

// The bot goes on polling after errors, and doesn't log its secrets with them.
func TestPollingSurvivesErrors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		fails := 3
		acc, err := ParseAccount(telegramtest.Token, fmt.Sprint(telegramtest.Owner))
		if err != nil {
			t.Fatal(err)
		}
		transport := roundTripper(func(req *http.Request) (*http.Response, error) {
			if fails > 0 {
				fails--
				return nil, errors.New("no route to " + req.URL.String())
			}
			return w.server.RoundTrip(req)
		})
		if w.bot, err = New(acc, w.store, transport, slog.New(slog.NewTextHandler(&w.log, nil)), time.Now); err != nil {
			t.Fatal(err)
		}
		w.during(t, func() {
			w.server.Press(telegramtest.Owner, 1, "more:12")
			time.Sleep(time.Minute / 2)
		})
		if calls := w.server.Calls(); len(calls) != 1 {
			t.Errorf("calls %v", calls)
		}
		if n := strings.Count(w.log.String(), "no route"); n != 3 {
			t.Errorf("%d errors in the log", n)
		}
		w.checkNoSecrets(t)
	})
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestButtonDataFits(t *testing.T) {
	alert := example
	alert.ID = 1<<63 - 1
	rows := append(alertKeyboard(alert, true).InlineKeyboard, muteKeyboard(alert.ID, muteChoice{muteTargets[3], muteScopes[1]}).InlineKeyboard...)
	longest := 0
	for _, row := range rows {
		for _, button := range row {
			longest = max(longest, len(button.CallbackData))
			if button.CallbackData == "" {
				continue
			}
			if parsed, ok := parseButton(button.CallbackData); !ok || parsed.alert != alert.ID {
				t.Errorf("%q not understood", button.CallbackData)
			}
		}
	}
	if longest == 0 || longest > 64 {
		t.Errorf("%d bytes", longest)
	}
}
