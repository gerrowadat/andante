# Configuration

## How Configuration Works

`andante-server` takes flags, each with an `ANDANTE_*` environment variable counterpart, and a
flag wins over its variable. These only cover what the process needs to start. Sources, reads,
schedules and tokens live in the database and change through the API. There are no config files.

andante is two services. These are the flags for `andante-server`. [`andante-catalogue`](#andante-catalogue)
has its own.

## Flags

| Flag | Env | Default | Purpose |
|---|---|---|---|
| `--database-url` | `ANDANTE_DATABASE_URL` | required | Postgres DSN |
| `--base-url` | `ANDANTE_BASE_URL` | required | Public URL used in feed links; absolute http(s). A path, such as `https://example.com/feeds`, puts both listeners under it. See [deploying](deploying.md#under-a-path) |
| `--listen` | `ANDANTE_LISTEN` | `:8080` | Public listener (feeds and the API) |
| `--ops-listen` | `ANDANTE_OPS_LISTEN` | `127.0.0.1:8081` | Ops listener (health, metrics) |
| `--trusted-proxies` | `ANDANTE_TRUSTED_PROXIES` | none | CIDRs of proxies whose `X-Forwarded-For` to believe. Set this behind a proxy, or every login looks like it comes from the proxy |
| `--bootstrap-token` | `ANDANTE_BOOTSTRAP_TOKEN` | none | A token for making the first admin at `/setup`, at least 32 characters. Unset, the server makes one and logs it while there's no admin. See [Users](#users) |
| `--password-login` | `ANDANTE_PASSWORD_LOGIN` | on | Allow logging in with a password. `--no-password-login` turns it off |
| `--oidc-issuer` | `ANDANTE_OIDC_ISSUER` | none | An OpenID provider to log in with, as an `https://` URL. Off when unset |
| `--oidc-client-id` | `ANDANTE_OIDC_CLIENT_ID` | none | The client ID the provider gave you. Needed with `--oidc-issuer` |
| `--oidc-client-secret` | `ANDANTE_OIDC_CLIENT_SECRET` | none | The client secret, if the provider gave you one |
| `--oidc-allowed-domain` | `ANDANTE_OIDC_ALLOWED_DOMAIN` | none | Email domains whose people can log in with the provider without an invite. The email has to be verified |
| `--oidc-allowed-group` | `ANDANTE_OIDC_ALLOWED_GROUP` | none | Groups, from the ID token's `groups` claim, whose members can log in without an invite |
| `--catalogue-url` | `ANDANTE_CATALOGUE_URL` | required | Address of `andante-catalogue`, including `/v1` |
| `--catalogue-token` | `ANDANTE_CATALOGUE_TOKEN` | required | The catalogue's API token |
| `--demand-interval` | `ANDANTE_DEMAND_INTERVAL` | `30s` | How often to tell the catalogue how far readers have got |
| `--default-timezone` | `ANDANTE_DEFAULT_TIMEZONE` | `UTC` | IANA time zone for new reads |
| `--user-agent` | `ANDANTE_USER_AGENT` | `andante/<version> (+<base-url>)` | Crawler identity |
| `--crawl-interval` | `ANDANTE_CRAWL_INTERVAL` | `5s` | Minimum gap between requests to one host |
| `--secret` | `ANDANTE_SECRET` | required | Key for encrypted fields, at least 32 characters. See [the secret](#the-secret) |
| `--log-format` | `ANDANTE_LOG_FORMAT` | `json` | `json` or `text` |
| `--log-level` | `ANDANTE_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |
| `--log-history` | `ANDANTE_LOG_HISTORY` | `1000` | How many log records to keep in memory for admins to read at `/logs`. `0` keeps none. See [monitoring](monitoring.md#logs) |
| `--read-header-timeout` | `ANDANTE_READ_HEADER_TIMEOUT` | `5s` | Time allowed to read request headers |
| `--read-timeout` | `ANDANTE_READ_TIMEOUT` | `30s` | Time allowed to read a whole request |
| `--write-timeout` | `ANDANTE_WRITE_TIMEOUT` | `30s` | Time allowed to write a response |
| `--idle-timeout` | `ANDANTE_IDLE_TIMEOUT` | `2m` | How long an idle keep-alive connection stays open |
| `--shutdown-timeout` | `ANDANTE_SHUTDOWN_TIMEOUT` | `15s` | Time allowed for in-flight requests on shutdown |
| `--readiness-timeout` | `ANDANTE_READINESS_TIMEOUT` | `2s` | Time allowed for the `/readyz` check |
| `--crawl-lookahead` | `ANDANTE_CRAWL_LOOKAHEAD` | `50` | How far ahead of the furthest read to keep a source indexed |
| `--crawl-max-body` | `ANDANTE_CRAWL_MAX_BODY` | `5242880` | Largest response body to accept, in bytes |
| `--test-clock-offset` | `ANDANTE_TEST_CLOCK_OFFSET` | `0` | For the end-to-end suite only: runs reads and feeds this far ahead of the real clock. Never set it in production, because a release cannot be taken back |
| `--crawl-allow-private` | `ANDANTE_CRAWL_ALLOW_PRIVATE` | off | Allow crawling private and loopback addresses, for tests and trusted networks |
| `--tail-interval` | `ANDANTE_TAIL_INTERVAL` | `6h` | How often to check a source at its live end |
| `--crawl-poll-interval` | `ANDANTE_CRAWL_POLL_INTERVAL` | `30s` | How often the crawl loop looks for work when idle |
| `--crawl-request-timeout` | `ANDANTE_CRAWL_REQUEST_TIMEOUT` | `30s` | Time allowed for one request to a site |
| `--crawl-backoff-cap` | `ANDANTE_CRAWL_BACKOFF_CAP` | `6h` | Longest wait after a host fails or asks for one |
| `--robots-ttl` | `ANDANTE_ROBOTS_TTL` | `24h` | How long to cache a host's robots.txt |
| `--probe-timeout` | `ANDANTE_PROBE_TIMEOUT` | `5m` | Time allowed for a probe, which waits out `--crawl-interval` between pages |
| `--replay-min-dated-share` | `ANDANTE_REPLAY_MIN_DATED_SHARE` | `0.9` | Share of a source's entries that need dates before replay works without a `default_gap` |
| `--feed-rate-limit` | `ANDANTE_FEED_RATE_LIMIT` | `60` | Requests a feed token may make per hour |
| `--token-miss-limit` | `ANDANTE_TOKEN_MISS_LIMIT` | `600` | Feed URLs, invites and API tokens that don't exist one address (an IPv6 /64) may present per hour, in bursts of as many. Past it, that address gets 429 for any token until it has waited. See [deploying](deploying.md#what-the-proxy-should-limit) |

Durations use Go's format (`500ms`, `5s`, `2m`) and must be positive.

## andante-catalogue

| Flag | Env | Default | Purpose |
|---|---|---|---|
| `--database-url` | `ANDANTE_CATALOGUE_DATABASE_URL` | required | Postgres DSN. A different database to the server's |
| `--api-token` | `ANDANTE_CATALOGUE_TOKEN` | required | The token `andante-server` must present |
| `--base-url` | `ANDANTE_BASE_URL` | required | This instance's public URL, named in the `User-Agent` |
| `--listen` | `ANDANTE_CATALOGUE_LISTEN` | `127.0.0.1:8082` | The API, `/healthz`, `/readyz` and `/metrics` |
| `--write-timeout` | `ANDANTE_CATALOGUE_WRITE_TIMEOUT` | `60s` | Must be over 30s, because a held `/changes` request can last that long |
| `--probe-timeout` | `ANDANTE_PROBE_TIMEOUT` | `5m` | Time allowed for a probe |
| `--probes-at-once` | `ANDANTE_PROBES_AT_ONCE` | `4` | Probes and discoveries that can run at once, for everyone. Past it, the answer is 429, and `andante_catalogue_probes_refused_total` counts it |
| `--crawl-ports` | `ANDANTE_CRAWL_PORTS` | `80,443` | Ports the crawler may connect to, or `any`. Applies after redirects too. A test or a site on a LAN usually needs `any` along with `--crawl-allow-private` |

It also takes `--log-format`, `--log-level`, `--log-history`, `--read-header-timeout`, `--read-timeout`,
`--idle-timeout`, `--shutdown-timeout` and `--readiness-timeout`, as above. How the crawl settings
fit together is in [sources](sources.md).

## Users

[Bootstrapping](bootstrap.md) walks through this. There's no admin on a new database. While that's the case, the server logs a warning on every start
with the address of the setup page, `/setup` under `--base-url`. Go there, give it the bootstrap
token and the name you want, and it hands you on to the invite page, where you pick a password or
sign in with the provider. That account is the first admin.

The bootstrap token is `--bootstrap-token` if you set it (`openssl rand -hex 32` makes a good one).
If you didn't, the server makes one and puts it in the same log line. A token the server made lasts
24 hours, and restarting the server after that makes a new one. Once there's an admin the token
does nothing, and the server logs that `--bootstrap-token` can come out.

The token never takes over an account that's already there, so pick a name nobody has. Wrong tokens
are throttled like wrong passwords. Without a browser, `andante bootstrap dave` does the same over
the API and prints the new admin's API token, with the token in `ANDANTE_BOOTSTRAP_TOKEN` or on
standard input.

An admin can change sources and reach everyone's reads. Other users only have their own reads and
tokens.

The command line does the same, with the same `--database-url` or `ANDANTE_DATABASE_URL` as the
server, if you'd rather. This makes a user and prints their API token:

```sh
andante-server user add dave --admin
```

A user made that way starts with no password, so this prints a single-use link to set one. It lasts
a week:

```sh
andante-server user link dave --base-url https://feeds.example.com
```

After that, an admin can invite people with `andante invite add`. If an account is lost or compromised,
this revokes its API tokens, ends its sessions, clears its password and two-factor, and prints a new
token:

```sh
andante-server user reset dave
```

## The Secret

`--secret` is the key for the encrypted copy of each feed token, which is what lets a URL be shown
again, and for two-factor secrets. Use `openssl rand -hex 32`. The server refuses to start with a different secret to the one
the database was set up with, so a typo can't quietly break anything.

To change it:

```sh
ANDANTE_NEW_SECRET=... andante-server rotate-secret
```

If it's lost, `--forget-urls` starts again with a new one. Feed tokens carry on working, because
they're looked up by hash, but their URLs can't be shown again and `token list` shows a dash.
Two-factor is turned off for everyone, because a code can't be checked without the secret, so
anyone who had it has to set it up again.

## Logging In With a Provider

Register andante with your OpenID provider as a web application, with
`<base-url>/login/oidc/callback` as the redirect URI, and give the server `--oidc-issuer`,
`--oidc-client-id` and `--oidc-client-secret`. Any provider that does the authorization code flow
with PKCE works.

Someone the provider logs in gets an account if their verified email is in an
`--oidc-allowed-domain`, or they're in an `--oidc-allowed-group`. Everyone else needs an invite,
which offers single sign-on as well as a password. To let an existing user log in with the provider,
make them a new password link (`andante invite add dave --reset`) and have them use single sign-on on
it. If they have two-factor on, they have to turn it off first, or an admin can from the Users page,
because andante doesn't ask for a code after a single sign-on.

`--no-password-login` with a provider leaves single sign-on as the only way in.

## Startup

The server migrates the database before it starts listening. Migrations are embedded in the
binary and run under a Postgres advisory lock, so several servers starting together apply them
once. `/readyz` returns 200 once the database is reachable with every migration applied.

The ops listener carries `/healthz`, `/readyz` and `/metrics`, which have no auth. The public
listener has the feeds and the API. The catalogue's listener has the same three endpoints and its
API, which needs `--api-token`. [Deploying](deploying.md#the-listeners) says what each would give
away to someone who could reach it.

The server doesn't need the catalogue to start, and `/readyz` doesn't depend on it, because feeds
work without it.
