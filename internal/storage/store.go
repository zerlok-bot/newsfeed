package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/zerlok/newsfeed/internal/domain"
)

// AddSource stores a new source and returns its id. Only the kind, URL, interval
// and selectors are taken from src: the rest is fetch state.
func (db *DB) AddSource(ctx context.Context, src domain.Source) (domain.SourceID, error) {
	result, err := db.sql.ExecContext(ctx, `
		INSERT INTO source (kind, url, title_selector, link_selector, interval_sec)
		VALUES (?, ?, ?, ?, ?)`,
		string(src.Kind), src.URL, src.Selectors.Title, src.Selectors.Link,
		int64(src.PollInterval()/time.Second))
	if err != nil {
		return 0, fmt.Errorf("add source %s: %w", src.URL, err)
	}
	id, err := result.LastInsertId()
	return domain.SourceID(id), err
}

// Sources returns every source, oldest first.
func (db *DB) Sources(ctx context.Context) ([]domain.Source, error) {
	rows, err := db.sql.QueryContext(ctx, `
		SELECT id, kind, url, title_selector, link_selector, interval_sec,
		       etag, last_modified, last_fetched_at, error_count
		FROM source ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list sources: %w", err)
	}
	defer rows.Close()

	var sources []domain.Source
	for rows.Next() {
		var (
			src         domain.Source
			kind        string
			intervalSec int64
			fetchedAt   sql.NullInt64
		)
		if err := rows.Scan(&src.ID, &kind, &src.URL, &src.Selectors.Title, &src.Selectors.Link,
			&intervalSec, &src.Validators.ETag, &src.Validators.LastModified, &fetchedAt,
			&src.ErrorCount); err != nil {
			return nil, fmt.Errorf("list sources: %w", err)
		}
		if src.Kind, err = domain.ParseSourceKind(kind); err != nil {
			return nil, fmt.Errorf("source %d: %w", src.ID, err)
		}
		src.Interval = time.Duration(intervalSec) * time.Second
		if fetchedAt.Valid {
			src.LastFetchedAt = time.Unix(fetchedAt.Int64, 0).UTC()
		}
		sources = append(sources, src)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list sources: %w", err)
	}
	return sources, nil
}

// BlockSite adds a site to the site block. Blocking it twice is fine.
func (db *DB) BlockSite(ctx context.Context, site domain.Site) error {
	_, err := db.sql.ExecContext(ctx,
		`INSERT INTO site_block (host) VALUES (?) ON CONFLICT DO NOTHING`, string(site))
	if err != nil {
		return fmt.Errorf("block %s: %w", site, err)
	}
	return nil
}

// BlockedSites returns the site block.
func (db *DB) BlockedSites(ctx context.Context) (map[domain.Site]struct{}, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT host FROM site_block`)
	if err != nil {
		return nil, fmt.Errorf("list blocked sites: %w", err)
	}
	defer rows.Close()

	blocked := map[domain.Site]struct{}{}
	for rows.Next() {
		var host string
		if err := rows.Scan(&host); err != nil {
			return nil, fmt.Errorf("list blocked sites: %w", err)
		}
		blocked[domain.Site(host)] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list blocked sites: %w", err)
	}
	return blocked, nil
}

// SavePosts stores the posts not seen before together with the outcome of the
// fetch, and returns how many were new. All of it is one transaction: validators
// saved without their entries would make the server hide those entries for good.
func (db *DB) SavePosts(ctx context.Context, id domain.SourceID, posts []domain.Post, validators domain.Validators, at time.Time) (int, error) {
	added := 0
	err := inTx(ctx, db.sql, func(tx *sql.Tx) error {
		for _, post := range posts {
			isNew, err := savePost(ctx, tx, id, post, at)
			if err != nil {
				return fmt.Errorf("post %s: %w", post.Entry.GUID, err)
			}
			if isNew {
				added++
			}
		}
		_, err := tx.ExecContext(ctx, `
			UPDATE source SET etag = ?, last_modified = ?, last_fetched_at = ?, error_count = 0
			WHERE id = ?`,
			validators.ETag, validators.LastModified, at.Unix(), int64(id))
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("save posts of source %d: %w", id, err)
	}
	return added, nil
}

func savePost(ctx context.Context, tx *sql.Tx, id domain.SourceID, post domain.Post, at time.Time) (bool, error) {
	entry := post.Entry
	var seen int
	err := tx.QueryRowContext(ctx,
		`SELECT 1 FROM post WHERE source_id = ? AND guid = ?`, int64(id), entry.GUID).Scan(&seen)
	if err == nil {
		return false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO article (url_norm, url, site, title, summary, first_seen_at)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (url_norm) DO NOTHING`,
		post.Article.String(), entry.URL, string(post.Article.Site()),
		entry.Title, entry.Summary, at.Unix()); err != nil {
		return false, err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO post (source_id, guid, article_id, published_at, image_url, fetched_at)
		VALUES (?, ?, (SELECT id FROM article WHERE url_norm = ?), ?, ?, ?)`,
		int64(id), entry.GUID, post.Article.String(),
		sql.NullInt64{Int64: entry.PublishedAt.Unix(), Valid: !entry.PublishedAt.IsZero()},
		sql.NullString{String: entry.ImageURL, Valid: entry.ImageURL != ""},
		at.Unix())
	return err == nil, err
}

// MarkUnchanged records a fetch that brought nothing new.
func (db *DB) MarkUnchanged(ctx context.Context, id domain.SourceID, at time.Time) error {
	return db.mark(ctx, `UPDATE source SET last_fetched_at = ?, error_count = 0 WHERE id = ?`, id, at)
}

// MarkFailed records a failed fetch.
func (db *DB) MarkFailed(ctx context.Context, id domain.SourceID, at time.Time) error {
	return db.mark(ctx, `UPDATE source SET last_fetched_at = ?, error_count = error_count + 1 WHERE id = ?`, id, at)
}

func (db *DB) mark(ctx context.Context, update string, id domain.SourceID, at time.Time) error {
	if _, err := db.sql.ExecContext(ctx, update, at.Unix(), int64(id)); err != nil {
		return fmt.Errorf("mark source %d: %w", id, err)
	}
	return nil
}
