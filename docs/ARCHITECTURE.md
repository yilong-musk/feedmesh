# Architecture and Operations

## Design constraints

- **Standard library only**: `go.mod` must not contain a single `require`. Before adding a dependency, decide whether it is worth giving up "one binary, zero dependencies".
- **Single static binary**: `CGO_ENABLED=0`, 9.3 MB stripped, roughly 13 MB resident idle and about 17 MB once a feed has been read.
- **Output discipline**: stdout carries data only (RSS XML or one line of JSON), stderr carries JSON line logs only; never interactive.

## Data flow

```
CLI / HTTP
   ↓
feed.Service (cache, single-flight, error classification)
   ↓
provider packages (weibo / sspai / v2ex / smzdm / xnitter / youtube / reddit, HTTP and parsing only)
   ↓
feed.Item (renderer-agnostic unified model with typed Extra)
   ↓
RSS 2.0 + Media RSS / unified JSON envelope
```

Each provider knows only its own upstream; `feed` knows nothing about URLs, request headers, or field names.

## Cache

- Location: `--cache-dir` / `FEEDMESH_CACHE`, defaulting to `~/.cache/feedmesh` (`~/Library/Caches/feedmesh` on macOS). When `os.UserCacheDir()` is unavailable, a random private temporary directory is used instead of falling back to the shared `/tmp/feedmesh`; that fallback directory is deleted when the process exits.
- Layout: one JSON file per key, filename derived by sanitizing the key (`profile:2803301701` → `profile_2803301701.json`). Every key is built through `internal/cachekey`, and the cache derives the stems it manages (stats, GC, purge) from that list; a test rejects raw key literals in `internal/feed` and `cmd`.
- Permissions: directory 0700, files 0600; a cache directory that is a symlink is refused.
- Atomic writes: temporary file → `fsync` → `rename`, so readers never see a half-written file. Only the rename (and GC's compare-and-remove) takes the in-process lock; encoding, writing and `fsync` run concurrently for different keys, and `GC()` scans without blocking writers.
- Memory layer: recently read entries stay parsed in memory (LRU, 32 MB). An entry is promoted once its file modification time has aged past a short safety window (100 ms, guarding against coarse filesystem timestamp ticks). A hit costs one `stat` and is used only while the file keeps the same inode, size and modification time, so a write or purge by another process (the CLI next to the server) is seen on the next read. The disk remains the source of truth.
- Expired entries are cleaned up by `GC()` at startup and hourly while the service runs; on read they are also treated as a miss and deleted. Corrupt entries (not JSON), or files whose ownership cannot be verified through `Entry.Key`, are treated as a miss on read and are not deleted; `GC()` likewise will not delete unverifiable files on the strength of a filename prefix alone, and it cleans up `.json.tmp*` temporary files older than 1 hour. Before deleting, `GC()` re-reads the file and compares its contents, so it does not remove a new entry that another process has just written.
- Purge scope: `cache purge --all` deletes only feedmesh entries whose `Entry.Key` matches the filename, so other `.json` files in the same directory are left untouched; `--uid` deletes `longtext_<uid>_*`, additionally reads the legacy timeline to collect longtext ids and scans domain entries (the discovery phase ignores expiry, so expired domain/timeline entries get cleaned too); `--handle` deletes the matching X timeline.
- **limit awareness**: list caches record `{items, want}`; when a request asks for more items than the cached width, it goes upstream and widens the cache, so a small `limit` cannot truncate a cache built with a large `limit`; `refresh=1` also preserves the existing width while writing the new data. Reads / widening / write-backs are serialized per key, so concurrent requests with different limits cannot narrow the cache again.

| key | TTL |
|---|---|
| `timeline:<uid>` | 5 minutes |
| `profile:<uid>` | 1 hour |
| `longtext:<uid>:<id>` | 24 hours |
| `domain:<name>` | 24 hours |
| `hot:top` | 5 minutes |
| `sspai:list` | 10 minutes |
| `sspai:detail:<id>` | 24 hours |
| `v2ex:latest` / `v2ex:hot` | 10 minutes |
| `x:<handle>` | 40 minutes |
| `youtube:feed:<channel_id>` | 10 minutes old counts as fresh; the entry is stored for 24 hours so the last good list survives an outage |
| `youtube:channel:<ref>` | 24 hours; an expired entry is reused when the channel page cannot be read |
| `reddit:list:<sub>:<sort>:<window>` | 10 minutes old counts as fresh; stored for 24 hours so the last good listing survives a rate-limit window |
| `douyin:user:<sec_uid>` | 10 minutes old counts as fresh; stored for 6 hours so the last good list survives a browser failure |
| `tiktok:user:<handle>` | 10 minutes old counts as fresh; stored for 6 hours so the last good list survives a WAF or upstream failure |
| `bilibili:user:<mid>` | 10 minutes old counts as fresh; stored for 6 hours so the last good list survives a rate-limit window |
| `artificialanalysis:<source>` | Embedded page dataset, shared across filters and limits. Ranking uses daily snapshots (UTC+8), not the previous request. |
| `producthunt:<feed>:<category>:<period>` | Full upstream page; 15 minutes fresh, 6 hours last good. Unused fields are empty. |
| `onlyfans:user:<user>` | 15 minutes fresh; 6 hours for last good; widened on demand up to 50 posts |
| `pinterest:user:<user>` / `pinterest:board:<user>/<board>` | 10 minutes old counts as fresh; stored for 6 hours so the last good feed survives an upstream failure |
| `polymarket:events:<order>:<tag>` | 10 minutes old counts as fresh; stored for 6 hours |
| `polymarket:event:<slug>` | 5 minutes old counts as fresh; stored for 6 hours |
| `polymarket:activity:<address>` | 5 minutes old counts as fresh; stored for 6 hours |
| `github:releases:<owner>/<repo>`, `github:commits:<owner>/<repo>@<ref>`, `github:activity:<user>` | 10 minutes old counts as fresh; stored for 6 hours |
| `github:trending:<period>@<language>` | 30 minutes old counts as fresh; stored for 6 hours |
| `github:new`, `github:rising` | 30 minutes old counts as fresh; stored for 6 hours |
| `letterboxd:feed:<user>` | 10 minutes old counts as fresh; stored for 6 hours |
| `letterboxd:film:<slug>` | 6 hours fresh, 7 days last-good; one atomic snapshot and up to 50 changes shared with member reads |
| `metacritic:<type>:<slug>:<reviews>` | 30 minutes old counts as fresh; stored for 6 hours |
| `rottentomatoes:snapshot:<kind>:<slug>`, `rottentomatoes:events:<kind>:<slug>` | 30 minutes between score checks; events kept for 7 days |
| `imdb:snapshot:<tconst>`, `imdb:events:<tconst>` | 6 hours between checks; events kept for 7 days; dataset cached for 24 hours |
| `douban:subject:<kind>:<id>`, `douban:comments:<kind>:<id>:<reviews>` | 10 minutes old counts as fresh; stored for 6 hours |
| `steam:news:<appid>`, `steam:featured`, `steam:players:<appid>` | 10 minutes for news, 30 minutes for the store categories and the player count; player points are kept 7 days |
| `f1:news`, `f1:results`, `f1:standings:<kind>`, `f1:calendar` | 10 minutes for news, 30 minutes for results and standings, 60 minutes for the calendar; stored for 6 hours |

Every entry is stored for at least 6 hours; the column is the freshness window,
not the on-disk lifetime, and a failed read serves the newest entry inside that
window as a degraded document. Hot search is the one exception: its last good
ranking is served for one hour only, because a six-hour-old ranking labelled
realtime misleads a reader more than an error would. After a key fails, the next
60 seconds are answered from its last good entry without another upstream
attempt, so a polling reader cannot drive one retry chain per poll.

## Upstream calling policy (Weibo)

- **Global concurrency 1**: a semaphore guarantees at most one in-flight request at any moment, to avoid triggering risk controls.
- **single-flight**: concurrent requests for the same key collapse into one; this only works within a single process, and HTTP and CLI share results through the disk cache. The shared upstream read keeps the starting request's deadline but not its cancellation, so a reader that disconnects does not fail the readers that joined it; a waiting reader leaves when its own deadline passes, and a caller's own cancellation never starts the failure cool-off.
- **Retries**: network errors / 5xx are retried 3 times with exponential backoff of 300ms → 600ms → 1200ms.
- **Last good value**: a read that still fails (after retries, or because the breaker is open) does not fail the request when a cached value exists. The service serves the newest entry inside the 6-hour stale window (one hour for hot search), flags it `Degraded` (RSS: `X-Feedmesh-Degraded: 1` with `max-age=60`; JSON: `"degraded": true`) and keeps the entry so later readers are answered the same way until an upstream read succeeds. A key that just failed is not retried for 60 seconds: during that cool-off the last good entry is served straight away, so a reader polling a degraded document cannot drive one full retry chain per poll. Nothing cached still yields `UPSTREAM_UNAVAILABLE`.
- **Breaker**: on 418/403, refresh the visitor cookie and retry first; if still blocked, open the breaker for 10 minutes, during which upstream calls immediately return `BREAKER_OPEN`; once the cool-off ends only one probe request is let through — success restores service, and another block opens the breaker again.
- Product Hunt uses a 30-second budget and fixed origins. Only yesterday goes to Hunted.Space. Other rankings require an official Markdown document with a matching canonical URL. Resolve the Pacific period before fetching or reading cached rows.
- OnlyFans uses a single 15-second budget by default for rules, profile and posts. The client validates [public signing parameters](https://github.com/rafa-9/dynamic-rules/blob/main/rules.json) from a fixed URL (3-second sub-budget), caches them in memory for an hour and uses the previous or bundled values for 5 minutes on a rules fetch failure. It sends no login cookies, follows no redirects and never requests media.
- The sspai client has a global 3-concurrency semaphore (effective across requests); V2EX completes in a single request. An explicit `--timeout` overrides all providers; the defaults are 9 seconds for Weibo, 15 seconds for sspai/V2EX/SMZDM/Reddit and 20 seconds for X (a single X attempt is capped at 25 seconds).
- **Reddit pacing**: one global read slot shared by every subreddit and sort — at most one request in flight, at least 8 seconds between two reads, and no read while a reset window reported by the site (`x-ratelimit-reset`) is open. A caller that cannot read now is refused instead of queued (the handler would time out first) and is served the last good listing; a 429 is never retried, so a refusal costs exactly one request. Every read is logged as `reddit upstream read` for audit.
- HTTP layer: every request has a 3-minute handler deadline; `http.Server` sets `ReadTimeout`/`WriteTimeout`; `ErrorLog` is wired to `logx`; panics are turned into a 500 JSON response by the recovery middleware; every 5xx response is logged with its path, status and error code by an outer middleware, so a failing upstream read leaves a trace even when the error body is generic.
- Security: optional Bearer token (`--token`/`FEEDMESH_TOKEN`); per-IP rate limiting over a rolling one-minute window (`--rate-limit`/`FEEDMESH_RATE_LIMIT`); when listening on a non-loopback address with no limit configured, the default is 120 requests/minute/IP. With a token enabled, RSS responses use `Cache-Control: private` and carry `Vary: Authorization` so shared caches cannot bypass authentication. Upstream HTML is allowlist-sanitized at the provider boundary, and XML-illegal control characters are stripped before CDATA output.
- X/Nitter: the instance pool accepts only addresses that are https, carry no userinfo, and are not IP literals or private-network domains, and the resolved IP is verified to be a public address at dial time (behind an `HTTPS_PROXY`, every resolved address of the origin is checked before the request is handed to the proxy); cross-host redirects are forbidden; PoW difficulty is capped at 12, challenge data at 2 KB, the nonce at 2 million, and at most 20 items per page; a timeline read dials at most 3 directory nodes (20 seconds per attempt by default, 25 seconds maximum) plus the operator fallbacks, is bounded to 45 seconds in total, and ranks recently failing nodes last; per-instance failures and 5xx responses are logged while the HTTP error stays generic. Images are upgraded to `?name=orig`, quoted media is split out of the entry's own images, and one embed read per post (`cdn.syndication.twimg.com`, 4 concurrent, 6 s each, 15 s per page) fills the MP4 variant, duration, view count, likes, replies and quoted-post media; a failed embed read never changes the RSS item, and `--no-x-enrich` / `FEEDMESH_X_ENRICH=0` turns the pass off. `doctor --x-handle` probes the pool read-only. Third-party directories can still be poisoned, so pairing this with an egress firewall is recommended.

## Directory layout

```
cmd/feedmesh/       CLI: flag parsing, six subcommands, exit code mapping
internal/weibo/     Weibo HTTP and parsing (including hot search)
internal/sspai/     sspai JSON API
internal/v2ex/      V2EX Atom + hottest page
internal/smzdm/     SMZDM official deal RSS and category pages
internal/xnitter/   X timelines: Nitter instance pool + Anubis PoW + RSS parsing
internal/youtube/   YouTube upload feed (Atom) + web-client fallback
internal/douyin/    Douyin creator timeline via headless Chromium + CDP over pipes
internal/tiktok/    TikTok creator timeline: WAF proof-of-work solver + web JSON endpoint
internal/bilibili/  Bilibili creator timeline: WBI signature + space API
internal/telegram/   Telegram public channel previews: t.me/s HTML parsing
internal/pinterest/  Pinterest public profile and board RSS feeds
internal/polymarket/ Polymarket Gamma API events/odds + Data API v2 wallet activity
internal/linuxdo/    LINUX DO forum RSS: Discourse feeds behind Cloudflare
internal/reddit/    Reddit subreddit Atom listing + global rate-limited read slot
internal/apple/     Apple Podcasts: iTunes Lookup, publisher RSS, top-shows chart
internal/xiaoyuzhou/ Xiaoyuzhou show page: newest episodes from the public HTML document
internal/trumpstruth/ Trump's Truth archive: public RSS of one Truth Social account
internal/threads/   Threads profile page: posts embedded in the public HTML document
internal/artificialanalysis/ Artificial Analysis public leaderboard pages
internal/producthunt/ Atom launches and completed leaderboards
internal/onlyfans/ Anonymous creator post text and interaction counts
internal/pornhub/   Pornhub model pages: public HTML video cards
internal/github/    GitHub Atom feeds, trending HTML, Search API new/rising
internal/letterboxd/ Letterboxd member RSS and film JSON-LD community ratings
internal/metacritic/ Metacritic backend API: critic and user reviews
internal/rottentomatoes/ Rotten Tomatoes score pages: baseline + change events
internal/imdb/      IMDb ratings dataset + suggestion search: rating changes
internal/douban/    Douban mobile rexxar API: subjects, comments, reviews
internal/steam/     Steam Web/store APIs: news, categories, player counts
internal/f1/        Formula 1: Jolpica (Ergast successor) JSON + Motorsport.com news RSS
internal/feed/      unified model, RSS rendering, cache orchestration
internal/cache/     key-per-file cache, TTL, atomic writes
internal/httpapi/   HTTP routing and error envelope
internal/guard/     breaker + single-flight
internal/apperr/    shared error envelope: classified errors with stable codes
internal/cachekey/  the one list of cache key namespaces; the cache manages exactly these
internal/upstream/  bounded body reads and context-aware request slots for providers
internal/logx/      stderr JSON line logging
deploy/             systemd user unit
tools/              repository gates: Go-only language check and RSS validator
docs/               API, platform list, this file
```

## Deployment (systemd user unit)

`deploy/feedmesh.service` can be installed straight into `~/.config/systemd/user/`: `%h` / `%C` expand to the user's home directory and `~/.cache` respectively, `CacheDirectory=feedmesh` creates the directory (`0700`), `ReadWritePaths=` opens up only the cache directory, and `ProtectSystem=strict` makes the rest of the filesystem read-only.

```bash
install -m0644 deploy/feedmesh.service ~/.config/systemd/user/
systemctl --user daemon-reload
systemctl --user enable --now feedmesh
```

After installing, verify each item one by one (skip one and it is not delivered):

```bash
systemctl --user is-active feedmesh            # active
systemctl --user show feedmesh -p Result -p NRestarts --value
curl -s http://127.0.0.1:3000/healthz          # status/version/uptime/cache/breaker
```

**Do not add `ProtectKernelModules=` to this user unit.** Besides mounting `/usr/lib/modules`, that option also removes `CAP_SYS_MODULE` from the capability bounding set (the difference is visible in `systemctl show -p CapabilityBoundingSet`); modifying the bounding set requires `CAP_SETPCAP`, and the user manager runs as an ordinary user (`CapEff`/`CapPrm` are both 0), so `prctl(PR_CAPBSET_DROP)` returns EPERM and systemd declares failure outright: `status=218/CAPABILITIES`, `Failed to drop capabilities: Operation not permitted`, and the binary in `ExecStart` never runs at all. `PrivateUsers=yes` does not rescue it either — it has to create a user namespace first, and on hosts with `kernel.apparmor_restrict_unprivileged_userns=1` enabled (the Ubuntu 24.04 default) even the uid mapping is refused. If you genuinely need module-loading protection, convert the unit to system level (the system manager has `CAP_SETPCAP`).

The remaining hardening options (`ProtectSystem` / `ProtectKernelTunables` / `ProtectControlGroups` / `RestrictAddressFamilies` / `RestrictSUIDSGID` / `LockPersonality` / `MemoryDenyWriteExecute` / `SystemCallArchitectures` / `UMask` / `NoNewPrivileges`) do not modify the bounding set, and all of them have been verified to work under a user unit.

## Security and privacy

- **Binding and authentication**: by default it listens on `127.0.0.1` only; to expose it to a LAN or the public internet, add `--token` (`FEEDMESH_TOKEN`) and put it behind a TLS reverse proxy. Starting on a non-loopback address prints a warning, and without an explicit limit the default 120 requests/minute/IP rate limit applies (implementation details under "Upstream calling policy").
- **Upstream content**: allowlist sanitization happens at the provider boundary — `script`/`iframe`, `on*` event attributes and `javascript:` URLs are dropped; XML-illegal control characters are stripped before CDATA output. Neither the RSS nor the JSON should be rendered as trusted HTML.
- **Outbound requests**: the Nitter instance pool comes from third-party directories, so only https, userinfo-free, non-private addresses are accepted, and the resolved IP is verified to be a public address at dial time; cross-host redirects are forbidden. Third-party directories can still be poisoned, so an egress firewall at the host or container layer is recommended, blocking loopback, RFC1918 and link-local addresses.
- **Trigger cost**: `refresh=1` and `full=1` trigger real upstream requests, so public deployments need to restrict access frequency.
- **Third-party visibility**: the Weibo UID is sent to Weibo, the X handle is sent to the Nitter instance pool, and sspai/V2EX see the server IP; images in the RSS are loaded by the reader directly from third-party image hosts. Self-hosting is not anonymity.
- **Local data**: the cache directory defaults to `~/.cache/feedmesh` (`~/Library/Caches/feedmesh` on macOS) and holds account/domain/handle identifiers and article bodies, with directory permissions 0700 and file permissions 0600; expired entries are cleaned up at startup and hourly while running; when `os.UserCacheDir()` is unavailable a random private temporary directory is used and deleted when the process exits. `cache purge --all`, `--uid` and `--handle` allow targeted cleanup.
- **Compliance**: scraping the Weibo visitor cookie, solving Anubis, and fetching full text from V2EX/sspai may fall under platform terms and content copyright; confirm your own use case.

## Troubleshooting

**When Weibo changes its API, only `internal/weibo` needs to change.** Every other package consumes already-parsed structs.

```bash
feedmesh doctor --json                        # 1. which step is broken
feedmesh fetch 2803301701 --refresh --json    # 2. one account, end to end
journalctl --user -u feedmesh -n 50           # 3. service-side logs
```

| Symptom | Likely cause | What to change |
|---|---|---|
| `doctor` fails on the first step | the visitor endpoint or the cookie names (`SUB`/`SUBP`) changed | `fetchVisitor` in `internal/weibo/client.go` |
| Exit code 4 / `upstream blocked` | missing cookie, UA being fingerprinted, or genuinely rate limited | `DefaultUserAgent`, request headers; breaker cool-off `breakerCooloff` |
| Exit code 5 even though the account exists | the field used to detect "user does not exist" changed (the status is in the top-level `ok`) | `Profile` in `internal/weibo/api.go` |
| Timeline empty but the profile is fine | how `containerid` is derived changed (`tabs[tab_type=="weibo"]`) | the tab matching in `Profile` |
| Long text comes back truncated | the `statuses/extend` field was renamed | `LongText` / `StatusText` |
| `created_at` becomes the fetch time | the time format changed | `createdLayouts` in `internal/feed/service.go` |
| Lots of `3` timeouts | the overseas host reaches upstream slowly | raise `--timeout` (defaults: Weibo 9s; sspai/V2EX 15s; X 20s) |
| Exit code 6 | breaker open, recovers automatically in 10 minutes | no action needed |
| `/rss/x/*` all return 504 | the Nitter instance pool is dead as a whole (`rss=true` nodes in status.d420.de rotate) | read `journalctl --user -u feedmesh` for `nitter instance failed` (it names the handle, host and error) and `request failed`; if it keeps failing, update `defaultInstances` in `internal/xnitter`, or switch `StatusURL` |
| X timeline returns 0 items but HTTP 200 | the instance changed its RSS structure or switched to a JS shell | `parseRSS` in `internal/xnitter/client.go`; compare against the real `/{handle}/rss` output |
| X items carry no `video.url` / `likes` | the embed endpoint failed or enrichment is off | `feedmesh doctor --x-handle <handle>`; check for `x enrichment failed` logs (debug level) and that `--no-x-enrich` / `FEEDMESH_X_ENRICH=0` is not set |
| X images look soft | something dropped the `?name=orig` parameter | `upgradeMediaURL` and `rewriteLinks` in `internal/xnitter/client.go` |
| X scraping occasionally stalls on a verification page | the instance changed its Anubis challenge format | `parseChallenge` (`anubis_challenge` / `preact_info`) |

## Development

```bash
go build ./... && go vet ./... && go test ./...

make check                       # vet + test + gofmt + language + staticcheck
bash scripts/acceptance.sh       # full acceptance run (requires the service on :3000)
go run ./tools/rsscheck f.xml    # validate that the RSS is well-formed
```

CI (GitHub Actions) runs the same `gofmt` / language / `vet` / `staticcheck` /
`test -race` / static build checks. `staticcheck` is pinned in the Makefile and
installed on demand, so it never enters `go.mod`: the module graph stays empty.

### Language gate

`tools/langcheck` enforces AGENTS.md section 1 and runs in `make check` and CI.
It scans tracked files for non-English text, and `-commits <range>` scans commit
messages for the same thing (CI runs that on every pull request, so a Chinese
commit subject fails the build).

| Exemption | Reason |
|---|---|
| `README.<tag>.md`, `docs/<tag>/`, `internal/i18n/<tag>.json` | localized copies, a separate file per language; `<tag>` must be a real language code (`de`, `zh-CN`) so `docs/api/` stays English |
| a line containing `i18n-ignore` | an upstream identifier or prefix that must keep its original form |
| string literals in `*_test.go` | fixtures reproduce upstream payloads byte for byte; names, comments and code are still checked |
| `docs/assets/`, image and PDF files, `LICENSE` | binaries and third-party text |

An upstream identifier that must stay as-is gets the marker and a one-line
reason next to it:

```go
const promotedNode = "推广" // i18n-ignore: upstream node title
```

### Static analysis

`make staticcheck` runs `staticcheck` with the default checks plus the unused
code detector. It is a build failure, not a review comment: anything it reports
either gets fixed or carries a `//lint:ignore <check> <reason>` on the line
above. `go.mod` requires Go 1.27.3 because staticcheck 2026.2.2 panics on the
1.27.0 toolchain (`sa4023`), and `setup-go` reads the patch version from there.

## TikTok's challenge solver

TikTok's profile pages sit behind a Slardar WAF challenge instead of a signature
scheme: the first response is a ~1.4 KB "Please wait..." document whose `cs`
element carries a base64 JSON puzzle, and the retry needs a cookie built from
the answer. The puzzle is a plain hash preimage search — `sha256(seed || i)`
must equal a target digest — so `internal/tiktok` solves it with `crypto/sha256`
in under a millisecond and retries with `_wafchallengeid` set. No browser, no
JavaScript engine, and no third-party module is involved; a cold read finishes in
about 0.8 seconds against roughly 200 µs for a cached read.

The solved cookie lives in an in-memory cookie jar and is reused across calls;
when TikTok expires it, the next page fetch answers with another challenge and
the solver runs again. The profile HTML then supplies the account identity
(`__UNIVERSAL_DATA_FOR_REHYDRATION__` → `webapp.user-detail`), and the videos
come from `/api/creator/item_list/`, whose `count` parameter only accepts 15.

## Bilibili's WBI signature

Bilibili signs space requests with WBI: `/x/web-interface/nav` publishes two
image names, they are concatenated and permuted through a fixed 64-entry table
to a 32-character mixin key, and every query is sorted, stripped of `!'()*`,
URL-encoded, stamped with `wts` and hashed with MD5 into `w_rid`. The whole
algorithm is `crypto/md5` plus a string permutation, so `internal/bilibili`
keeps the zero-module property and needs no browser.

The harder part is the rate limit. Bilibili answers datacenter IPs with
`412 Precondition Failed` or `code -352` seemingly at random — the same signed
request succeeds moments later — so the client retries up to six times with a
short backoff (about nine seconds in total), and the ten-minute cache plus the
six-hour last-good window absorb the rest. Visitor cookies (`buvid3`/`buvid4`)
come from `/x/frontend/finger/spi` once per process; the browser-fingerprint
parameters are regenerated per request.

## Douyin's browser

Douyin's web API is signed by JavaScript that runs on the page, so the provider
cannot be a plain HTTP client. `internal/douyin` starts Chromium with
`--remote-debugging-pipe` and talks the DevTools protocol over file descriptors
3 and 4 (NUL-separated JSON). The implementation uses the standard library only,
which keeps the zero-module property of the binary; Chromium itself is a runtime
dependency (`FEEDMESH_CHROME` overrides the lookup).

The browser starts on the first Douyin request, opens `douyin.com` to obtain the
visitor identity, and stays warm for two minutes after the last request. A cold
read therefore takes about half a minute (page load plus signer warm-up), while
a cached read is served from disk. The visitor profile is stored under
`<cache>/douyin-profile`, and `Pdeathsig` makes Chromium die with the service.