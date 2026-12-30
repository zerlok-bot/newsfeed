# newsfeed

A personal news service for one reader. It polls news sources and stores each new entry once in a
SQLite file. It only makes outgoing connections.

## Build and test

It needs Go 1.26 or newer and no C compiler.

```sh
CGO_ENABLED=0 go build ./cmd/newsfeed
go vet ./...
go test ./...         # everything, offline
go test -short ./...  # without the tests that use a database file or a local server
golangci-lint run     # needs golangci-lint v2
```

GitHub Actions runs vet, the tests and the linter on pull requests and on pushes to `main`.

## Run

```sh
./newsfeed -db newsfeed.db
```

The database is created on the first start and migrated on later ones. Sources are rows of the
`source` table, and the running service picks up a new one within a minute:

```sh
sqlite3 newsfeed.db <<'SQL'
INSERT INTO source (kind, url) VALUES
  ('feed', 'https://go.dev/blog/feed.atom'),
  ('hn', 'https://hnrss.org/frontpage'),
  ('telegram', 'https://t.me/s/telegram');
INSERT INTO source (kind, url, title_selector, link_selector, interval_sec) VALUES
  ('page', 'https://example.com/releases', 'article h2', 'article a.more', 3600);
INSERT INTO site_block (host) VALUES ('example.org');
SQL
```

| Kind | URL | Article |
|---|---|---|
| `feed` | an RSS or Atom feed | the entry's link |
| `hn` | a feed of [hnrss.org](https://hnrss.org) | the linked page; an Ask HN post is its own article |
| `telegram` | `https://t.me/s/<name>` of a channel with a public preview | the previewed page, or the post itself |
| `page` | any page; the n-th match of `title_selector` belongs to the n-th match of `link_selector` | the link |

A source is polled every `interval_sec` (15 minutes by default, and never faster for Telegram).

`site_block.host` is matched exactly against an article's host without its `www.`, `m.` or `amp.`
prefix, so write it in lowercase and without the prefix.

## Layout

| Package | Holds |
|---|---|
| `cmd/newsfeed` | flags and wiring |
| `internal/domain` | sources, entries, URL normalization; depends on no other package here |
| `internal/fetching` | when to poll and what to keep; declares the `Reader` and `Store` it needs |
| `internal/sources` | a `Reader` for each source kind |
| `internal/storage` | the `Store` in SQLite, with its migrations |
| `internal/storage/queries` | Go code that [sqlc](https://sqlc.dev) generates from `internal/storage/queries.sql`; not edited by hand |
| `internal/integration` | tests of all of them together |

To change the schema, add the next numbered file to `internal/storage/migrations`. Applied files
must not change.

sqlc reads the migrations as its schema. After changing them or `internal/storage/queries.sql`,
regenerate the code and commit it:

```sh
go generate ./internal/storage
```

The first run downloads and builds sqlc, so it needs the network and takes a few minutes.

When Telegram changes its markup, save the new `t.me/s/<name>` page over a fixture in
`internal/sources/testdata` and fix the scraper against it.
