-- Times are Unix seconds, UTC.

CREATE TABLE source (
    id              INTEGER PRIMARY KEY,
    kind            TEXT NOT NULL CHECK (kind IN ('feed', 'hn', 'telegram', 'page')),
    url             TEXT NOT NULL UNIQUE,
    title_selector  TEXT NOT NULL DEFAULT '',
    link_selector   TEXT NOT NULL DEFAULT '',
    interval_sec    INTEGER NOT NULL DEFAULT 900 CHECK (interval_sec > 0),
    etag            TEXT NOT NULL DEFAULT '',
    last_modified   TEXT NOT NULL DEFAULT '',
    last_fetched_at INTEGER,
    error_count     INTEGER NOT NULL DEFAULT 0,
    CHECK (kind <> 'page' OR (title_selector <> '' AND link_selector <> ''))
) STRICT;

CREATE TABLE event (
    id            INTEGER PRIMARY KEY,
    title_norm    TEXT NOT NULL,
    first_seen_at INTEGER NOT NULL,
    last_seen_at  INTEGER NOT NULL
) STRICT;

CREATE INDEX event_last_seen_at ON event (last_seen_at);

CREATE TABLE article (
    id            INTEGER PRIMARY KEY,
    event_id      INTEGER REFERENCES event (id) ON DELETE CASCADE,
    url_norm      TEXT NOT NULL,
    -- The link as first seen: url_norm identifies the article, but a site may
    -- not answer without the www. it drops.
    url           TEXT NOT NULL,
    site          TEXT NOT NULL,
    title         TEXT NOT NULL,
    summary       TEXT NOT NULL,
    first_seen_at INTEGER NOT NULL
) STRICT;

CREATE UNIQUE INDEX article_url_norm ON article (url_norm);
CREATE INDEX article_event_id ON article (event_id);

CREATE TABLE post (
    id           INTEGER PRIMARY KEY,
    source_id    INTEGER NOT NULL REFERENCES source (id) ON DELETE CASCADE,
    guid         TEXT NOT NULL,
    article_id   INTEGER NOT NULL REFERENCES article (id) ON DELETE CASCADE,
    published_at INTEGER,
    image_url    TEXT,
    fetched_at   INTEGER NOT NULL
) STRICT;

CREATE UNIQUE INDEX post_source_id_guid ON post (source_id, guid);
CREATE INDEX post_article_id ON post (article_id);

-- host is a normalized host: lowercase, without www., m. or amp.
CREATE TABLE site_block (
    host TEXT PRIMARY KEY
) STRICT, WITHOUT ROWID;

CREATE TABLE setting (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
) STRICT, WITHOUT ROWID;
