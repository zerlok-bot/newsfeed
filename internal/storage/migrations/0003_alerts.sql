-- What makes news critical. A title kind is enough by itself; a tool and a word
-- count together.
CREATE TABLE rule (
    id         INTEGER PRIMARY KEY,
    kind       TEXT NOT NULL CHECK (kind IN ('title_prefix', 'title_regex', 'tool', 'word')),
    value      TEXT NOT NULL CHECK (trim(value) <> ''),
    -- 1 if a match never alerts by itself but is left to Claude.
    always_ask INTEGER NOT NULL DEFAULT 0 CHECK (always_ask IN (0, 1)),
    UNIQUE (kind, value)
) STRICT;

INSERT INTO rule (kind, value) VALUES
    ('tool', 'ansible'),
    ('word', 'breach'),
    ('word', 'compromise'),
    ('word', 'compromised'),
    ('word', 'CVE'),
    ('word', 'vulnerability'),
    ('word', 'exploit'),
    ('word', 'malicious'),
    ('word', 'supply chain');

-- An alert is stored with the post that caused it and sent afterwards: sent_at is
-- NULL until Telegram has accepted the message.
CREATE TABLE alert (
    id         INTEGER PRIMARY KEY,
    event_id   INTEGER NOT NULL REFERENCES event (id) ON DELETE CASCADE,
    article_id INTEGER NOT NULL REFERENCES article (id) ON DELETE CASCADE,
    source_id  INTEGER NOT NULL REFERENCES source (id) ON DELETE CASCADE,
    rule_id    INTEGER NOT NULL REFERENCES rule (id) ON DELETE CASCADE,
    -- The word that matched together with the tool in rule_id.
    word_id    INTEGER REFERENCES rule (id) ON DELETE CASCADE,
    -- The title that matched. The article may have got another one from its first post.
    title      TEXT NOT NULL,
    attempts   INTEGER NOT NULL DEFAULT 0, -- failed ones
    retry_at   INTEGER NOT NULL,           -- not sent before this time
    sent_at    INTEGER,
    message_id INTEGER
) STRICT;

CREATE INDEX alert_event_id_sent_at ON alert (event_id, sent_at);
CREATE INDEX alert_unsent ON alert (retry_at) WHERE sent_at IS NULL;

-- A mute covers exactly one event, source, site or rule. Together with word_id,
-- rule_id means only that tool with that word.
CREATE TABLE mute (
    id         INTEGER PRIMARY KEY,
    event_id   INTEGER REFERENCES event (id) ON DELETE CASCADE,
    source_id  INTEGER REFERENCES source (id) ON DELETE CASCADE,
    site       TEXT,
    rule_id    INTEGER REFERENCES rule (id) ON DELETE CASCADE,
    word_id    INTEGER REFERENCES rule (id) ON DELETE CASCADE,
    scope      TEXT NOT NULL CHECK (scope IN ('alerts', 'alerts_and_digest')),
    ends_at    INTEGER, -- NULL means forever
    created_at INTEGER NOT NULL,
    CHECK ((event_id IS NOT NULL) + (source_id IS NOT NULL) + (site IS NOT NULL) + (rule_id IS NOT NULL) = 1),
    CHECK (word_id IS NULL OR rule_id IS NOT NULL)
) STRICT;

CREATE INDEX mute_event_id ON mute (event_id);

-- Events that may be critical, for the digest to list.
CREATE TABLE possibly_critical (
    event_id   INTEGER PRIMARY KEY REFERENCES event (id) ON DELETE CASCADE,
    rule_id    INTEGER NOT NULL REFERENCES rule (id) ON DELETE CASCADE,
    word_id    INTEGER REFERENCES rule (id) ON DELETE CASCADE,
    matched_at INTEGER NOT NULL
) STRICT;

-- The first fetch of a source brings its old entries too, so it must be told from
-- the later ones. NULL until a fetch has succeeded.
ALTER TABLE source ADD COLUMN first_read_at INTEGER;

UPDATE source SET first_read_at = last_fetched_at
WHERE last_fetched_at IS NOT NULL
    AND (error_count = 0 OR EXISTS (SELECT 1 FROM post WHERE post.source_id = source.id));

-- Entries without a date that their source still lists. They outlive their posts:
-- otherwise an old link on a watched page would look new once its event is deleted.
CREATE TABLE undated_entry (
    source_id      INTEGER NOT NULL REFERENCES source (id) ON DELETE CASCADE,
    guid           TEXT NOT NULL,
    last_listed_at INTEGER NOT NULL,
    PRIMARY KEY (source_id, guid)
) STRICT, WITHOUT ROWID;

INSERT INTO undated_entry (source_id, guid, last_listed_at)
SELECT source_id, guid, fetched_at FROM post WHERE published_at IS NULL;
