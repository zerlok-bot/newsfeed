package alerting

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zerlok/newsfeed/internal/domain"
)

// fakeStore keeps when each alert is due. Sent alerts are gone from it.
type fakeStore struct {
	due      map[domain.AlertID]time.Time
	attempts map[domain.AlertID]int
	sent     map[domain.AlertID]int // message ids
	markErrs int                    // how many calls of MarkAlertSent fail
}

func newStore(ids ...domain.AlertID) *fakeStore {
	s := &fakeStore{due: map[domain.AlertID]time.Time{}, attempts: map[domain.AlertID]int{}, sent: map[domain.AlertID]int{}}
	for _, id := range ids {
		s.due[id] = time.Time{}
	}
	return s
}

func (s *fakeStore) NextAlert(_ context.Context, at time.Time) (domain.Alert, bool, error) {
	var next domain.AlertID
	for id, due := range s.due {
		if !due.After(at) && (next == 0 || due.Before(s.due[next]) || due.Equal(s.due[next]) && id < next) {
			next = id
		}
	}
	return domain.Alert{ID: next, Attempts: s.attempts[next]}, next != 0, nil
}

func (s *fakeStore) MarkAlertSent(ctx context.Context, id domain.AlertID, messageID int, _ time.Time) error {
	if s.markErrs > 0 {
		s.markErrs--
		return errors.New("disk full")
	}
	delete(s.due, id)
	s.sent[id] = messageID
	return ctx.Err()
}

func (s *fakeStore) PostponeAlert(_ context.Context, id domain.AlertID, until time.Time) error {
	s.due[id] = until
	s.attempts[id]++
	return nil
}

type attempt struct {
	alert domain.AlertID
	after time.Duration
}

// fakeSender records the attempts. The message id is the alert's id plus 100.
type fakeSender struct {
	start    time.Time
	attempts []attempt
	send     func(ctx context.Context, attempt int, id domain.AlertID) error
}

func (s *fakeSender) SendAlert(ctx context.Context, alert domain.Alert) (int, error) {
	s.attempts = append(s.attempts, attempt{alert.ID, time.Since(s.start)})
	if s.send != nil {
		if err := s.send(ctx, len(s.attempts), alert.ID); err != nil {
			return 0, err
		}
	}
	return int(alert.ID) + 100, nil
}

func TestRun(t *testing.T) {
	errDown := errors.New("network down")
	tests := map[string]struct {
		markErrs int
		send     func(ctx context.Context, attempt int, id domain.AlertID) error
		want     []attempt
		unsent   int
	}{
		"one by one": {want: []attempt{{1, 0}, {2, time.Second}}},
		"unreachable, then back": {
			send: func(_ context.Context, attempt int, _ domain.AlertID) error {
				if attempt <= 4 {
					return errDown
				}
				return nil
			},
			want: []attempt{{1, 0}, {2, time.Second}, {1, 5 * time.Second}, {2, 6 * time.Second}, {1, 15 * time.Second}, {2, 16 * time.Second}},
		},
		"a rejected alert doesn't hold up the others": {
			send: func(_ context.Context, attempt int, id domain.AlertID) error {
				if id == 1 {
					return errDown
				}
				return nil
			},
			want:   []attempt{{1, 0}, {2, time.Second}, {1, 5 * time.Second}, {1, 15 * time.Second}, {1, 35 * time.Second}},
			unsent: 1,
		},
		"a rate limit holds up all": {
			send: func(_ context.Context, attempt int, _ domain.AlertID) error {
				if attempt == 1 {
					return &BusyError{RetryAfter: 20 * time.Second, Err: errDown}
				}
				return nil
			},
			want: []attempt{{1, 0}, {2, 20 * time.Second}, {1, 21 * time.Second}},
		},
		"a sent alert that can't be marked isn't sent again": {
			markErrs: 3,
			want:     []attempt{{1, 0}, {2, 5 * time.Second}},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				store := newStore(1, 2)
				store.markErrs = tt.markErrs
				sender := &fakeSender{start: time.Now(), send: tt.send}
				// The idle checks fall on odd moments, so the attempts are compared by the
				// second and with room for one check.
				ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
				defer cancel()
				alerter := New(store, sender, slog.New(slog.DiscardHandler), time.Now)
				if err := errors.Join(alerter.Run(ctx), alerter.Close(t.Context())); err != nil {
					t.Error(err)
				}
				if !slices.EqualFunc(sender.attempts, tt.want, func(got, want attempt) bool {
					return got.alert == want.alert && got.after >= want.after && got.after <= want.after+2*checkEvery
				}) {
					t.Errorf("attempts %v, want about %v", sender.attempts, tt.want)
				}
				if len(store.due) != tt.unsent {
					t.Errorf("unsent %v, want %d", store.due, tt.unsent)
				}
				if store.sent[2] != 102 {
					t.Errorf("messages %v", store.sent)
				}
			})
		})
	}
}

func TestStopWhileSending(t *testing.T) {
	tests := map[string]struct {
		answersAfter time.Duration
		markErrs     int
		wantSent     bool
		wantErr      bool
		wantTook     time.Duration
	}{
		"the message arrives":              {time.Second, 0, true, false, time.Second},
		"no answer in time":                {time.Minute, 0, false, false, stopGrace},
		"arrives but can't be marked once": {time.Second, 1, true, false, time.Second},
		"arrives but can't be marked":      {time.Second, 9, false, true, time.Second},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				store := newStore(1)
				store.markErrs = tt.markErrs
				ctx, cancel := context.WithCancel(t.Context())
				var stopped time.Time
				sender := &fakeSender{send: func(ctx context.Context, _ int, _ domain.AlertID) error {
					stopped = time.Now()
					cancel()
					select {
					case <-time.After(tt.answersAfter):
						return nil
					case <-ctx.Done():
						return ctx.Err()
					}
				}}
				err := New(store, sender, slog.New(slog.DiscardHandler), time.Now).Run(ctx)
				if (err != nil) != tt.wantErr {
					t.Errorf("got error %v", err)
				}
				if took := time.Since(stopped); took != tt.wantTook {
					t.Errorf("stopped after %v, want %v", took, tt.wantTook)
				}
				if _, sent := store.sent[1]; sent != tt.wantSent || store.attempts[1] != 0 {
					t.Errorf("marked as sent: %t, postponed %d times", sent, store.attempts[1])
				}
			})
		})
	}
}

func TestRetryPause(t *testing.T) {
	for attempts, want := range map[int]time.Duration{0: 5 * time.Second, 1: 10 * time.Second, 5: 160 * time.Second, 6: maxRetry, 1000: maxRetry} {
		if got := retryPause(attempts); got != want {
			t.Errorf("after %d attempts %v, want %v", attempts, got, want)
		}
	}
}
