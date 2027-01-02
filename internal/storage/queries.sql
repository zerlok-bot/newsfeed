-- name: AddSource :execlastid
INSERT INTO source (kind, url, title_selector, link_selector, interval_sec)
VALUES (?, ?, ?, ?, ?);

-- name: Sources :many
SELECT * FROM source ORDER BY id;

-- name: SaveFetch :exec
UPDATE source SET etag = ?, last_modified = ?, last_fetched_at = ?, error_count = 0
WHERE id = ?;

-- name: MarkUnchanged :exec
UPDATE source SET last_fetched_at = ?, error_count = 0 WHERE id = ?;

-- name: MarkFailed :exec
UPDATE source SET last_fetched_at = ?, error_count = error_count + 1 WHERE id = ?;

-- name: BlockSite :exec
INSERT INTO site_block (host) VALUES (?) ON CONFLICT DO NOTHING;

-- name: BlockedSites :many
SELECT host FROM site_block;

-- name: PostExists :one
SELECT EXISTS (SELECT 1 FROM post WHERE source_id = ? AND guid = ?);

-- name: AddArticle :exec
INSERT INTO article (url_norm, url, site, title, summary, first_seen_at)
VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (url_norm) DO NOTHING;

-- name: ArticleByURL :one
SELECT * FROM article WHERE url_norm = ?;

-- name: SetArticleEvent :exec
UPDATE article SET event_id = ? WHERE id = ?;

-- name: AddPost :exec
INSERT INTO post (source_id, guid, article_id, published_at, image_url, fetched_at)
VALUES (?, ?, ?, ?, ?, ?);

-- name: AddEvent :execlastid
INSERT INTO event (title, title_norm, first_seen_at, last_seen_at) VALUES (?, ?, ?, ?);

-- name: MarkEventSeen :exec
UPDATE event SET last_seen_at = ? WHERE id = ?;

-- name: ArticlesOfRecentEvents :many
SELECT event.id AS event_id, article.title, article.summary, article.site
FROM event JOIN article ON article.event_id = event.id
WHERE event.last_seen_at >= sqlc.arg(since)
ORDER BY event.last_seen_at DESC, article.id DESC;

-- name: DeleteEvents :execrows
DELETE FROM event WHERE last_seen_at < sqlc.arg(before);

-- name: DeleteArticlesWithoutEvent :exec
DELETE FROM article
WHERE event_id IS NULL AND first_seen_at < sqlc.arg(before) AND NOT EXISTS (
    SELECT 1 FROM post WHERE post.article_id = article.id AND post.fetched_at >= sqlc.arg(before)
);
