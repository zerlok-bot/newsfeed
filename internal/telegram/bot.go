// Package telegram is the bot that talks to the owner: it delivers the alerts and lets
// the owner mute them.
package telegram

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/zerlok/newsfeed/internal/alerting"
	"github.com/zerlok/newsfeed/internal/domain"
)

const (
	// pollTimeout is how long Telegram may hold a request for updates, and
	// requestTimeout leaves room for its answer.
	pollTimeout    = 50 * time.Second
	requestTimeout = pollTimeout + 10*time.Second

	// pressTimeout bounds the work on one pressed button.
	pressTimeout = 15 * time.Second
)

// Store keeps the alerts and mutes.
type Store interface {
	// Alert returns an alert. ok is false when it is gone.
	Alert(ctx context.Context, id domain.AlertID) (alert domain.Alert, ok bool, err error)
	// SaveMute replaces an earlier mute of the same target.
	SaveMute(ctx context.Context, mute domain.Mute, at time.Time) error
}

// Bot works in the owner's chat and ignores every other one.
type Bot struct {
	account *account
	api     *bot.Bot
	store   Store
	log     *slog.Logger
	now     func() time.Time
}

// New builds a bot without contacting Telegram. transport carries its requests,
// normally http.DefaultTransport, and now is the clock, normally time.Now.
func New(acc Account, store Store, transport http.RoundTripper, log *slog.Logger, now func() time.Time) (*Bot, error) {
	secret := acc.reveal()
	b := &Bot{account: secret, store: store, log: log, now: now}
	api, err := bot.New(secret.token,
		bot.WithSkipGetMe(), // an unreachable Telegram must not keep the service from starting
		bot.WithHTTPClient(pollTimeout, &http.Client{Transport: transport, Timeout: requestTimeout}),
		bot.WithAllowedUpdates(bot.AllowedUpdates{models.AllowedUpdateMessage, models.AllowedUpdateCallbackQuery}),
		bot.WithNotAsyncHandlers(), // one press after the other, as they were made
		bot.WithMiddlewares(b.ownerOnly),
		bot.WithDefaultHandler(b.handle),
		bot.WithErrorsHandler(func(err error) {
			log.Warn("telegram bot error", "error", b.account.mask(err))
		}),
	)
	if err != nil {
		return nil, b.account.mask(err)
	}
	b.api = api
	return b, nil
}

// Run handles the owner's button presses until ctx is cancelled. Errors are logged and
// requests tried again, so they don't end it.
func (b *Bot) Run(ctx context.Context) error {
	b.api.Start(ctx)
	return nil
}

// Close has nothing to release: Run keeps nothing open when it returns.
func (*Bot) Close(context.Context) error { return nil }

// ownerOnly drops the updates from any chat but the owner's before a handler sees them.
func (b *Bot) ownerOnly(next bot.HandlerFunc) bot.HandlerFunc {
	return func(ctx context.Context, api *bot.Bot, update *models.Update) {
		if chat, ok := chatOf(update); ok && chat == b.account.owner {
			next(ctx, api, update)
		}
	}
}

func chatOf(update *models.Update) (id int64, ok bool) {
	switch {
	case update.Message != nil:
		return update.Message.Chat.ID, true
	case update.CallbackQuery != nil:
		// It has no message if the button wasn't in a message of this bot.
		if msg := update.CallbackQuery.Message; msg.Message != nil {
			return msg.Message.Chat.ID, true
		} else if msg.InaccessibleMessage != nil {
			return msg.InaccessibleMessage.Chat.ID, true
		}
	}
	return 0, false
}

// SendAlert sends the alert to the owner and returns the id of its message.
func (b *Bot) SendAlert(ctx context.Context, alert domain.Alert) (int, error) {
	messageID := 0
	err := withOpenButton(alert, "", func(text string, keyboard models.InlineKeyboardMarkup) error {
		msg, err := b.api.SendMessage(ctx, &bot.SendMessageParams{
			ChatID:             b.account.owner,
			Text:               text,
			ParseMode:          models.ParseModeHTML,
			LinkPreviewOptions: noPreview(),
			ReplyMarkup:        keyboard,
		})
		if err == nil {
			messageID = msg.ID
		}
		return err
	})
	if tooMany, ok := errors.AsType[*bot.TooManyRequestsError](err); ok && tooMany.RetryAfter > 0 {
		return 0, &alerting.BusyError{
			RetryAfter: time.Duration(tooMany.RetryAfter) * time.Second,
			Err:        b.account.mask(err),
		}
	}
	return messageID, b.account.mask(err)
}

// withOpenButton shows the alert with a button that opens the article. Telegram rejects
// a message with a link it doesn't accept in a button, such as one to a host without a
// dot. The link is then shown as text.
func withOpenButton(alert domain.Alert, note string, show func(text string, keyboard models.InlineKeyboardMarkup) error) error {
	err := show(alertText(alert, note), alertKeyboard(alert, true))
	if errors.Is(err, bot.ErrorBadRequest) && !isNotModified(err) {
		return show(alertText(alert, "Link: "+shorten(alert.URL, maxURL)+"\n"+note), alertKeyboard(alert, false))
	}
	return err
}

// isNotModified tells the answer to an edit that changes nothing, as after a second
// press of the same button. The library has no error of its own for it.
func isNotModified(err error) bool {
	return err != nil && strings.Contains(err.Error(), "message is not modified")
}

func noPreview() *models.LinkPreviewOptions {
	return &models.LinkPreviewOptions{IsDisabled: bot.True()}
}

// handle works on an update from the owner's chat. Messages have no meaning yet.
func (b *Bot) handle(ctx context.Context, _ *bot.Bot, update *models.Update) {
	query := update.CallbackQuery
	if query == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, pressTimeout)
	defer cancel()

	answer, err := b.press(ctx, query)
	if err != nil {
		b.log.ErrorContext(ctx, "button press failed", "error", b.account.mask(err))
		answer = "That didn't work. Please try again."
	}
	// Without an answer the button keeps showing that it is being worked on.
	if _, err := b.api.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{
		CallbackQueryID: query.ID,
		Text:            answer,
		ShowAlert:       err != nil,
	}); err != nil {
		b.log.WarnContext(ctx, "button press not answered", "error", b.account.mask(err))
	}
}

// press does what the button stands for and returns the answer to show, if any.
func (b *Bot) press(ctx context.Context, query *models.CallbackQuery) (answer string, err error) {
	button, ok := parseButton(query.Data)
	if !ok {
		return "This button is not supported any more.", nil
	}
	alert, ok, err := b.store.Alert(ctx, button.alert)
	if err != nil {
		return "", err
	}
	if !ok {
		return "This event was deleted.", nil
	}
	messageID := messageOf(query)
	switch button.action {
	case actionMore:
		return "Not available yet: it comes with the digest, because it needs Claude.", nil
	case actionBack:
		return "", b.showAlert(ctx, messageID, alert, "")
	case actionChoose:
		return "", b.edit(ctx, messageID, alertText(alert, "Mute what, where and for how long?"), muteKeyboard(alert.ID, button.choice))
	case actionMute:
		return b.mute(ctx, messageID, alert, button)
	default:
		return "", errors.New("unknown action")
	}
}

func (b *Bot) mute(ctx context.Context, messageID int, alert domain.Alert, button button) (string, error) {
	now := b.now()
	mute := domain.Mute{Target: button.choice.target.of(alert), Scope: button.choice.scope.scope}
	if button.length.length > 0 {
		mute.EndsAt = now.Add(button.length.length)
	}
	if err := b.store.SaveMute(ctx, mute, now); err != nil {
		return "", err
	}
	// The mute holds from here on, so a failed edit must not look like a failed mute.
	if err := b.showAlert(ctx, messageID, alert, muteNote(alert, button, mute.EndsAt)); err != nil {
		b.log.WarnContext(ctx, "mute not shown in its message", "error", b.account.mask(err))
	}
	return "Muted.", nil
}

// showAlert puts the alert back into its message, with a note below it.
func (b *Bot) showAlert(ctx context.Context, messageID int, alert domain.Alert, note string) error {
	return withOpenButton(alert, note, func(text string, keyboard models.InlineKeyboardMarkup) error {
		return b.edit(ctx, messageID, text, keyboard)
	})
}

func (b *Bot) edit(ctx context.Context, messageID int, text string, keyboard models.InlineKeyboardMarkup) error {
	_, err := b.api.EditMessageText(ctx, &bot.EditMessageTextParams{
		ChatID:             b.account.owner,
		MessageID:          messageID,
		Text:               text,
		ParseMode:          models.ParseModeHTML,
		LinkPreviewOptions: noPreview(),
		ReplyMarkup:        keyboard,
	})
	if isNotModified(err) {
		return nil
	}
	return err
}

func messageOf(query *models.CallbackQuery) int {
	if msg := query.Message.Message; msg != nil {
		return msg.ID
	}
	return query.Message.InaccessibleMessage.MessageID
}
