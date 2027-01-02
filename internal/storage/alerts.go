package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/zerlok/newsfeed/internal/domain"
	"github.com/zerlok/newsfeed/internal/storage/queries"
)

// Rules returns the rules for critical news, oldest first.
func (db *DB) Rules(ctx context.Context) ([]domain.Rule, error) {
	rows, err := queries.New(db.sql).Rules(ctx)
	if err != nil {
		return nil, fmt.Errorf("list rules: %w", err)
	}
	var rules []domain.Rule
	for _, row := range rows {
		rules = append(rules, domain.Rule{
			ID:        domain.RuleID(row.ID),
			Kind:      domain.RuleKind(row.Kind),
			Value:     row.Value,
			AlwaysAsk: row.AlwaysAsk != 0,
		})
	}
	return rules, nil
}

// alertDecider decides which posts of one fetch alert.
type alertDecider struct {
	q      *queries.Queries
	source domain.SourceID
	at     time.Time
	// firstRead is set for a source that was never read before. What it brings can be
	// weeks old, so nothing in it alerts.
	firstRead bool
}

// decide stores an alert to be sent if a strong match isn't muted and the event had no
// alert lately. An event that could be critical but doesn't qualify for an alert is
// stored as possibly critical.
func (d *alertDecider) decide(ctx context.Context, event domain.EventID, article queries.Article, post domain.Post) error {
	for _, match := range post.Critical {
		if match.Grade != domain.Strong || d.firstRead {
			// The strong matches come first, so none that may alert is left.
			return d.q.AddPossiblyCritical(ctx, queries.AddPossiblyCriticalParams{
				EventID:   int64(event),
				RuleID:    int64(match.Ref.Rule),
				WordID:    optionalID(match.Ref.Word),
				MatchedAt: d.at.Unix(),
			})
		}
		muted, err := isMuted(ctx, d.q, event, d.source, domain.Site(article.Site), match.Ref, d.at)
		if err != nil {
			return err
		}
		if !muted {
			return d.alert(ctx, event, article, post.Entry.Title, match.Ref)
		}
	}
	return nil
}

func (d *alertDecider) alert(ctx context.Context, event domain.EventID, article queries.Article, title string, rule domain.RuleRef) error {
	alerted, err := d.q.EventAlerted(ctx, queries.EventAlertedParams{
		EventID: int64(event),
		Since:   unixTime(d.at.Add(-domain.AlertPause)),
	})
	if err != nil || alerted {
		return err
	}
	return d.q.AddAlert(ctx, queries.AddAlertParams{
		EventID:   int64(event),
		ArticleID: article.ID,
		SourceID:  int64(d.source),
		RuleID:    int64(rule.Rule),
		WordID:    optionalID(rule.Word),
		Title:     title,
		RetryAt:   d.at.Unix(),
	})
}

func isMuted(ctx context.Context, q *queries.Queries, event domain.EventID, source domain.SourceID, site domain.Site, rule domain.RuleRef, at time.Time) (bool, error) {
	return q.Muted(ctx, queries.MutedParams{
		At:       unixTime(at),
		EventID:  optionalID(event),
		SourceID: optionalID(source),
		Site:     sql.NullString{String: string(site), Valid: true},
		RuleID:   optionalID(rule.Rule),
		WordID:   optionalID(rule.Word),
	})
}

// Alert returns an alert, sent or not. ok is false when it is gone, which happens once
// its event is deleted.
func (db *DB) Alert(ctx context.Context, id domain.AlertID) (alert domain.Alert, ok bool, err error) {
	alert, err = getAlert(ctx, queries.New(db.sql), int64(id))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Alert{}, false, nil
	}
	if err != nil {
		return domain.Alert{}, false, fmt.Errorf("read alert %d: %w", id, err)
	}
	return alert, true, nil
}

func getAlert(ctx context.Context, q *queries.Queries, id int64) (domain.Alert, error) {
	row, err := q.Alert(ctx, id)
	if err != nil {
		return domain.Alert{}, err
	}
	return domain.Alert{
		ID:        domain.AlertID(row.Alert.ID),
		Event:     domain.EventID(row.Alert.EventID),
		Title:     row.Alert.Title,
		URL:       row.URL,
		Site:      domain.Site(row.Site),
		Source:    domain.SourceID(row.Alert.SourceID),
		SourceURL: row.SourceURL,
		Rule:      domain.RuleRef{Rule: domain.RuleID(row.Alert.RuleID), Word: domain.RuleID(row.Alert.WordID.Int64)},
		RuleKind:  domain.RuleKind(row.RuleKind),
		RuleValue: row.RuleValue,
		WordValue: row.WordValue,
		Attempts:  int(row.Alert.Attempts),
	}, nil
}

// NextAlert returns the alert to send now, if there is one. An alert that was muted
// while it waited is dropped.
func (db *DB) NextAlert(ctx context.Context, at time.Time) (next domain.Alert, ok bool, err error) {
	err = inTx(ctx, db.sql, func(tx *sql.Tx) error {
		q := queries.New(tx)
		for {
			id, err := q.DueAlert(ctx, at.Unix())
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			alert, err := getAlert(ctx, q, id)
			if err != nil {
				return err
			}
			muted, err := isMuted(ctx, q, alert.Event, alert.Source, alert.Site, alert.Rule, at)
			if err != nil {
				return err
			}
			if !muted {
				next, ok = alert, true
				return nil
			}
			if err := q.DeleteAlert(ctx, id); err != nil {
				return err
			}
		}
	})
	if err != nil {
		return domain.Alert{}, false, fmt.Errorf("find next alert: %w", err)
	}
	return next, ok, nil
}

// MarkAlertSent records that Telegram accepted the alert as the given message.
func (db *DB) MarkAlertSent(ctx context.Context, id domain.AlertID, messageID int, at time.Time) error {
	err := queries.New(db.sql).MarkAlertSent(ctx, queries.MarkAlertSentParams{
		SentAt:    unixTime(at),
		MessageID: optionalID(messageID),
		ID:        int64(id),
	})
	if err != nil {
		return fmt.Errorf("mark alert %d sent: %w", id, err)
	}
	return nil
}

// PostponeAlert records a failed attempt to send the alert.
func (db *DB) PostponeAlert(ctx context.Context, id domain.AlertID, until time.Time) error {
	if err := queries.New(db.sql).PostponeAlert(ctx, queries.PostponeAlertParams{RetryAt: until.Unix(), ID: int64(id)}); err != nil {
		return fmt.Errorf("postpone alert %d: %w", id, err)
	}
	return nil
}

// SaveMute stores a mute in place of an earlier one of the same target.
func (db *DB) SaveMute(ctx context.Context, mute domain.Mute, at time.Time) error {
	target, err := toMuteTarget(mute.Target)
	if err != nil {
		return err
	}
	err = inTx(ctx, db.sql, func(tx *sql.Tx) error {
		q := queries.New(tx)
		if err := q.DeleteMute(ctx, target); err != nil {
			return err
		}
		return q.AddMute(ctx, queries.AddMuteParams{
			EventID:   target.EventID,
			SourceID:  target.SourceID,
			Site:      target.Site,
			RuleID:    target.RuleID,
			WordID:    target.WordID,
			Scope:     string(mute.Scope),
			EndsAt:    unixTime(mute.EndsAt),
			CreatedAt: at.Unix(),
		})
	})
	if err != nil {
		return fmt.Errorf("save mute: %w", err)
	}
	return nil
}

func toMuteTarget(target domain.MuteTarget) (queries.DeleteMuteParams, error) {
	switch target := target.(type) {
	case domain.EventID:
		return queries.DeleteMuteParams{EventID: optionalID(target)}, nil
	case domain.SourceID:
		return queries.DeleteMuteParams{SourceID: optionalID(target)}, nil
	case domain.Site:
		return queries.DeleteMuteParams{Site: sql.NullString{String: string(target), Valid: true}}, nil
	case domain.RuleRef:
		return queries.DeleteMuteParams{RuleID: optionalID(target.Rule), WordID: optionalID(target.Word)}, nil
	default:
		return queries.DeleteMuteParams{}, fmt.Errorf("unknown mute target %T", target)
	}
}

// DeleteExpiredMutes deletes the mutes that have ended and returns how many there were.
func (db *DB) DeleteExpiredMutes(ctx context.Context, at time.Time) (int, error) {
	deleted, err := queries.New(db.sql).DeleteExpiredMutes(ctx, unixTime(at))
	if err != nil {
		return 0, fmt.Errorf("delete expired mutes: %w", err)
	}
	return int(deleted), nil
}

// optionalID stores a zero id as NULL.
func optionalID[ID ~int | ~int64](id ID) sql.NullInt64 {
	return sql.NullInt64{Int64: int64(id), Valid: id != 0}
}
