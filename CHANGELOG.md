# Changelog

All notable changes to this project are documented in this file. The format is
based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this
project follows [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- `SHA256SUMS`, the SBOM and the container image now have signed build provenance attestations, as
  the archives already did, so `gh attestation verify` works on each of them. See
  [verifying an artifact](docs/releasing.md#verifying-an-artifact).

### Fixed

- A read whose pace was refused with a 422 could be stored anyway. It then broke its owner's reads
  page, held back indexing for everyone reading the same source, and couldn't be deleted. Nothing
  is stored now, and one that's already there shows as stuck and can be deleted.
  `andante_reads_broken_total` counts them.

### Security

- A pace rule could tie up a CPU for good, use up the server's memory or crash it, and anyone who
  could log in could send one. A rule is now at most 500 characters, with an `INTERVAL` of at most
  1000 and at most 1440 times of day, and one that never occurs is refused.
- Build with Go 1.27.5, for six vulnerabilities andante can reach in the standard library:
  GO-2026-7037, GO-2026-7038, GO-2026-7039, GO-2026-7049, GO-2026-7051 and GO-2026-7052.
- Update `golang.org/x/net` to 0.64.0, for CVE-2026-97044 in the image. andante doesn't call the
  vulnerable code.
- Changing your password and turning two-factor off are throttled like logging in, so a stolen
  session can't be used to guess the current password or the code.
- The code step of a login is held to the limit on guessing at one account from many addresses, as
  the password step already was.
- A request forwarded by a proxy that isn't in `--trusted-proxies` is logged (once an hour) and
  counted in `andante_untrusted_forwarded_requests_total`, with an example alert, because behind
  such a proxy one person's wrong logins throttle everyone.
- The crawler only connects to ports 80 and 443 unless `--crawl-ports` says otherwise (`any` for
  tests and LANs), and forgets idle hosts once it knows a thousand, so its memory doesn't grow
  without bound.
- The catalogue runs at most `--probes-at-once` (4) probes and discoveries at once, and answers 429
  past that.
- New settings `who_can_add_sources` (`users` or `admins`) and `source_limit` (20 a day) say who
  can add sources and how many someone who isn't an admin can add in a day, OPML imports included.
  With `admins`, the website hides adding a site from everyone else, and probes and discoveries
  are refused too. They're on the users page, in `andante settings set` and in `PATCH /settings`.
- One person can have three probes and discoveries running at once, over the API and the website
  together, as the website already allowed. Past that, the API answers 429.
- An API token can be made with an expiry: `expires_at` on `POST /api-tokens`, or `andante api-token
  add --days`. Tokens without one work until revoked, as before.
- When an admin requires two-factor, API tokens of people with a password who haven't set it up
  get 403 until they have, as their website sessions already did.
- An address that keeps presenting feed URLs, invites or API tokens that don't exist is held up
  with 429 before the database lookup, past `--token-miss-limit` (600 an hour). The deploying guide
  says what's left for the proxy to limit.
- The login throttle counts an IPv6 address as its /64, so a host can't get fresh tries by moving
  to another address in its own network.
- Feeds drop links, images and enclosures that aren't http or https, and are served with
  `X-Content-Type-Options: nosniff` and a `sandbox` Content-Security-Policy.

## [0.2.2] - 2026-11-23

### Added

- A user guide with screenshots, for people using an andante instance someone else runs.
  `make screenshots` retakes the screenshots.
- The feed page at `/f/{token}` advertises its Atom, RSS and JSON Feed URLs with
  `<link rel="alternate">`, so a feed reader given the page link finds them.

### Changed

- Discovery offers a crawl for any site that links its first page. A feed that doesn't include
  that first page counts as short: it ranks below the crawl and carries a warning.
- The website numbers entries from 1 in the read page's jump field, its history and an untitled
  entry's "Entry N", to match the source page. The API still takes `seq`, which starts at 0.

### Fixed

- Logins and setup over plain http on a name other than localhost. The website now sends
  `Referrer-Policy: same-origin`, so browsers send a real `Origin` on form posts.
- Pages keep a side margin at window widths between about 1024px and 1280px.

### Fixed

- The website's pages keep a margin either side at window widths up to about 1200px, where the
  header and content used to touch the edges of the window (#106).
- Discovery offers a crawl from the first page whenever a site links one. Before, a webcomic whose
  feed held its latest few pages was offered only that feed. A feed that doesn't reach the site's
  first page now ranks below the crawl, with a warning (#102).

## [0.2.1] - 2026-11-20

### Changed

- Dependency updates: goquery 1.14.0, chromedp/cdproto 0.160.3, pgx 5.13.0, oapi-codegen/runtime
  1.9.0, goose 3.30.1, golang.org/x/crypto 0.59.0 and golang.org/x/text 0.44.0, and a newer
  `golang` base image.

## [0.2.0] - 2026-11-18

### Added

- The website has a stylesheet (Pico CSS) and uses htmx where JavaScript is on. Every page still
  works without it.
- The Add page shows discovery's steps as they happen, and a source's page shows indexing as it
  happens. The Read page keeps itself up to date. All three follow a Server-Sent Events stream.
- Themes. An admin picks the site's with `theme` in `PATCH /settings`, on the Users page or with
  `andante settings set --theme`, and each user can pick their own on the Account page, with
  `PATCH /me` or with `andante whoami set --theme`. There are four built in: default, paper, slate
  and contrast.
- Copy buttons for feed links, on the Read page and the feed page, where the browser has a
  clipboard.
- Admins can read each service's recent logs at `/logs`, `GET /logs` and `andante logs`, filtered by
  level, source or read. `--log-history` sets how many records each service keeps.
- The crawl log, on a source's page, at `GET /sources/{id}/fetches` and
  `GET /sources/{id}/crawl-log`, and with `andante source crawl-log`. Beside the requests it says
  why a pass ran, what the strategy decided and when the source is checked again. When a crawl
  finds no next link it keeps that page's body, readable with
  `GET /sources/{id}/crawl-log/{entry}/page` and `andante source crawled-page`.
- Password rules are settings: `password_min_length`, `password_classes` and
  `password_non_letters`, on the Users page, with `PATCH /settings` or `andante settings set`.
- An admin can delete a source along with everyone's reads of it, with `with_reads` on
  `DELETE /sources/{id}`, `andante source rm --with-reads --yes`, or on the website after typing
  the source's slug.
- Crawling falls back to link labels ("Next", "First") and images with "comic" in their class or
  path, for sites with no metadata the extractor knows.
- `andante_discovery_stages_total`.

### Changed

- The default password rules are at least 8 characters with at least one that isn't a letter. They
  apply to passwords set from now on.
- The website's CSP allows scripts, and connections, from its own origin.
- A failed look at a site on the website says why, and what to try, where it can tell.
- The oldest Postgres supported is 15, and CI tests against it.

### Fixed

- The CLI in the image finds the server under a path. With `ANDANTE_BASE_URL` set, which it is in
  the server's container, `--url` defaults to the server's own listener under the base URL's path,
  rather than `http://127.0.0.1:8080`.
- The Nomad CLI alias in the install docs puts `-task` before `-job`, which `nomad alloc exec`
  needs.
- The example Nomad job passes `bootstrap_token` through to the server.
- A daily RRULE in a zone that puts its clocks forward at midnight, such as America/Havana,
  released twice on the day before the change and not at all on the day itself.

## [0.1.1] - 2026-11-12

### Added

- andante-server can run under a path, such as `https://example.com/feeds`, taken from
  `--base-url`. The website, the API, feeds, and the server's health checks and metrics all move
  under it. See [deploying](https://github.com/gerrowadat/andante/blob/main/docs/deploying.md#under-a-path).

## [0.1.0] - 2026-11-12

andante has accounts and a website, and is split into two services. There's no upgrade from v0.0.1:
start with new databases. [Installing](https://github.com/gerrowadat/andante/blob/main/docs/install.md) and [bootstrapping](https://github.com/gerrowadat/andante/blob/main/docs/bootstrap.md)
cover a new install.

### Added

- The website: browse and add sources, track one at a pace, manage reads and feed links, users and
  your account. It needs no JavaScript.
- Users. Sources are shared, and reads and tokens are private. `andante-server user add` and
  `user reset` manage them, and `GET /me` and `andante whoami` say who you are. `GET /users`,
  `PATCH /users/{id}` and `DELETE /users/{id}`, and `andante user list`, `user edit` and `user rm`,
  for admins.
- A bootstrap token for the first admin, at `/setup` on the website, `POST /bootstrap` and
  `andante bootstrap`. The server makes one and logs it while there's no admin, or takes
  `--bootstrap-token`.
- Password login, with sessions, single-use invite links, throttling and an audit log.
  `andante invite`, `andante session` and `andante audit`, and `andante-server user link` for the
  first password.
- Two-factor with TOTP and single-use recovery codes, for password logins. Admins can require it
  with `PATCH /settings` or `andante settings set`.
- Logging in with an OpenID provider (`--oidc-*`). People are matched on the provider's issuer and
  subject, never on email.
- Invites from users, when `who_can_invite` is `users`, up to `invite_limit` unused places each.
  Invite links for more than one person, where each picks their own name, with an expiry of up to 30
  days. `GET /invites`, `DELETE /invites/{id}`, `invited_by` on users, an Invites page,
  `andante invite list` and `andante invite rm`.
- `andante source discover` and `POST /discoveries` work out how to read a site from its address.
- Feed URLs can be shown again, through `GET /reads/{id}/tokens` and `andante token list`.
  `andante-server rotate-secret` changes the key.
- A feed URL with no extension is a page saying what the read is, how fast it goes and how far along
  it is. The feed's description says the pace too.
- `GET /sources` takes `q` and `kind`, and an admin's `GET /reads` takes `all`.
- A serial can only be added once. `POST /sources` answers 409 with the existing source's ID.
- Creating a read on a paused source that has never been crawled starts it, so that anyone who
  imports OPML can start what they imported.
- `andante_sessions`, and the `AndanteLoginFailures` and `AndanteOIDCFailures` alerts.
- The Compose stack takes optional settings from `andante.env`, and the Nomad job has the same
  settings commented out.
- Guides to installing and bootstrapping.

### Changed

- andante is now two services. `andante-catalogue` holds sources and entries and does the crawling,
  and `andante-server` keeps a copy and owns reads, tokens and feeds. Each needs its own database.
  Crawl flags moved to `andante-catalogue`, and the server gains `--catalogue-url`,
  `--catalogue-token` and `--demand-interval`.
- The API moved to the public listener, and the CLI's default URL with it. `--admin-listen` is now
  `--ops-listen`, and only has health and metrics. `--secret` is required, and `--admin-token` is
  gone.
- `andante-server user reset` also ends sessions and clears the password and two-factor.
- A source nobody reads stops being checked at the live end, and is checked again as soon as
  someone starts a read.
- API request bodies are capped at 1 MiB, checked before the token. Each person keeps at most ten
  discovery answers.

### Fixed

- A requested crawl, a deleted source or a parked source waking up could deadlock with a crawl in
  the catalogue, which failed one of them with a 500.
- `/static/` listed its directory.

### Security

- Build with Go 1.27.4, for GO-2026-6859, where a race in `net/http`'s `MaxBytesReader` can crash an
  HTTP/1 server.
- `golang.org/x/crypto` is at a commit past GO-2026-5932, which flags every older version for
  its `openpgp` package. andante never imported it.

## [0.0.1] - 2026-11-06

The first release. andante indexes a serial's archive and replays it as a paced feed.
It reads archives from feeds, RFC 5005 archived feeds, paged feeds, numbered URLs and
by crawling, and it serves Atom, RSS 2.0 and JSON Feed. It comes with an admin API, a
CLI, a Nomad job and alert rules.

### Added

- Repository bootstrap: Go module, stub `andante-server` and `andante` binaries
  that report their version, Makefile, CI, lint, license check and Dependabot.
- Container image, security scanning (govulncheck, Trivy, gitleaks, CodeQL),
  dependency review and OpenSSF Scorecard.
- Release pipeline: reproducible archives, GitHub releases with an SBOM and build
  provenance, and a multi-arch image on ghcr.io.
- `andante-server` starts, migrates Postgres, creates a bootstrap API token, and
  serves `/healthz`, `/readyz` and `/metrics` on the admin listener.
- The v1 admin API contract, with a generated server and client.
- Discovery: the `crawl` strategy, page extraction, a polite fetcher, probes, and
  a crawl loop that indexes lazily and watches the live end.
- Reads: RRULE and replay pacing, computed from an append-only history, with skip,
  pause, resume, jump and re-pacing.
- Feeds: Atom, RSS 2.0 and JSON Feed through per-person tokens, a "next one now"
  control for owners, and OPML export.
- The `andante` CLI, covering the whole API, and `GET /api/v1/version`.
- An end-to-end suite that drives the real server through a comic, a podcast and an
  OPML import. It uses `--test-clock-offset`, which is for tests only.
- A Docker Compose stack, a Nomad job, Prometheus alert rules, and guides for running,
  deploying and monitoring.
- Feeds as sources: the `feed`, `feed-paged` and `numeric` strategies, RFC 5005
  archived feeds, `article` and `episode` extractors, opt-in full text, and OPML
  import. The CLI's `source probe` and `source add` take `--strategy`.

### Security

- The `security` workflow fails when `govulncheck` finds a vulnerability in code
  andante calls.
- Update `golang.org/x/net` to v0.62.0, for GO-2026-6860 and GO-2026-6866 in its
  HTML parser, which reads pages from other people's sites.

[Unreleased]: https://github.com/gerrowadat/andante/compare/v0.2.2...HEAD
[0.2.2]: https://github.com/gerrowadat/andante/compare/v0.2.1...v0.2.2
[0.2.1]: https://github.com/gerrowadat/andante/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/gerrowadat/andante/compare/v0.1.1...v0.2.0
[0.1.1]: https://github.com/gerrowadat/andante/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/gerrowadat/andante/compare/v0.0.1...v0.1.0
[0.0.1]: https://github.com/gerrowadat/andante/releases/tag/v0.0.1
