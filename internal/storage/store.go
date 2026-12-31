package storage

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/zerlok/newsfeed/internal/domain"
	"github.com/zerlok/newsfeed/internal/storage/queries"
)

// AddSource stores a new source and returns its id. Only the kind, URL, interval
// and selectors are taken from src: the rest is fetch state.
func (db *DB) AddSource(ctx context.Context, src domain.Source) (domain.SourceID, error) {
	id, err := queries.New(db.sql).AddSource(ctx, queries.AddSourceParams{
		Kind:          string(src.Kind),
		URL:           src.URL,
		TitleSelector: src.Selectors.Title,
		LinkSelector:  src.Selectors.Link,
		IntervalSec:   int64(src.PollInterval() / time.Second),
	})
	if err != nil {
		return 0, fmt.Errorf("add source %s: %w", src.URL, err)
	}
	return domain.SourceID(id), nil
}

// Sources returns every source, oldest first.
func (db *DB) Sources(ctx context.Context) ([]domain.Source, error) {
	rows, err := queries.New(db.sql).Sources(ctx)
	if err != nil {
		return nil, fmt.Errorf("list sources: %w", err)
	}
	var sources []domain.Source
	for _, row := range rows {
		src, err := toSource(row)
		if err != nil {
			return nil, fmt.Errorf("source %d: %w", row.ID, err)
		}
		sources = append(sources, src)
	}
	return sources, nil
}

func toSource(row queries.Source) (domain.Source, error) {
	kind, err := domain.ParseSourceKind(row.Kind)
	if err != nil {
		return domain.Source{}, err
	}
	src := domain.Source{
		ID:         domain.SourceID(row.ID),
		Kind:       kind,
		URL:        row.URL,
		Selectors:  domain.PageSelectors{Title: row.TitleSelector, Link: row.LinkSelector},
		Interval:   time.Duration(row.IntervalSec) * time.Second,
		Validators: domain.Validators{ETag: row.Etag, LastModified: row.LastModified},
		ErrorCount: int(row.ErrorCount),
	}
	if row.LastFetchedAt.Valid {
		src.LastFetchedAt = time.Unix(row.LastFetchedAt.Int64, 0).UTC()
	}
	return src, nil
}

// BlockSite adds a site to the site block. Blocking it twice is fine.
func (db *DB) BlockSite(ctx context.Context, site domain.Site) error {
	if err := queries.New(db.sql).BlockSite(ctx, string(site)); err != nil {
		return fmt.Errorf("block %s: %w", site, err)
	}
	return nil
}

// BlockedSites returns the site block.
func (db *DB) BlockedSites(ctx context.Context) (map[domain.Site]struct{}, error) {
	hosts, err := queries.New(db.sql).BlockedSites(ctx)
	if err != nil {
		return nil, fmt.Errorf("list blocked sites: %w", err)
	}
	blocked := make(map[domain.Site]struct{}, len(hosts))
	for _, host := range hosts {
		blocked[domain.Site(host)] = struct{}{}
	}
	return blocked, nil
}

// SavePosts stores the posts not seen before together with the outcome of the
// fetch, and returns how many were new. All of it is one transaction: validators
// saved without their entries would make the server hide those entries for good.
func (db *DB) SavePosts(ctx context.Context, id domain.SourceID, posts []domain.Post, validators domain.Validators, at time.Time) (int, error) {
	added := 0
	err := inTx(ctx, db.sql, func(tx *sql.Tx) error {
		q := queries.New(tx)
		for _, post := range posts {
			isNew, err := savePost(ctx, q, id, post, at)
			if err != nil {
				return fmt.Errorf("post %s: %w", post.Entry.GUID, err)
			}
			if isNew {
				added++
			}
		}
		return q.SaveFetch(ctx, queries.SaveFetchParams{
			Etag:          validators.ETag,
			LastModified:  validators.LastModified,
			LastFetchedAt: unixTime(at),
			ID:            int64(id),
		})
	})
	if err != nil {
		return 0, fmt.Errorf("save posts of source %d: %w", id, err)
	}
	return added, nil
}

func savePost(ctx context.Context, q *queries.Queries, id domain.SourceID, post domain.Post, at time.Time) (bool, error) {
	entry := post.Entry
	seen, err := q.PostExists(ctx, queries.PostExistsParams{SourceID: int64(id), Guid: entry.GUID})
	if err != nil || seen {
		return false, err
	}
	if err := q.AddArticle(ctx, queries.AddArticleParams{
		URLNorm:     post.Article.String(),
		URL:         entry.URL,
		Site:        string(post.Article.Site()),
		Title:       entry.Title,
		Summary:     entry.Summary,
		FirstSeenAt: at.Unix(),
	}); err != nil {
		return false, err
	}
	article, err := q.ArticleByURL(ctx, post.Article.String())
	if err != nil {
		return false, err
	}
	if err := fileUnderEvent(ctx, q, article, at); err != nil {
		return false, fmt.Errorf("find event: %w", err)
	}
	err = q.AddPost(ctx, queries.AddPostParams{
		SourceID:    int64(id),
		Guid:        entry.GUID,
		ArticleID:   article.ID,
		PublishedAt: unixTime(entry.PublishedAt),
		ImageURL:    sql.NullString{String: entry.ImageURL, Valid: entry.ImageURL != ""},
		FetchedAt:   at.Unix(),
	})
	return err == nil, err
}

// fileUnderEvent marks the article's event as seen at the given time. An article
// without an event, new or stored before events existed, first gets one.
func fileUnderEvent(ctx context.Context, q *queries.Queries, article queries.Article, at time.Time) error {
	if article.EventID.Valid {
		return q.MarkEventSeen(ctx, queries.MarkEventSeenParams{LastSeenAt: at.Unix(), ID: article.EventID.Int64})
	}
	rows, err := q.ArticlesOfRecentEvents(ctx, at.Add(-domain.EventWindow).Unix())
	if err != nil {
		return err
	}
	known := make([]domain.EventStory, len(rows))
	for i, row := range rows {
		known[i] = domain.EventStory{
			Event: domain.EventID(row.EventID),
			Story: domain.NewStory(row.Title, row.Summary, domain.Site(row.Site)),
		}
	}
	story := domain.NewStory(article.Title, article.Summary, domain.Site(article.Site))
	event, found := domain.MatchEvent(story, known)
	if found {
		err = q.MarkEventSeen(ctx, queries.MarkEventSeenParams{LastSeenAt: at.Unix(), ID: int64(event)})
	} else {
		var id int64
		id, err = q.AddEvent(ctx, queries.AddEventParams{
			Title:       article.Title,
			TitleNorm:   story.Title(),
			FirstSeenAt: article.FirstSeenAt,
			LastSeenAt:  at.Unix(),
		})
		event = domain.EventID(id)
	}
	if err != nil {
		return err
	}
	return q.SetArticleEvent(ctx, queries.SetArticleEventParams{
		EventID: sql.NullInt64{Int64: int64(event), Valid: true},
		ID:      article.ID,
	})
}

// DeleteEvents deletes the events last seen before the given time with their
// articles and posts, gives the freed space back to the file system, and returns
// how many events it deleted. Articles stored before events existed go by the time
// of their last post.
func (db *DB) DeleteEvents(ctx context.Context, before time.Time) (int, error) {
	var deleted int64
	err := inTx(ctx, db.sql, func(tx *sql.Tx) error {
		q := queries.New(tx)
		var err error
		if deleted, err = q.DeleteEvents(ctx, before.Unix()); err != nil {
			return err
		}
		return q.DeleteArticlesWithoutEvent(ctx, before.Unix())
	})
	if err != nil {
		return 0, fmt.Errorf("delete old events: %w", err)
	}
	if _, err := db.sql.ExecContext(ctx, "PRAGMA incremental_vacuum"); err != nil {
		return int(deleted), fmt.Errorf("shrink database: %w", err)
	}
	return int(deleted), nil
}

// MarkUnchanged records a fetch that brought nothing new.
func (db *DB) MarkUnchanged(ctx context.Context, id domain.SourceID, at time.Time) error {
	err := queries.New(db.sql).MarkUnchanged(ctx, queries.MarkUnchangedParams{LastFetchedAt: unixTime(at), ID: int64(id)})
	return markError(id, err)
}

// MarkFailed records a failed fetch.
func (db *DB) MarkFailed(ctx context.Context, id domain.SourceID, at time.Time) error {
	err := queries.New(db.sql).MarkFailed(ctx, queries.MarkFailedParams{LastFetchedAt: unixTime(at), ID: int64(id)})
	return markError(id, err)
}

func markError(id domain.SourceID, err error) error {
	if err != nil {
		return fmt.Errorf("mark source %d: %w", id, err)
	}
	return nil
}

// unixTime stores the zero time as NULL.
func unixTime(t time.Time) sql.NullInt64 {
	return sql.NullInt64{Int64: t.Unix(), Valid: !t.IsZero()}
}
