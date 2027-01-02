package telegram

import (
	"fmt"
	"html"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/zerlok/newsfeed/internal/domain"
)

// Limits in characters that keep a message below Telegram's 4096, where a character
// outside the basic plane counts twice.
const (
	maxTitle = 300
	maxField = 100
	maxURL   = 1000
)

// alertText is the alert as Telegram's HTML, with an optional note below it. Titles,
// links and rules come from outside, so all of them are escaped.
func alertText(alert domain.Alert, note string) string {
	title := shorten(alert.Title, maxTitle)
	if title == "" {
		title = "(no title)"
	}
	text := "<b>" + html.EscapeString(title) + "</b>\n\n" + html.EscapeString(fmt.Sprintf(
		"Site: %s\nSource: %s\nRule: %s", shorten(string(alert.Site), maxField), sourceName(alert), ruleName(alert)))
	if note = strings.TrimSpace(note); note != "" {
		text += "\n\n" + html.EscapeString(note)
	}
	return text
}

// shorten puts a text on one line of at most limit characters.
func shorten(text string, limit int) string {
	runes := []rune(strings.Join(strings.Fields(strings.ToValidUTF8(text, "�")), " "))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit-1]) + "…"
}

// sourceName is the source's URL without its query, which can hold a private key.
func sourceName(alert domain.Alert) string {
	name := alert.SourceURL
	if u, err := url.Parse(name); err == nil {
		name = u.Host + u.Path
	}
	return shorten(name, maxField)
}

func ruleName(alert domain.Alert) string {
	value := shorten(alert.RuleValue, maxField)
	switch alert.RuleKind {
	case domain.RuleTitlePrefix:
		return "title starts with " + value
	case domain.RuleTitleRegex:
		return "title matches " + value
	case domain.RuleTool, domain.RuleWord:
		return value + " + " + shorten(alert.WordValue, maxField)
	default:
		return value
	}
}

// muteTarget, muteScope and muteLength are the choices of the mute keyboard. Their
// codes are part of the buttons of messages already sent, so they must not change.
type muteTarget struct {
	code, label string
	of          func(domain.Alert) domain.MuteTarget
	name        func(domain.Alert) string
}

type muteScope struct {
	code, label string
	scope       domain.MuteScope
}

type muteLength struct {
	code, label string
	length      time.Duration // zero means forever
}

const day = 24 * time.Hour

var (
	muteTargets = []muteTarget{
		{"e", "Event", func(a domain.Alert) domain.MuteTarget { return a.Event }, func(domain.Alert) string { return "this event" }},
		{"s", "Source", func(a domain.Alert) domain.MuteTarget { return a.Source }, func(a domain.Alert) string { return "source " + sourceName(a) }},
		{"h", "Site", func(a domain.Alert) domain.MuteTarget { return a.Site }, func(a domain.Alert) string { return "site " + shorten(string(a.Site), maxField) }},
		{"r", "Rule", func(a domain.Alert) domain.MuteTarget { return a.Rule }, func(a domain.Alert) string { return "rule " + ruleName(a) }},
	}
	muteScopes = []muteScope{
		{"a", "Alerts only", domain.MuteAlerts},
		{"d", "Alerts and digest", domain.MuteAlertsAndDigest},
	}
	muteLengths = []muteLength{
		{"1d", "1 day", day},
		{"1w", "1 week", 7 * day},
		{"1m", "1 month", 30 * day},
		{"0", "Forever", 0},
	}
)

// muteChoice is what is selected in the mute keyboard.
type muteChoice struct {
	target muteTarget
	scope  muteScope
}

type action int

const (
	actionMore action = iota
	actionBack
	actionChoose // show the mute keyboard with choice selected
	actionMute
)

// button is what a button stands for.
type button struct {
	action action
	alert  domain.AlertID
	choice muteChoice // for actionChoose and actionMute
	length muteLength // for actionMute
}

// The data of a button is "more:<alert>", "back:<alert>", "mute:<alert>:<target>:<scope>"
// or the last one with ":<length>". The longest is 31 bytes of the 64 allowed.
func moreData(alert domain.AlertID) string { return fmt.Sprintf("more:%d", alert) }
func backData(alert domain.AlertID) string { return fmt.Sprintf("back:%d", alert) }

func chooseData(alert domain.AlertID, choice muteChoice) string {
	return fmt.Sprintf("mute:%d:%s:%s", alert, choice.target.code, choice.scope.code)
}

func parseButton(data string) (button, bool) {
	parts := strings.Split(data, ":")
	if len(parts) < 2 {
		return button{}, false
	}
	id, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return button{}, false
	}
	b := button{alert: domain.AlertID(id)}
	switch {
	case parts[0] == "more" && len(parts) == 2:
		b.action = actionMore
		return b, true
	case parts[0] == "back" && len(parts) == 2:
		b.action = actionBack
		return b, true
	case parts[0] != "mute" || len(parts) < 4 || len(parts) > 5:
		return button{}, false
	}
	target := slices.IndexFunc(muteTargets, func(t muteTarget) bool { return t.code == parts[2] })
	scope := slices.IndexFunc(muteScopes, func(s muteScope) bool { return s.code == parts[3] })
	if target < 0 || scope < 0 {
		return button{}, false
	}
	b.action, b.choice = actionChoose, muteChoice{muteTargets[target], muteScopes[scope]}
	if len(parts) == 5 {
		length := slices.IndexFunc(muteLengths, func(l muteLength) bool { return l.code == parts[4] })
		if length < 0 {
			return button{}, false
		}
		b.action, b.length = actionMute, muteLengths[length]
	}
	return b, true
}

func alertKeyboard(alert domain.Alert, withOpen bool) models.InlineKeyboardMarkup {
	var row []models.InlineKeyboardButton
	if withOpen {
		row = append(row, models.InlineKeyboardButton{Text: "Open", URL: strings.TrimSpace(alert.URL)})
	}
	row = append(row,
		models.InlineKeyboardButton{Text: "More", CallbackData: moreData(alert.ID)},
		models.InlineKeyboardButton{Text: "Mute", CallbackData: chooseData(alert.ID, muteChoice{muteTargets[0], muteScopes[0]})},
	)
	return models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{row}}
}

// muteKeyboard has a row for each choice. The first two only change the selection,
// which the buttons themselves carry; a length completes the mute.
func muteKeyboard(alert domain.AlertID, selected muteChoice) models.InlineKeyboardMarkup {
	var targets, scopes, lengths []models.InlineKeyboardButton
	for _, target := range muteTargets {
		targets = append(targets, models.InlineKeyboardButton{
			Text:         tick(target.label, target.code == selected.target.code),
			CallbackData: chooseData(alert, muteChoice{target, selected.scope}),
		})
	}
	for _, scope := range muteScopes {
		scopes = append(scopes, models.InlineKeyboardButton{
			Text:         tick(scope.label, scope.code == selected.scope.code),
			CallbackData: chooseData(alert, muteChoice{selected.target, scope}),
		})
	}
	for _, length := range muteLengths {
		lengths = append(lengths, models.InlineKeyboardButton{
			Text:         length.label,
			CallbackData: chooseData(alert, selected) + ":" + length.code,
		})
	}
	back := []models.InlineKeyboardButton{{Text: "Back", CallbackData: backData(alert)}}
	return models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{targets, scopes, lengths, back}}
}

func tick(label string, selected bool) string {
	if selected {
		return "✓ " + label
	}
	return label
}

func muteNote(alert domain.Alert, button button, endsAt time.Time) string {
	until := "forever"
	if !endsAt.IsZero() {
		until = "until " + endsAt.UTC().Format("2006-01-02 15:04 UTC")
	}
	return fmt.Sprintf("Muted %s: %s (%s)", until, button.choice.target.name(alert), strings.ToLower(button.choice.scope.label))
}
