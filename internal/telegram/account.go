package telegram

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const masked = "***"

var tokenFormat = regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]+$`)

// Account is the bot's token together with the chat it works in. Printing or logging
// it shows neither.
type Account struct {
	// A function, because fmt can't call Format on an unexported field of another struct
	// and would print the values there, also behind a pointer.
	reveal func() *account
}

type account struct {
	token string
	owner int64
}

// ParseAccount checks the token of a bot and the id of the owner's private chat with
// it. Its errors don't quote them.
func ParseAccount(token, chatID string) (Account, error) {
	var tokenErr, chatErr error
	if !tokenFormat.MatchString(token) {
		tokenErr = ErrInvalidToken
	}
	owner, err := strconv.ParseInt(chatID, 10, 64)
	// The id of a group is negative, and anyone in a group could press the buttons.
	if err != nil || owner <= 0 {
		chatErr = ErrInvalidChatID
	}
	if err := errors.Join(tokenErr, chatErr); err != nil {
		return Account{}, err
	}
	return Account{func() *account { return &account{token: token, owner: owner} }}, nil
}

// Errors of ParseAccount.
var (
	ErrInvalidToken  = errors.New("not a bot token as @BotFather gives it")
	ErrInvalidChatID = errors.New("not the id of a private chat, a positive number")
)

// Format masks the account for every verb.
func (Account) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(masked)) }

// mask hides the account in the text of an error, which can quote a request or its URL.
func (a *account) mask(err error) error {
	if err == nil {
		return nil
	}
	return &maskedError{
		text: strings.NewReplacer(a.token, masked, strconv.FormatInt(a.owner, 10), masked).Replace(err.Error()),
		err:  err,
	}
}

// maskedError keeps the original error for errors.Is and errors.As only.
type maskedError struct {
	text string
	err  error
}

func (e *maskedError) Error() string { return e.text }
func (e *maskedError) Unwrap() error { return e.err }
