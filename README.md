# newsfeed

A personal news service for one reader. It polls news sources, stores each new entry once in a
SQLite file, groups the articles about the same news into one event, and alerts on Telegram about the
critical ones. It only makes outgoing connections.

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
export NEWSFEED_TELEGRAM_TOKEN=... NEWSFEED_TELEGRAM_CHAT_ID=...
./newsfeed -db newsfeed.db
```

| Environment variable | Meaning |
|---|---|
| `NEWSFEED_TELEGRAM_TOKEN` | the bot's token from [@BotFather](https://t.me/BotFather) |
| `NEWSFEED_TELEGRAM_CHAT_ID` | the id of your private chat with the bot, which is your own user id |

Both are required, because without them every alert would be lost unnoticed. Keep them in a file that
only the service can read, such as `/etc/newsfeed/env`. The service never logs them. Write to the bot
once before the first start: a bot can't begin a chat.

| Flag | Default | Meaning |
|---|---|---|
| `-db` | `newsfeed.db` | path to the database |
| `-cleanup-at` | `04:00` | time of the daily clean-up, as 24-hour `HH:MM` |
| `-cleanup-zone` | `Europe/Belgrade` | [IANA time zone](https://en.wikipedia.org/wiki/List_of_tz_database_time_zones) of `-cleanup-at` |

A missing or invalid value stops the service at startup with exit code 2.

SIGINT (Ctrl+C) or SIGTERM stops the service with exit code 0. It starts no new work, and a write in
progress finishes or is rolled back. The fetcher, the clean-up, the alerts and the Telegram bot are its
workers: if one fails, the others are stopped the same way and the exit code is 1. A worker that is still running 5 seconds after
the stop is abandoned, also with exit code 1. A second signal ends the service at once.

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

## Events

Every post belongs to an article, and every article to an event. A new post is filed by the first
rule that applies:

1. Its link, normalized, is a stored article: it joins that article's event, however old.
2. The article's title is at least 90% similar to one in an event last seen in the past 72 hours.
3. Its details match those of an article in such an event: each title's words appear in the other
   article's title or text.
4. Otherwise it starts a new event.

Nothing here depends on what the news is about. In rule 3 a word counts more the rarer it is among
the events of the past 72 hours, so a version, a name, a city or a date matters more than
"announces".

A wrong merge is worse than a missed one, so both rules are strict:

- The end of a title, as in "- The Verge", is ignored only when it names the article's own site.
- Rule 2 never joins titles that are shorter than three words, whose numbers differ, that each have
  a word the other lacks, or of which one is much longer.
- Rule 3 needs one title's details all mentioned in the other article, and at least 90% of the other
  title's details, by weight, mentioned in the first. A number must always be mentioned, and a
  number that replaces another one keeps the articles apart. The titles must also share rare words,
  which a window of only a few events can't have, and the articles must come from different sites.

Reports of the same news in quite different words stay separate events.

Once a day, at the time set by `-cleanup-at` and `-cleanup-zone`, the service deletes the events that
got no new post for 30 days, with their articles and posts, and shrinks the file. It also deletes the
mutes that have ended. A clean-up is skipped when the service isn't running at that time; the next one
catches up.

Entries without a date, such as the links of a `page` source, are remembered for as long as the source
lists them. So an old link isn't stored as news again after its event was deleted.

## Alerts

A post can alert when a rule applies to it. Rules are rows of the `rule` table, matched without regard
to case, and a change applies from the next fetch:

| Kind | Applies when |
|---|---|
| `title_prefix` | the title starts with the value |
| `title_regex` | the value, a [Go regular expression](https://pkg.go.dev/regexp/syntax), matches in the title |
| `tool` and `word` | a technology or topic you follow and a word that makes news about it critical are both there, as whole words |

The database starts with the tool `ansible` and words such as `compromise`, `CVE` and `supply chain`.
Only whole words match, so add other forms, such as `vulnerabilities`, as rules of their own.

```sh
sqlite3 newsfeed.db <<'SQL'
INSERT INTO rule (kind, value) VALUES ('tool', 'postgresql'), ('word', 'vulnerabilities');
INSERT INTO rule (kind, value, always_ask) VALUES ('title_prefix', 'Rumour:', 1);
SQL
```

Run `PRAGMA foreign_keys = ON;` before deleting a rule, so that its mutes go with it. An invalid rule
stops the service at startup with exit code 1; one added later is logged at each fetch and ignored.

- A **strong** match is a title rule, or a tool and a word that are both in the title. It alerts at once.
- A **borderline** match has the tool, the word or both only in the summary, or its rule has
  `always_ask` set. It doesn't alert; its event goes to the `possibly_critical` table.

An event alerts at most once in 24 hours. The first successful fetch of a source never alerts, because
it brings old entries too; its strong matches go to `possibly_critical`.

An alert is stored together with its post and sent by a worker of its own. If Telegram is unreachable or
limits the rate, the alert is tried again until it is sent, at most 5 minutes apart. It can arrive twice
if Telegram accepted it but the answer got lost, or if the service was killed in that moment.

**Mute** below an alert offers what to mute (the event, the source, the article's site or the rule),
where (alerts only, or alerts and digest) and for how long. Choosing how long completes it. The rule of
a tool and a word is that pair: other words still alert about the tool. A new mute of the same thing
replaces the earlier one. A month is 30 days.

## Layout

| Package | Holds |
|---|---|
| `cmd/newsfeed` | flags, wiring, and running the workers; declares the `worker` interface they implement |
| `internal/domain` | sources, entries, URL normalization, matching of articles to events and of posts to rules; depends on no other package here |
| `internal/fetching` | when to poll and what to keep; declares the `Reader` and `Store` it needs |
| `internal/cleaning` | the daily clean-up; declares the `Store` it needs |
| `internal/alerting` | sending the stored alerts, with retries; declares the `Store` and `Sender` it needs |
| `internal/telegram` | the bot: the `Sender`, the buttons and the mute flow; declares the `Store` it needs |
| `internal/telegram/telegramtest` | a fake Telegram for the tests |
| `internal/sources` | a `Reader` for each source kind |
| `internal/storage` | all the `Store`s in SQLite, with the migrations |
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
