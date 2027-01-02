// Package alerting sends the stored alerts to the owner.
package alerting

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/zerlok/newsfeed/internal/domain"
)

const (
	// checkEvery is how soon a new alert is noticed.
	checkEvery = 2 * time.Second

	// sendGap keeps to Telegram's limit of one message per second in a chat.
	sendGap = time.Second

	sendTimeout = 30 * time.Second

	// stopGrace is what a message on its way gets to arrive once the service is told
	// to stop, and recordTimeout what storing that it was sent may then take.
	// Together they fit into the service's time to stop.
	stopGrace     = 3 * time.Second
	recordTimeout = time.Second

	// The pause after a failed attempt doubles from firstRetry to maxRetry.
	firstRetry = 5 * time.Second
	maxRetry   = 5 * time.Minute
)

// Store keeps the alerts.
type Store interface {
	// NextAlert returns an unsent alert that is due and not muted, if there is one.
	NextAlert(ctx context.Context, at time.Time) (domain.Alert, bool, error)
	MarkAlertSent(ctx context.Context, id domain.AlertID, messageID int, at time.Time) error
	PostponeAlert(ctx context.Context, id domain.AlertID, until time.Time) error
}

// Sender delivers an alert and returns the id of its message.
type Sender interface {
	SendAlert(ctx context.Context, alert domain.Alert) (messageID int, err error)
}

// BusyError means that the receiver takes no message at all for some time.
type BusyError struct {
	RetryAfter time.Duration
	Err        error
}

func (e *BusyError) Error() string { return e.Err.Error() }
func (e *BusyError) Unwrap() error { return e.Err }

// Alerter sends the alerts one by one. An alert stays in the store until it is sent,
// so a failure or a restart only delays it.
type Alerter struct {
	store  Store
	sender Sender
	log    *slog.Logger
	now    func() time.Time

	// delivered is an alert that was sent but isn't marked so in the store yet. It is
	// kept until it is marked: the store would return it again.
	delivered *delivery
}

type delivery struct {
	alert     domain.AlertID
	messageID int
	at        time.Time
}

// New builds an alerter. now is the clock, normally time.Now.
func New(store Store, sender Sender, log *slog.Logger, now func() time.Time) *Alerter {
	return &Alerter{store: store, sender: sender, log: log, now: now}
}

// Run sends alerts until ctx is cancelled. Errors of the sender or the store are logged
// and the alert is tried again later. Run fails only if it has to stop before it could
// mark an alert as sent, because the next start will send that one again.
func (a *Alerter) Run(ctx context.Context) error {
	for ctx.Err() == nil {
		wait, err := a.sendNext(ctx)
		if err != nil && ctx.Err() == nil {
			a.log.ErrorContext(ctx, "alert failed, will retry", "error", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
	if err := a.record(ctx); err != nil {
		return fmt.Errorf("an alert will be sent again after the next start: %w", err)
	}
	return nil
}

// Close has nothing to release: Run keeps nothing open when it returns.
func (*Alerter) Close(context.Context) error { return nil }

// sendNext sends the next alert, if there is one, and says how long to wait before the
// call after this one.
func (a *Alerter) sendNext(ctx context.Context) (wait time.Duration, err error) {
	if err := a.record(ctx); err != nil {
		return checkEvery, err
	}
	alert, ok, err := a.store.NextAlert(ctx, a.now())
	if err != nil || !ok {
		return checkEvery, err
	}
	messageID, err := a.send(ctx, alert)
	if err == nil {
		a.delivered = &delivery{alert: alert.ID, messageID: messageID, at: a.now()}
		return sendGap, a.record(ctx)
	}
	if ctx.Err() != nil {
		return 0, err
	}
	wait, pause := sendGap, retryPause(alert.Attempts)
	if busy, ok := errors.AsType[*BusyError](err); ok {
		wait, pause = busy.RetryAfter, busy.RetryAfter
	}
	err = fmt.Errorf("send alert %d: %w", alert.ID, err)
	return wait, errors.Join(err, a.store.PostponeAlert(ctx, alert.ID, a.now().Add(pause)))
}

// send doesn't break off at once when ctx is cancelled: nobody could tell then whether
// the message has arrived.
func (a *Alerter) send(ctx context.Context, alert domain.Alert) (int, error) {
	sendCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sendTimeout)
	defer cancel()
	defer context.AfterFunc(ctx, func() {
		select {
		case <-sendCtx.Done():
		case <-time.After(stopGrace):
			cancel()
		}
	})()
	return a.sender.SendAlert(sendCtx, alert)
}

// record marks the delivered alert as sent, also after ctx is cancelled.
func (a *Alerter) record(ctx context.Context) error {
	if a.delivered == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
	defer cancel()
	if err := a.store.MarkAlertSent(ctx, a.delivered.alert, a.delivered.messageID, a.delivered.at); err != nil {
		return err
	}
	a.delivered = nil
	return nil
}

func retryPause(attempts int) time.Duration {
	pause := firstRetry
	for range attempts {
		if pause *= 2; pause >= maxRetry {
			return maxRetry
		}
	}
	return pause
}
