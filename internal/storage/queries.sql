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

-- name: AddPost :exec
INSERT INTO post (source_id, guid, article_id, published_at, image_url, fetched_at)
VALUES (?, ?, (SELECT id FROM article WHERE url_norm = ?), ?, ?, ?);
