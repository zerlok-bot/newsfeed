-- name: AddSource :execlastid
INSERT INTO source (kind, url, title_selector, link_selector, interval_sec)
VALUES (?, ?, ?, ?, ?);

-- name: Sources :many
SELECT * FROM source ORDER BY id;

-- name: SaveFetch :exec
UPDATE source SET etag = sqlc.arg(etag), last_modified = sqlc.arg(last_modified),
    last_fetched_at = sqlc.arg(at), first_read_at = coalesce(first_read_at, sqlc.arg(at)), error_count = 0
WHERE id = sqlc.arg(id);

-- name: SourceWasRead :one
SELECT EXISTS (SELECT 1 FROM source WHERE id = ? AND first_read_at IS NOT NULL);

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

-- name: UndatedEntryExists :one
SELECT EXISTS (SELECT 1 FROM undated_entry WHERE source_id = ? AND guid = ?);

-- name: MarkUndatedEntryListed :exec
INSERT INTO undated_entry (source_id, guid, last_listed_at) VALUES (?, ?, ?)
ON CONFLICT (source_id, guid) DO UPDATE SET last_listed_at = excluded.last_listed_at;

-- name: DeleteUndatedEntries :exec
DELETE FROM undated_entry WHERE source_id = ? AND last_listed_at < sqlc.arg(before);

-- name: Rules :many
SELECT * FROM rule ORDER BY id;

-- name: AddPossiblyCritical :exec
INSERT INTO possibly_critical (event_id, rule_id, word_id, matched_at) VALUES (?, ?, ?, ?)
ON CONFLICT DO NOTHING;

-- name: EventAlerted :one
SELECT EXISTS (
    SELECT 1 FROM alert WHERE event_id = ? AND (sent_at IS NULL OR sent_at > sqlc.arg(since))
);

-- name: AddAlert :exec
INSERT INTO alert (event_id, article_id, source_id, rule_id, word_id, title, retry_at)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: Alert :one
SELECT sqlc.embed(alert), article.url, article.site, source.url AS source_url,
    rule.kind AS rule_kind, rule.value AS rule_value, coalesce(word.value, '') AS word_value
FROM alert
JOIN article ON article.id = alert.article_id
JOIN source ON source.id = alert.source_id
JOIN rule ON rule.id = alert.rule_id
LEFT JOIN rule AS word ON word.id = alert.word_id
WHERE alert.id = ?;

-- name: DueAlert :one
SELECT id FROM alert WHERE sent_at IS NULL AND retry_at <= sqlc.arg(at)
ORDER BY retry_at, id LIMIT 1;

-- name: MarkAlertSent :exec
UPDATE alert SET sent_at = ?, message_id = ? WHERE id = ?;

-- name: PostponeAlert :exec
UPDATE alert SET attempts = attempts + 1, retry_at = ? WHERE id = ?;

-- name: DeleteAlert :exec
DELETE FROM alert WHERE id = ?;

-- name: Muted :one
SELECT EXISTS (
    SELECT 1 FROM mute
    WHERE (ends_at IS NULL OR ends_at > sqlc.arg(at)) AND (
        event_id = sqlc.arg(event_id) OR source_id = sqlc.arg(source_id) OR site = sqlc.arg(site)
        OR (rule_id = sqlc.arg(rule_id) AND word_id IS sqlc.narg(word_id))
    )
);

-- name: DeleteMute :exec
DELETE FROM mute
WHERE event_id IS sqlc.narg(event_id) AND source_id IS sqlc.narg(source_id)
    AND site IS sqlc.narg(site) AND rule_id IS sqlc.narg(rule_id) AND word_id IS sqlc.narg(word_id);

-- name: AddMute :exec
INSERT INTO mute (event_id, source_id, site, rule_id, word_id, scope, ends_at, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: DeleteExpiredMutes :execrows
DELETE FROM mute WHERE ends_at <= sqlc.arg(at);
