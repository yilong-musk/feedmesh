# API

All endpoints are `GET`, and by default the service listens only on `127.0.0.1:3000`. The `Content-Type` is `application/rss+xml; charset=utf-8` for RSS responses and `application/json` for JSON responses.

With `--token <token>` or `FEEDMESH_TOKEN` set, every request must carry `Authorization: Bearer <token>`, otherwise it returns 401. With `--rate-limit <n>` or `FEEDMESH_RATE_LIMIT` set, each remote IP may make at most n requests within any rolling minute, and anything above that returns 429. If the listener is bound to a non-loopback address and no limit is configured, the service applies 120 requests/minute/IP by default. Behind a reverse proxy `RemoteAddr` is usually the proxy IP, so rate limiting at the proxy layer as well is recommended.

Responses are gzip-compressed when the request sends `Accept-Encoding: gzip` (every response carries `Vary: Accept-Encoding`). RSS responses carry a weak `ETag`; a request whose `If-None-Match` matches it is answered with `304 Not Modified` and no body, so a reader whose copy is current downloads nothing. The validator ignores `<lastBuildDate>`, which records the read time. The channel `<language>` element is only present when the provider's content language is known (`zh-cn` for the Chinese platforms).

The mapping between platforms and routes is in [PLATFORMS.md](PLATFORMS.md).

---

## Common parameters

| Parameter | Description |
|---|---|
| `limit` | Number of items returned; per-platform defaults and maximums are in [PLATFORMS.md](PLATFORMS.md) |
| `refresh=1` | Skip the stale cache, force an upstream fetch, and overwrite the cache (the existing cache width is kept) |
| `full=1` | sspai only: fetch the article body (off by default) |
| `section=latest\|hot` | `/api/v1/v2ex` only: select latest or hot |
| `handle` | `/api/v1/x` only: X username (`@` allowed, 1–15 letters, digits or underscores) |
| `ref` | `/api/v1/youtube` only: channel id, `@handle` or channel URL — `/@name`, `/channel/UC…`, `/c/…`, `/user/…` (the RSS route takes only a single path segment, so URL forms belong here) |
| `sub` | `/api/v1/reddit` only: subreddit name (`r/` prefix and case accepted) |
| `sort` | Reddit only: `hot` (default), `new` or `top` |
| `window` | Reddit only, `sort=top` only: `day` (default), `week`, `month`, `year` or `all` |

The `.xml` path suffix is equivalent to no suffix only on RSS routes (such as `/rss/hot.xml`); `/api/v1/*` does not accept a `.xml` suffix.

---

## Health check

### `GET /healthz`

```json
{"status":"ok","version":"16ae5de","uptime_s":8,
 "cache":{"entries":5,"bytes":29433},
 "breaker":{"open":false,"until":null}}
```

`?probe=1` additionally runs a real upstream liveness probe (the result is reused for 30 seconds so the upstream is not hammered):

```bash
curl -s 'http://127.0.0.1:3000/healthz?probe=1' | jq -c '.probe'
```

> `status` reflects process health only; whether dependencies are reachable shows up in `probe` and `breaker`. Keeping the two apart is what prevents reporting "all good" while the upstream is down.

---

## RSS endpoints

### `GET /rss/user/{uid}`

Weibo account timeline. `/rss/user/{uid}.xml` is equivalent.

```bash
curl -s http://127.0.0.1:3000/rss/user/2803301701 | head -8
```

### `GET /rss/domain/{name}`

A custom domain name (such as `rmrb`) is resolved to a uid first, then returned in the same format.

### `GET /rss/hot`

Realtime Weibo hot search. `limit` 1–50 (default 20); only ranks 1–50 of the main list are included.

```bash
curl -s 'http://127.0.0.1:3000/rss/hot?limit=10'
curl -s 'http://127.0.0.1:3000/rss/hot?refresh=1'   # bypass the 5-minute cache
```

### `GET /rss/sspai`

Latest sspai articles. Summary plus cover image by default; `full=1` fetches the article body.

```bash
curl -s 'http://127.0.0.1:3000/rss/sspai?limit=10'
curl -s 'http://127.0.0.1:3000/rss/sspai?limit=5&full=1'
```

### `GET /rss/v2ex`

Latest topics from the official V2EX Atom feed (full post text).

```bash
curl -s 'http://127.0.0.1:3000/rss/v2ex?limit=20'
```

### `GET /rss/v2ex/hot`

V2EX hot topics: the "promotions" node is filtered out and results are sorted by reply count descending; falls back to the official API when the page looks wrong.

```bash
curl -s 'http://127.0.0.1:3000/rss/v2ex/hot?limit=20'
```

### `GET /rss/smzdm`, `/rss/smzdm/post`, `/rss/smzdm/haitao`

The three official SMZDM RSS channels that answer anonymously: selected deals
(default), community articles and overseas deals.

```bash
curl -s 'http://127.0.0.1:3000/rss/smzdm?limit=20'
curl -s 'http://127.0.0.1:3000/rss/smzdm/post?limit=10'
curl -s 'http://127.0.0.1:3000/rss/smzdm/haitao?limit=10&refresh=1'   # bypass the cache
```

- 20 items by default, maximum 30 (one upstream slice). Cache: 5 minutes for the deal channels, 10 minutes for articles; `Cache-Control: max-age` follows the same TTL.
- `guid`/`link` is the SMZDM permalink: `/p/<id>/` for deals, `/p/<slug>/` for articles.
- Deal channels: the cover (`focus_pic`) goes into the body and Media RSS, and the blurb is published when `content:encoded` carries one.
- Article channel: the writer comes from `<author>` and the blurb from `<description>`; the feed has no cover.
- `pubDate` is Beijing time when the feed omits the zone, and is converted to UTC in the JSON view.
- The deal slices rotate, so items that leave them disappear from the feed; readers that keep history collect a wider set.
- `faxian` and `news` are WAF-protected and not exposed.

### `GET /rss/smzdm/fenlei/{slug}`

The good-price cards of one SMZDM category page (`https://www.smzdm.com/fenlei/{slug}/`),
which is the only public source of deals outside the curated RSS slices. `{slug}` is
the category path segment, for example `tixuhuli` (shaving) or `tixuchumao`.

```bash
curl -s 'http://127.0.0.1:3000/rss/smzdm/fenlei/tixuhuli?limit=20'
curl -s 'http://127.0.0.1:3000/rss/smzdm/fenlei/tixuhuli.xml'
```

- 20 items by default, maximum 30; one page holds 16–20 cards, so a larger `limit` returns what the page has.
- **One upstream read per slug per hour.** The cache lifetime is exactly that budget (60 minutes) and `Cache-Control: max-age=3600` follows it. `refresh=1` inside the window is served from the cache instead of reading the page again: at most one page read per slug per hour is a hard constraint, not a target.
- Reads are serialised across slugs: the service keeps one category page request in flight at a time.
- Only good-price cards are kept. The page also carries article, review and repost cards; those (and any card without a readable price) are dropped.
- The page publishes no timestamp for a good-price card, so `pubDate` falls back to the read time. `fetched_at` is that same instant: reads served from the cache keep the time the page was read instead of advancing to the request time, so a polling reader sees a stable timestamp for the batch.
- A failed read (HTTP error, transport error, or a large page with no cards) costs one upstream request and spends the rest of the hour: further calls in the window return `UPSTREAM_UNAVAILABLE` (504) with the retry time in the message instead of reading the page again. The marker is one budget window, not a cooldown.
- A challenge answer (HTTP 202, `TCaptcha`, or an empty shell under 20 KB with no cards) is reported as `UPSTREAM_BLOCKED` (502), and the slug is skipped for six hours (`BREAKER_OPEN`, 503). Nothing is retried, and no WAF challenge is ever solved.
- Category slugs must be 2–32 lowercase letters or digits, and the three paths that `robots.txt` disallows (`3cjiadian`, `jujiashenghuo`, `shishangyundong`) are refused with `BAD_REQUEST`.
- A cold read takes tens of seconds (the page is 600–720 KB): expect 8 s when warm and up to 51 s under load for the first request after the cache expires, then milliseconds.

### `GET /rss/x/{handle}`

X (Twitter) account timeline, fetched through public Nitter instances; `{handle}` may include `@`.

```bash
curl -s 'http://127.0.0.1:3000/rss/x/elonmusk?limit=20'
```

- 20 items by default, maximum 20 (one page); cached for 40 minutes, `Cache-Control: max-age=2400`.
- Item `link`/`guid` is always `https://x.com/{handle}/status/{id}`; instance links inside the body are rewritten too.
- Repost titles are prefixed with `🔁`; images go through Media RSS.
- When every instance fails, returns `UPSTREAM_UNAVAILABLE` (504).

### `GET /rss/youtube/{ref}`

A channel's upload feed, read from YouTube's official Atom endpoint; no API key and no account. `{ref}` is a channel id (`UC…`) or a handle (`@name`, `@` optional) — a channel URL has slashes and cannot travel in a path segment, so pass that form as `ref=` to the JSON endpoint instead.

```bash
curl -s 'http://127.0.0.1:3000/rss/youtube/@GoogleDevelopers?limit=15'
curl -s 'http://127.0.0.1:3000/rss/youtube/UC_x5XG1OV2P6uZZ5FSM9Ttw.xml'
```

- 15 items by default, maximum 15: the upstream feed carries 15 entries and cannot be paginated, so a channel that uploads more between two polls tops out.
- Cached for 10 minutes, `Cache-Control: max-age=600`; a degraded document is sent with `max-age=60` so readers retry soon after the upstream recovers.
- `X-Feedmesh-Source` says which upstream answered: `atom` (official feed), `browse` (the web-client fallback) or `stale` (the last good cached list). It is how an outage window shows up in a reader or a proxy log.
- `link`/`guid` is always `https://www.youtube.com/watch?v=<videoId>`, including for entries upstream publishes as Shorts.
- The cover is the upstream thumbnail (`i4.ytimg.com` on the Atom path, `i.ytimg.com` on the fallback); the body carries the description, a compact view count and a link back.
- The channel page is read once to turn a handle into a channel id and the mapping is cached for 24 hours; a handle and every spelling of it (`@name`, `name`, a pasted `/@name` URL) share one mapping, while `/c/…` and `/user/…` URLs cost one lookup of their own (the same name can point at a different channel there). An expired mapping is reused when the page cannot be read, so an outage does not blank a channel whose list is cached.
- A feed read is retried three times (2 s, then 4 s apart), and the 30-second budget covers the whole lookup — channel page and feed, retries and the fallback included — so a hanging endpoint cannot hold a request for minutes. If the Atom endpoint keeps failing, the service reads the same list from YouTube's web client endpoint instead: up to 30 entries, relative timestamps ("5 days ago") and no description, so those items carry approximate dates and repeat the title as their text. A cold cache during an outage therefore still answers; the first read takes a few seconds longer because the retries run first.
- If both sources fail, the last good list (up to 24 hours old) is served with `X-Feedmesh-Degraded: 1` and a normal 200. With no cached list at all the request returns `UPSTREAM_UNAVAILABLE` (504).
- A successful read that comes back with no entries keeps the list already cached (served as degraded) instead of replacing it; a channel with no uploads and no cache still gets an empty feed.
- A reference that does not resolve to a channel returns `USER_NOT_FOUND` (404); one that cannot name a channel at all (empty, malformed, an unsupported URL form) returns `BAD_REQUEST` (400).

### `GET /rss/douyin/{sec_uid}`

A creator's video timeline, read from the public profile page through a headless Chromium: Douyin signs every API call with a browser-generated token, so the request is issued from inside the page instead of being reimplemented. No account is needed; the browser uses a visitor identity stored under the cache directory.

```bash
curl -s 'http://127.0.0.1:3000/rss/douyin/MS4wLjABAAAAlVAfjJp4JQqjNIFKLDwWDHjjcS11yIMJ2a1kRhLiAD8?limit=20'
curl -s 'http://127.0.0.1:3000/rss/douyin/<sec_uid>.xml'
```

- 20 items by default, maximum 44 (one page). Pinned videos are marked but ordered by publish time like every other item.
- Cached for 10 minutes, `Cache-Control: max-age=600`; the last good list is kept for six hours and served with `X-Feedmesh-Degraded: 1` when the upstream read fails.
- A cold read starts Chromium and waits for the page's signer (about 15 seconds), so the first request after the cache expires can take half a minute. The browser is closed after two minutes without use.
- `link`/`guid` is `https://www.douyin.com/video/<aweme_id>`; the body carries the caption, the cover image and the duration/resolution line. The item `title` is the whole caption, not a shortened label. The play address expires within hours, so it is not embedded in the feed.
- `limit` above 44 returns 44; only the first page is available without a logged-in cookie.

### `GET /rss/tiktok/{handle}`

A creator's video timeline, read from the public profile page plus the web client's creator endpoint. No account or cookie is needed: the profile page sits behind a Slardar WAF proof-of-work puzzle, and the provider solves it with the standard library (SHA-256 search) instead of a browser.

```bash
curl -s 'http://127.0.0.1:3000/rss/tiktok/nasa?limit=10'
curl -s 'http://127.0.0.1:3000/rss/tiktok/nasa.xml'
```

- `{handle}` is the account name without `@`; a `secUid` (`MS4wLjABAAAA…`) also works.
- 20 items by default, maximum 45 (three upstream pages of 15). The upstream rejects any other page size.
- Cached for 10 minutes, `Cache-Control: max-age=600`; the last good list is kept for six hours and served with `X-Feedmesh-Degraded: 1` when the upstream read fails.
- `link`/`guid` is `https://www.tiktok.com/@{author}/video/<aweme_id>`; the body carries the caption, the cover image, duration/resolution, engagement counters and the music credit. The item `title` is the whole caption. Play addresses expire within hours, so they are not embedded in the feed.
- Private accounts and region-gated posts answer `USER_NOT_FOUND` (404); a malformed handle answers `BAD_REQUEST` (400); an unsolvable challenge answers `UPSTREAM_UNAVAILABLE` (504).

### `GET /rss/bilibili/{mid}`

A creator's uploads, read from the public space API. Bilibili requires a WBI signature; the provider computes it with the standard library (MD5 + a fixed permutation table), so no browser is involved.

```bash
curl -s 'http://127.0.0.1:3000/rss/bilibili/946974?limit=10'
curl -s 'http://127.0.0.1:3000/rss/bilibili/946974.xml'
```

- `{mid}` is the numeric account id from `space.bilibili.com/<mid>`.
- 20 items by default, maximum 50 (one upstream page). `refresh=1` forces a read.
- Cached for 10 minutes, `Cache-Control: max-age=600`; the last good list is kept for six hours and served with `X-Feedmesh-Degraded: 1` when the upstream read fails.
- `link`/`guid` is `https://www.bilibili.com/video/<bvid>`; the body carries the cover, description, duration, play/danmaku/comment counters and the category. The item `title` is the upload title.
- Bilibili rate-limits datacenter IPs: the provider retries a `412`/`-352` answer up to six times over about nine seconds. If every attempt is blocked the route returns `UPSTREAM_BLOCKED` (502) — retry later or use the cached copy.
- A missing account returns `USER_NOT_FOUND` (404); a non-numeric mid returns `BAD_REQUEST` (400).

### `GET /rss/telegram/{channel}`

A public Telegram channel, read from the `t.me/s/<channel>` web preview. No account, bot token or API key is involved; only channels that have the public preview enabled are readable.

```bash
curl -s 'http://127.0.0.1:3000/rss/telegram/sspai?limit=10'
curl -s 'http://127.0.0.1:3000/rss/telegram/sspai.xml'
```

- `{channel}` accepts `@name`, `name`, `t.me/name` and `https://t.me/s/name`; the name is case-insensitive.
- 20 items by default, maximum 20: one preview page carries about that many posts.
- Cached for 10 minutes, `Cache-Control: max-age=600`; the last good list is kept for six hours and served with `X-Feedmesh-Degraded: 1` when the upstream read fails.
- `link`/`guid` is `https://t.me/<channel>/<message_id>`; the body carries the post text as sanitised HTML, every photo of an album, a video still, a link card and a meta line with the author signature, forward source and view counter. The item `title` is the whole caption.
- Video posts expose the still frame only: the preview's `<video src>` is a signed URL that expires, so embedding it would leave a dead player behind. Media RSS repeats the photos.
- A missing channel, or one whose preview is disabled (private channels and groups), returns `USER_NOT_FOUND` (404); a malformed name returns `BAD_REQUEST` (400); a preview with no visible post returns `UPSTREAM_UNAVAILABLE` (504) instead of caching an empty feed; a `429` from t.me returns `RATE_LIMITED`.

### `GET /rss/apple/{id}`, `GET /rss/apple/top`

One Apple Podcasts show, or a storefront's top shows. No account or API key. Apple does not host the audio: Lookup returns the publisher's RSS address, and the provider reads that feed.

```bash
curl -s 'http://127.0.0.1:3000/rss/apple/1200361736?limit=10'
curl -s 'http://127.0.0.1:3000/rss/apple/top?country=us&limit=10'
```

- `{id}` accepts a numeric show id or a `podcasts.apple.com` URL containing `/idNNNN`. `top` takes `country` (two letters, default `us`).
- 20 items by default, maximum 50. Cached for 30 minutes, `Cache-Control: max-age=1800`; the last good list is kept for six hours.
- A show item's `link`/`guid` is the episode page (or the audio URL when the feed has no page). The audio is an `enclosure` with the publisher's MIME type and byte length. `extra.duration` is seconds.
- A chart item's `guid` is the Apple show URL, so a rank change does not republish the show. The chart has no audio.
- A publisher feed URL that is not public https is refused. A missing show returns `USER_NOT_FOUND` (404); a malformed id or country returns `BAD_REQUEST` (400); `429` from Apple returns `RATE_LIMITED`.

### `GET /rss/xiaoyuzhou/{id}`

One Xiaoyuzhou show, read from the public show page. No account or API key. The authenticated JSON API is not used.

```bash
curl -s 'http://127.0.0.1:3000/rss/xiaoyuzhou/6021f949a789fca4eff4492c?limit=10'
```

- `{id}` is the 24-character id in `xiaoyuzhoufm.com/podcast/{id}`, or that URL. Episode URLs are rejected.
- 15 items by default and at most 15: the page does not list older episodes.
- Cached for 30 minutes, `Cache-Control: max-age=1800`; the last good list is kept for six hours.
- `link`/`guid` is `https://www.xiaoyuzhoufm.com/episode/<eid>`. The audio is an `enclosure`. `extra.duration` is seconds; `extra.views` is the play count on the page.
- A missing show returns `USER_NOT_FOUND` (404); a malformed id returns `BAD_REQUEST` (400).

### `GET /rss/trumpstruth`

The latest posts from the public archive of Donald Trump's Truth Social account. No account or API key. The origin site is not requested.

```bash
curl -s 'http://127.0.0.1:3000/rss/trumpstruth?limit=10'
```

- One fixed timeline. There is no account parameter: the archive only covers this account.
- 20 items by default and at most 100. The archive's own window is the recent posts, not the full history.
- Cached for 10 minutes, `Cache-Control: max-age=600`; the last good list is kept for six hours.
- `link`/`guid` is `https://www.trumpstruth.org/statuses/<id>`. `extra.post_type` is the archive label, `extra.removed` is true for a post the archive still lists after deletion, and `extra.original_url` is the `truthsocial.com` permalink when the archive published one.
- A challenge page or a non-RSS document returns `UPSTREAM_UNAVAILABLE` (504). `429` returns `RATE_LIMITED`.

### `GET /rss/threads/{user}`

One public Threads profile. No account or API key. The official Graph API is not used.

```bash
curl -s 'http://127.0.0.1:3000/rss/threads/zuck?limit=10'
```

- `{user}` is a handle, `@handle`, or a profile URL on `threads.com` or `threads.net`.
- 10 items by default and at most 20. The profile page embeds only the recent posts and does not page.
- Cached for 10 minutes, `Cache-Control: max-age=600`; the last good list is kept for six hours.
- `link`/`guid` is `https://www.threads.com/@<user>/post/<code>`. Photos are in `images`. A direct video URL is an `enclosure`. `extra.likes` is the count embedded in the page.
- A login redirect returns `USER_NOT_FOUND` (404). A malformed handle returns `BAD_REQUEST` (400). A page with no embedded posts returns `UPSTREAM_UNAVAILABLE` (504). `429` returns `RATE_LIMITED`.

### `GET /rss/onlyfans/{user}`

```bash
curl -s 'http://127.0.0.1:3000/rss/onlyfans/sports?limit=5'
curl -s 'http://127.0.0.1:3000/api/v1/onlyfans?user=sports&limit=5'
```

- `user` is a case-insensitive handle, optionally prefixed by `@`. The RSS route also accepts a `.xml` suffix. Both views support `limit` (default 20, max 50) and `refresh=1`.
- The post ID is a string, the permalink is `https://onlyfans.com/<id>/<user>`, and `created_at` is the publication time in UTC. Only anonymous preview text is included. `images` is empty and there is no video or enclosure.
- `extra` contains `favorites_count`, per-type `reactions` when available, `media_count` (zero if not reported), and `media_locked` (true when a restriction is reported). A missing preview gets a descriptive title, not invented post text.
- A bad handle returns `BAD_REQUEST`, a missing profile `USER_NOT_FOUND`, a refusal `UPSTREAM_BLOCKED`, and a rate limit `RATE_LIMITED`. An empty or malformed page returns `UPSTREAM_UNAVAILABLE` without a last good copy. On upstream failure a cached copy up to six hours old is marked degraded.

### `GET /rss/artificialanalysis/{board}`

```sh
curl -s 'http://127.0.0.1:3000/rss/artificialanalysis/intelligence?limit=10'
curl -s 'http://127.0.0.1:3000/api/v1/artificialanalysis?board=frontiercode-2-0&creator=OpenAI'
```

No API key or browser. See [supported boards and licensing](PLATFORMS.md#artificial-analysis). JSON defaults to `intelligence`. `limit` defaults to 20 (max 100); `creator` scopes both days before ranking. Use `open_weights=true` for language boards. `refresh=1` bypasses freshness.

### `GET /rss/producthunt`, `/rss/producthunt/{category}`, `/rss/producthunt/{yesterday|weekly|monthly|yearly}`

```sh
curl -s 'http://127.0.0.1:3000/rss/producthunt/yesterday?limit=5'
curl -s 'http://127.0.0.1:3000/api/v1/producthunt?feed=yesterday'
curl -s 'http://127.0.0.1:3000/api/v1/producthunt?category=developer-tools&limit=20'
```

- `feed` defaults to `new` (20 launches, max 50). Only `new` accepts a [category](PLATFORMS.md). Unknown values and category/board combinations return 400.
- Rankings return up to 10 entries for the previous completed Pacific period. `meta.period` is `YYYY-MM-DD`, ISO week year/week, year/month or year. `created_at` is the period start in UTC, not the individual launch date. The item ID and RSS GUID identify a product within a period, independently of rank.
- `source` and `X-Feedmesh-Source` identify `hunted.space` for yesterday (votes, comments, thumbnail when present) and `producthunt` otherwise. Week/month/year use only official Markdown (score, comments); scores can change after close. No live or vote-sorted proxy for a missing board.
- A 403 triggers a 10-minute cooldown for that board type. Without a same-period cached copy, blocked requests return `UPSTREAM_BLOCKED`, and empty or invalid data returns `UPSTREAM_UNAVAILABLE`.

### `GET /rss/pornhub/{model}`

One public Pornhub model listing. No account or API key.

```bash
curl -s 'http://127.0.0.1:3000/rss/pornhub/riley-reid?limit=10'
```

- `{model}` is a model slug, `@slug`, or a `/model/<slug>/videos` or `/pornstar/<slug>` URL.
- 33 items by default and at most 99 (three listing pages).
- Cached for 30 minutes, `Cache-Control: max-age=1800`.
- `link`/`guid` is `https://www.pornhub.com/view_video.php?viewkey=<id>`. The thumbnail is in `images` and `video.thumbnail`; duration and views are `video.duration_ms` and `video.views`. Cards have no publish date, so every item carries the fetch time.
- An unknown slug redirects to the trending page upstream; feedmesh answers `USER_NOT_FOUND` (404) instead of returning those videos. A malformed slug is `BAD_REQUEST` (400). `429` is `RATE_LIMITED`, a 403 or login wall is `UPSTREAM_BLOCKED` (502), and a page without cards is `UPSTREAM_UNAVAILABLE` (504).

### `GET /rss/github/{owner}/{repo}/releases`, `/rss/github/{owner}/{repo}/commits[/{ref}]`, `/rss/github/{user}`, `/rss/github/trending[/{period}]`

GitHub releases, commits, public user activity and the trending listing. Releases, commits and activity come from GitHub's public Atom feeds; trending has no API or feed, so its HTML listing is parsed. No account, token or API key is involved.

```bash
curl -s 'http://127.0.0.1:3000/rss/github/yilong-musk/feedmesh/releases'
curl -s 'http://127.0.0.1:3000/rss/github/yilong-musk/feedmesh/commits/main'
curl -s 'http://127.0.0.1:3000/rss/github/yilong-musk'
curl -s 'http://127.0.0.1:3000/rss/github/trending?language=go'
```

- `{owner}` and `{repo}` follow GitHub's name rules. `{ref}` is a branch or tag and may contain slashes (`release/v1.2`); an omitted ref means the repository's default branch. `{user}` accepts a bare name, `@handle` or a `github.com` profile URL.
- One page per feed and no pagination: about 10 releases, 20 commits and 30 activity entries. A larger `limit` is clamped to the page size.
- Cached for 10 minutes, `Cache-Control: max-age=600`; the last good result is kept for six hours.
- `link`/`guid` is the GitHub page (`/releases/tag/<tag>`, `/commit/<sha>`, or the activity target). `extra.kind` is `releases`, `commits` or `activity`; `extra.tag`, `extra.sha`, `extra.ref` and `extra.verb` carry the kind-specific value.
- `trending` reads `/trending?since=daily|weekly|monthly` (default `daily`) and accepts `?language=<name>` (`go`, `c++`, …). The listing carries 15–25 repositories, keeps GitHub's ranking order, and is cached for 30 minutes. `extra.kind` is `trending`, and `extra` carries `period`, `language` (of the repository), `stars_today`, `stars_total`, `forks` and `contributors`.
- `new` and `rising` read the Search API. `new` lists repositories created in the last 7 days with at least 150 stars; `rising` looks back 90 days, keeps repositories at least 7 days old with 200–25,000 stars, at least max(10, 1% of stars) forks and a push in the last 10 days, then sorts by average stars per day. Both carry 30 repositories at most, keep the upstream order (rising keeps its computed order), and are cached for 30 minutes. `extra.kind` is `new` or `rising`, with `stars_total`, `forks`, `language`, `age_days` and `per_day` (rising). Requests go anonymous first (10 per minute per IP); when that budget is gone, a configured `FEEDMESH_GITHUB_TOKEN` (or `GITHUB_TOKEN`, or `--github-token`) is tried once as a fallback (30 per minute on its own budget). Both listings keep a seven-day last good copy.
- A missing repository or user returns `USER_NOT_FOUND` (404). A malformed owner, repository, ref, user, period or language returns `BAD_REQUEST` (400). A path without an Atom feed, or a trending page whose layout cannot be parsed, returns `UPSTREAM_UNAVAILABLE` (504). `429` returns `RATE_LIMITED` and a 403 `UPSTREAM_BLOCKED`.
- The activity feed is the whole public activity stream (pushes, stars, pull requests, deletions) and cannot be filtered to one repository.

### `GET /rss/letterboxd/{user}`

One member's public Letterboxd stream: reviews, watches and lists, read from the official RSS feed (`/{user}/rss/`). No account, cookie, token or browser is involved.

```bash
curl -s 'http://127.0.0.1:3000/rss/letterboxd/davidehrlich?limit=10'
curl -s 'http://127.0.0.1:3000/rss/letterboxd/davidehrlich?filter=review'
curl -s 'http://127.0.0.1:3000/api/v1/letterboxd?user=davidehrlich&filter=list'
```

- `{user}` is a Letterboxd handle (letters, digits, `_`, `-`, at most 30 characters).
- One RSS page carries at most 100 entries and there is no pagination; 100 is both the default ceiling and the maximum. The page usually reaches back to the member's first entry.
- The stream mixes three kinds: `review` (a diary entry with text and/or a rating), `watch` (a diary entry without text) and `list`. `?filter=review|watch|list` narrows the answer locally; a filtered page can be shorter than `limit`.
- Cached for 10 minutes, `Cache-Control: max-age=600`; the last good result is kept for six hours and served with `X-Feedmesh-Degraded: 1` when the upstream read fails.
- `link`/`guid` is the member's page for the entry. `title` is the film and year with the score (`Dune: Part Three (2026) — ★★½`) or the list name. `extra.kind` is `review`, `watch` or `list`; `extra.film_title`, `extra.film_year`, `extra.rating` (half stars), `extra.liked`, `extra.rewatch`, `extra.watched_date` and `extra.movie_id` carry the diary metadata; a list has none of them.
- The review body carries the poster as its first image; a bare watch has no text but still carries the poster.
- Reviews and watches automatically include `extra.film_slug` when identifiable. `extra.rating` stays personal; `extra.community_rating` (out of `best_rating` = 5), `rating_count` and `review_count` are the site's weighted score, rating count and review count. Missing community data is omitted, never substituted with the member score. Stale scores carry `community_stale: true`. The member refresh flag does not force per-film refreshes. Only returned entries are enriched, with an eight-second budget for the entire page.
- A missing member returns `USER_NOT_FOUND` (404); a malformed handle returns `BAD_REQUEST` (400); a `403` returns `UPSTREAM_BLOCKED`; a `429` returns `RATE_LIMITED`.

### `GET /rss/letterboxd/film/{slug}`

```sh
curl -s 'http://127.0.0.1:3000/api/v1/letterboxd?film=parasite-2019&limit=1'
curl -s 'http://127.0.0.1:3000/rss/letterboxd/film/parasite-2019'
```

Use the film URL slug, not a member name or TMDB ID. Do not combine `film` with `user` or `filter`. The newest item carries the current snapshot in `extra` (`film_title`, `film_year`, `community_rating`, `best_rating`, `rating_count`, `review_count` when available). First read establishes a baseline. Score or count changes create new entries on subsequent reads, not via a background poller. Keep up to 50 entries for seven days; default `limit=20`. Film reads share a six-hour cache with member streams; `refresh=1` requests a fresh film check. See [source restrictions](PLATFORMS.md#letterboxd).

### `GET /rss/metacritic/{movie|game|show}/{slug}[/{critic|user}]`

One title's newest reviews, read from Metacritic's frontend backend (`backend.metacritic.com`). No account, API key, cookie or browser is involved; the website itself is behind a Cloudflare challenge, the backend is not.

```bash
curl -s 'http://127.0.0.1:3000/rss/metacritic/movie/oppenheimer'
curl -s 'http://127.0.0.1:3000/rss/metacritic/movie/oppenheimer/user'
curl -s 'http://127.0.0.1:3000/rss/metacritic/game/elden-ring?reviews=user'
curl -s 'http://127.0.0.1:3000/api/v1/metacritic?type=show&slug=the-bear'
```

- `{type}` is `movie`, `game` or `show`; `{slug}` is the page slug (`oppenheimer`, `elden-ring`, `the-bear`).
- The default stream is critic reviews; `?reviews=user` or the `/user` path suffix selects user reviews.
- The backend returns ten reviews per request and ignores `limit`/`offset`/`page`; 10 is both the default and the maximum.
- Cached for 30 minutes, `Cache-Control: max-age=1800`; the last good result is kept for six hours and served with `X-Feedmesh-Degraded: 1` when the upstream read fails.
- `title` is `Title — 100/100 — Author (Publication)` for critics and `Title — 8/10 — Author` for users. `extra.score_max` tells the scale (100 or 10); `extra.metascore` and `extra.user_score` carry the title's aggregate scores.
- The channel description summarises the title: Metascore, user score, review counts and the sentiment.
- A missing title returns `USER_NOT_FOUND` (404); an unknown type or review stream returns `BAD_REQUEST` (400); a shape change in the undocumented backend returns `UPSTREAM_UNAVAILABLE` (504) instead of an empty feed.

### `GET /rss/rottentomatoes/{movie|tv}/{slug}`

One title's Rotten Tomatoes score-change log: the first read records the current Tomatometer/Popcornmeter baseline, and later reads append an entry when a score or a review count moves. Read from the public title page; no account, cookie or browser is involved.

```bash
curl -s 'http://127.0.0.1:3000/rss/rottentomatoes/movie/oppenheimer_2023'
curl -s 'http://127.0.0.1:3000/rss/rottentomatoes/tv/the_bear'
curl -s 'http://127.0.0.1:3000/api/v1/rottentomatoes?type=movie&slug=elsinore'
```

- `{type}` is `movie` or `tv`; `{slug}` is the page slug (`oppenheimer_2023`, `the_bear`).
- Reviews are not available: the site's review API answers 401 to anonymous clients. The feed is a change log, kept in the cache for seven days (at most 50 events).
- The first item is the baseline (`Tomatometer 93% · Popcornmeter 91%`); an unrated title reads `Not yet rated`. Later items read like `Tomatometer 93% → 94% · Critic reviews 510 → 520`.
- Only the main scorecard is read (the embedded `media-scorecard-json`, falling back to the `<media-scorecard>` block). Recommendation cards reuse the same score slots; a percentage with no reviews behind it is ignored.
- `refresh=1` forces a fresh check; otherwise the page is read at most once every 30 minutes.
- `extra.tomatometer`, `popcornmeter`, `critic_reviews`, `audience_ratings`, `prev_tomatometer`, `prev_popcornmeter`, `prev_critic_reviews` and `baseline`.
- The channel description is the latest scorecard; the item image is the page's poster.
- A missing title returns `USER_NOT_FOUND` (404); an unknown type returns `BAD_REQUEST` (400); a page without the expected scorecard returns `UPSTREAM_UNAVAILABLE` (504).

### `GET /rss/imdb/{tconst}`, `/rss/imdb/search/{query}`

One title's IMDb rating-change log. imdb.com itself is behind an AWS WAF challenge, so the data comes from the official daily ratings dataset (scores and vote counts) and the public suggestion endpoint (title, year, stars, poster). Reviews are not available.

```bash
curl -s 'http://127.0.0.1:3000/rss/imdb/tt15398776'
curl -s 'http://127.0.0.1:3000/rss/imdb/search/oppenheimer'
curl -s 'http://127.0.0.1:3000/api/v1/imdb?q=dune%20part%20two'
```

- `{tconst}` is an IMDb title id (`tt15398776`); `search` resolves a name to the first suggestion match and serves that title's feed.
- The first read records the baseline (`Oppenheimer (2023) — IMDb 8.2/10`); later checks append `IMDb 8.2 → 8.3 · Votes 1,117,475 → 1,120,000`.
- The dataset holds 1.7M titles, is cached for 24 hours and scanned per lookup (about 0.7 s); a check runs at most once every 6 hours.
- The event log is kept for seven days (at most 50 events).
- `extra.tconst`, `rating`, `votes`, `prev_rating`, `prev_votes`, `baseline`.
- A malformed id returns `BAD_REQUEST` (400); an id missing from the dataset returns `USER_NOT_FOUND` (404); a dataset failure returns `UPSTREAM_UNAVAILABLE` (504).

### `GET /rss/douban/{movie|book|music}/{id}`

One Douban subject's short comments (default) or long reviews, read from the mobile rexxar API. No account, API key or cookie is involved.

```bash
curl -s 'http://127.0.0.1:3000/rss/douban/movie/35593344'
curl -s 'http://127.0.0.1:3000/rss/douban/movie/35593344?type=review'
curl -s 'http://127.0.0.1:3000/rss/douban/book/1084336'
curl -s 'http://127.0.0.1:3000/rss/douban/search/%E5%B0%8F%E7%8E%8B%E5%AD%90?kind=book'
curl -s 'http://127.0.0.1:3000/api/v1/douban?kind=movie&id=35593344&rating_only=1'
```

- `{kind}` is `movie`, `book` or `music`; `{id}` is the numeric subject id from the Douban URL.
- `?type=comment` (default) serves short comments from `/interests`; `?type=review` serves long reviews from `/reviews`.
- `?rating_only=1` serves the subject's rating without reading the comment page. The response has an empty `items` array, the rating in `description`, and `meta.rating_only` set to `true`; it is the cheap path for score consumers. The subject is still subject to the usual `USER_NOT_FOUND` and timeout rules.
- `limit` controls the upstream page width: `limit=1` reads one comment instead of the whole fifty-comment page, and a later wider request widens the cached page. The default is 20; short comments cap at 50 and long reviews at 20.
- The API requires `Referer: https://m.douban.com/`; without it every call returns 400 `invalid_request_1284`. The client always sends it.
- The long-review page is capped at 20 items; a larger `count` returns an empty list. Short comments accept up to 50.
- The subject and the comment page are cached separately for 10 minutes, `Cache-Control: max-age=600`; each last good result is kept for six hours.
- If the comment page fails but the subject read succeeds, the response is still 200 with the subject rating, `degraded: true`, `source: "subject"` and `comments unavailable` (or `reviews unavailable`) in `description`; `items` is empty. A failed subject read remains an error.
- `title` is the review title (or `author：excerpt` for a short comment). `extra.kind`, `extra.subject_id`, `extra.reviews`, `extra.rating` (raw 1–5), `extra.rating_scale`, `extra.subject_rating` (0–10), `extra.author`, `extra.ip_location`, `extra.status`, `extra.comments_count` and `extra.useful_count`.
- A missing subject returns `USER_NOT_FOUND` (404); a malformed kind, id or type returns `BAD_REQUEST` (400); a timeout returns `TIMEOUT` (504); another transport failure or 5xx returns `UPSTREAM_UNAVAILABLE` (504).

### `GET /rss/steam/news/{appid}` and the store categories

Steam's news, store categories and player counts, read from the public Web and store APIs. No key, cookie or token is involved.

```bash
curl -s 'http://127.0.0.1:3000/rss/steam/news/730'
curl -s 'http://127.0.0.1:3000/rss/steam/specials'
curl -s 'http://127.0.0.1:3000/rss/steam/new-releases'
curl -s 'http://127.0.0.1:3000/rss/steam/top-sellers'
curl -s 'http://127.0.0.1:3000/rss/steam/coming-soon'
curl -s 'http://127.0.0.1:3000/rss/steam/players/730'
curl -s 'http://127.0.0.1:3000/api/v1/steam?feed=specials'
curl -s 'http://127.0.0.1:3000/api/v1/steam?feed=players&appid=730'
```

- `{appid}` is the numeric Steam app id from the store URL (`store.steampowered.com/app/730/`).
- News: `title`, `link`, `author`, `text` and `content:encoded` carry the body; `extra.appid`, `extra.gid`, `extra.feedlabel` and `extra.author`. The API body is plain text whose leading bare image URL is lifted into `images`.
- Store categories: `title` is the name with the discount (`-70%`), `text` is `59.99 USD → 17.99 USD`, `extra.appid`, `extra.discount_percent`, `extra.original_price`, `extra.final_price`, `extra.currency` and `extra.expires_at` (offer end). Prices follow `?cc=` on the store call; the default is `us` (USD).
- Player count: one item per recorded point (baseline plus a point every 6 hours, 50 points kept), `extra.players` and `extra.prev_players`.
- Cache: 10 minutes for news, 30 minutes for the store categories and the player count.
- There is no review feed: Steam's `appreviews` endpoint answers 302 to the store front page.
- A malformed appid returns `BAD_REQUEST` (400); an unknown appid returns `USER_NOT_FOUND` (404); an unknown category returns `BAD_REQUEST` (400).

### `GET /rss/f1/news`, `/rss/f1/results`, `/rss/f1/standings`, `/rss/f1/calendar`

Formula 1 feeds. News comes from Motorsport.com's official RSS; the calendar, the latest race classification and the championship standings come from Jolpica (`api.jolpi.ca/ergast/f1/…`), the Ergast successor. No account, API key, cookie or browser is involved. Jolpica's terms require a descriptive User-Agent (app name + version); the client sends `feedmesh/<version>` — browser-like agents are answered with a Cloudflare challenge from datacenter IPs.

```bash
curl -s 'http://127.0.0.1:3000/rss/f1/news?limit=10'
curl -s 'http://127.0.0.1:3000/rss/f1/results'
curl -s 'http://127.0.0.1:3000/rss/f1/standings'
curl -s 'http://127.0.0.1:3000/rss/f1/standings?type=constructor'
curl -s 'http://127.0.0.1:3000/rss/f1/calendar'
curl -s 'http://127.0.0.1:3000/api/v1/f1?feed=results'
```

- `feed` is `news` (the default), `results`, `standings` or `calendar`. `standings` takes `type=driver` (default, alias `drivers`) or `type=constructor` (aliases `constructors`, `team`, `teams`); an unknown feed or type returns `BAD_REQUEST` (400).
- News: the upstream page is a fixed 50 stories with no width parameter; `limit` (default 20, max 100) truncates locally after sorting by `pubDate` descending. `link`/`guid` is the article permalink with the `utm_*` tracking parameters stripped; the enclosure image goes to `images` and Media RSS; `extra.categories` carries the upstream categories.
- Results: the latest race classification, one item per driver in finishing order. `title` is `P1. Max Verstappen (Red Bull)`; `extra.position`, `position_text`, `points`, `grid`, `laps`, `status`, `time`, `time_ms`, `driver_code`, `constructor`, `fastest_lap`, `fastest_lap_rank`. `pubDate` is the race start. The permalink is the race page with a `#<driverId>` fragment so every row's guid is unique and a new race notifies readers. `meta.season`, `meta.round`, `meta.race_name`.
- Standings: one item per driver or constructor in championship order; `title` is `P1. Andrea Kimi Antonelli — 442 pts`; `extra.position`, `points`, `wins`, `driver_code`, `constructors` (a driver can list two teams after a transfer), `nationality`. A snapshot: `created_at` is the read time and points update in place — readers are not re-notified of changes. `meta.season`, `meta.round`, `meta.type`.
- Calendar: the current season's schedule in round order (never re-sorted); `title` is `R23. Abu Dhabi Grand Prix`; `extra.round`, `season`, `circuit`, `locality`, `country`, `sessions` (RFC 3339 timestamps keyed `fp1`, `fp2`, `fp3`, `sprint_qualifying`, `sprint`, `qualifying`, `race`, present only when the weekend has that session). The default limit 30 covers a full season. `meta.season`.
- `limit` reaches the upstream as Jolpica's `limit` parameter (max 100); a wider request widens the cached page.
- Cache: 10 minutes for news, 30 minutes for results and standings, 60 minutes for the calendar (`Cache-Control: max-age=600/1800/3600`); each last good result is kept for six hours and served with `X-Feedmesh-Degraded: 1` when the upstream read fails.
- Jolpica is volunteer-run with no uptime guarantee and rate limits (burst 4 requests/second, 500/hour sustained); a 429 carries `Retry-After` and maps to `RATE_LIMITED` (429). Its data is CC BY-NC-SA 4.0 (non-commercial): fine for a personal reader, not for resale. An empty upstream document (a season with no published calendar yet) is an error and is never cached.
- A 403 maps to `UPSTREAM_BLOCKED` (502); a timeout to `TIMEOUT` (504); another transport failure or 5xx to `UPSTREAM_UNAVAILABLE` (504).

### `GET /rss/pinterest/{user}`, `/rss/pinterest/{user}/{board}`

Pinterest profile or board pins, read from Pinterest's public RSS feeds. No account, cookie, token or browser is involved: both the profile feed (`/<user>/feed.rss`) and a board feed (`/<user>/<board>.rss`) are served anonymously.

```bash
curl -s 'http://127.0.0.1:3000/rss/pinterest/nasa?limit=10'
curl -s 'http://127.0.0.1:3000/rss/pinterest/nasa/earth'
```

- `{user}` accepts a bare profile name, `@handle` or a profile URL; `{board}` is the board slug from the board URL (`https://www.pinterest.com/<user>/<board>/`). Pinterest treats both case-insensitively, and the cache key lowercases them.
- One feed slice carries at most 25 pins and has no pagination, so 25 is both the default and the maximum. `refresh=1` forces a read.
- Cached for 10 minutes, `Cache-Control: max-age=600`; the last good result is kept for six hours and served with `X-Feedmesh-Degraded: 1` when the upstream read fails.
- The feed keeps Pinterest's own order: a pin added to a board today can carry an old creation date, and re-sorting by `pubDate` would bury it.
- `link`/`guid` is the pin permalink (`https://www.pinterest.com/pin/<id>/`; Pinterest serves both numeric and opaque ids). The item `title` is the pin title, falling back to the caption and then `(no content)`; the body carries the 736px thumbnail (upgraded from the 236px URL in the feed), the caption and a link to the pin page.
- A missing profile returns `USER_NOT_FOUND` (404) with `User not found`; a missing board returns `USER_NOT_FOUND` (404) with `Board not found`; a malformed name returns `BAD_REQUEST` (400); a `429` returns `RATE_LIMITED` (429).
- Pinterest's `robots.txt` disallows generic crawlers (`User-agent: *` → `Disallow: /`) while the RSS endpoints themselves are public and recommended to feed readers by third-party documentation. Operators should decide whether that fits their use.

### `GET /rss/polymarket/new`, `/rss/polymarket/hot`, `/rss/polymarket/event/{slug}`, `/rss/polymarket/user/{address}`

Prediction-market feeds read from Polymarket's public APIs. No account, API key, cookie or browser is involved: market data comes from the Gamma API and wallet activity from Data API v2.

```bash
curl -s 'http://127.0.0.1:3000/rss/polymarket/new?limit=10'
curl -s 'http://127.0.0.1:3000/rss/polymarket/hot?tag=politics'
curl -s 'http://127.0.0.1:3000/rss/polymarket/event/democratic-presidential-nominee-2028'
curl -s 'http://127.0.0.1:3000/rss/polymarket/user/0x7c3db723f1d4d8cb9c550095203b686cb11e5c6b'
```

- `new` lists the newest events (`order=createdAt`), `hot` ranks events by 24-hour volume, `event/{slug}` lists one event's open markets by volume, and `user/{address}` lists a wallet's newest actions.
- `new`/`hot` accept `tag=<slug>` (e.g. `politics`, `sports`, `crypto`) and `limit` up to 50; `event` accepts `limit` up to 50; `user` accepts `limit` up to 100 (default 30). `refresh=1` forces a read.
- The newest-events list always sends `exclude_tag_id=102169` (Polymarket's own `Hide From New` tag). Without it, roughly 80% of the newest events are five-minute crypto `Up or Down` markets.
- Event items carry the title, link, cover image and a summary of the top markets with their current odds (`Yes 47.5% · No 52.5%`), plus 24-hour volume, liquidity and end date. Single-event items are one market each; wallet items are one trade or redemption each.
- Cache: event lists fresh for 10 minutes, single events and wallet activity for 5 minutes; the last good entry is kept for six hours. `Cache-Control` follows the same TTL.
- Odds are a snapshot. RSS readers do not re-notify an item whose content changes, so an event feed is a dashboard, not an alert; use the wallet feed or the newest-events feed when a new item should trigger a notification.
- A missing event returns `USER_NOT_FOUND` (404); a malformed tag, slug or address returns `BAD_REQUEST` (400); upstream `429` returns `RATE_LIMITED`.
- The Gamma API caps pages at 50 events without gzip; the Go HTTP client negotiates gzip automatically, so `limit=50` works and one page stays around 100–150 KB after the summary trim.

### `GET /rss/linuxdo`, `/rss/linuxdo/top`, `/rss/linuxdo/hot`, `/rss/linuxdo/c/{slug}/{id}`, `/rss/linuxdo/tag/{tag}`

LINUX DO forum topics, read from the official Discourse RSS feeds. No account or API key is involved. Only `.rss` paths are requested: the forum's JSON and HTML paths answer a Cloudflare challenge that would also take RSS down for several minutes.

```bash
curl -s 'http://127.0.0.1:3000/rss/linuxdo?limit=5'
curl -s 'http://127.0.0.1:3000/rss/linuxdo/top?period=weekly&limit=10'
curl -s 'http://127.0.0.1:3000/rss/linuxdo/hot'
curl -s 'http://127.0.0.1:3000/rss/linuxdo/c/develop/4'
curl -s 'http://127.0.0.1:3000/rss/linuxdo/tag/chatgpt'
```

- `latest` defaults to `order=created` (stable creation time); `order=activity` follows the last-reply order. `top` takes `period=daily|weekly|monthly|quarterly|yearly|all` and defaults to `daily`. `hot` takes no parameters.
- A category accepts `{slug}/{id}` from the forum URL (`develop/4`) or the id alone (`/rss/linuxdo/c/4`), which follows the forum's redirect to the canonical slug. A tag takes the tag name.
- 30 items by default, maximum 90 (three RSS pages; category pages carry 25). `refresh=1` forces a read.
- Cached for 15 minutes, `Cache-Control: max-age=900`; the last good list is kept for 24 hours and served with `X-Feedmesh-Degraded: 1` when a read is challenged.
- `link`/`guid` is `https://linux.do/t/topic/<id>`; the body carries the first post as sanitised HTML, the category, author, pinned/closed/archived state and Media RSS images. The item `title` is the topic title. Discourse's reply count and "read the full topic" footer stay in the body; the feed does not expose reply or view counts as fields.
- A malformed reference returns `BAD_REQUEST` (400); a missing category or tag returns `USER_NOT_FOUND` (404); a Cloudflare challenge returns `UPSTREAM_BLOCKED` (502). A challenge pauses every LINUX DO feed for ten minutes instead of retrying.

### `GET /rss/reddit/{sub}`

A subreddit listing, read from the public Atom document (`/r/<sub>/<sort>/.rss`); no account, no OAuth application and no API key. `{sub}` is the subreddit name (`r/` prefix and case accepted); `/rss/reddit/r/{sub}` accepts the name exactly as it is copied from the site, and `.xml` is optional.

```bash
curl -s 'http://127.0.0.1:3000/rss/reddit/programming?limit=5'
curl -s 'http://127.0.0.1:3000/rss/reddit/programming?sort=top&window=week'
curl -s 'http://127.0.0.1:3000/rss/reddit/r/rust.xml'
```

- Listing: `sort` is `hot` (default), `new` or `top`; `window` (`day` by default, `week`, `month`, `year`, `all`) applies to `top` only and is ignored otherwise. Each `(sub, sort, window)` triple is a cache key of its own.
- 20 items by default, maximum 25: one Atom page carries at most 25 entries and the document has no pagination.
- Cached for 10 minutes (`Cache-Control: max-age=600`); a degraded document is sent with `max-age=60`.
- `X-Feedmesh-Source` is `atom` for a real read and `stale` when the last good listing answered; a degraded answer also carries `X-Feedmesh-Degraded: 1`.
- Entry order is the order the document carries: `hot` is a ranking (not a time series), and `new`/`top` are already ordered upstream.
- `link`/`guid` is the submission's comment page (`https://www.reddit.com/r/<sub>/comments/<id>/<slug>/`); the outbound link of a link submission travels in the item body and in the JSON `text` field.
- The document carries no score, comment count, thumbnail or self text. `images` is therefore always empty, and `text` is the outbound link (empty for a self post).
- Channel `title` is `r/<sub> <sort>` (plus ` (<window>)` for `top`), so a reader subscribed to both `hot` and `top` can tell them apart; `description` is the subreddit's public description.
- **Pacing**: one global read slot is shared by every subreddit and sort. At most one upstream request is in flight, two reads are at least 8 seconds apart, and after a reply that reports its quota spent (`x-ratelimit-remaining: 0`) no read is made until that reply's `x-ratelimit-reset` has passed — the measured window on a datacenter address is one read per ~60 seconds. A request that arrives while the slot is busy is answered from the last good listing (degraded) or fails with `UPSTREAM_UNAVAILABLE`; it is never queued behind another read, because a reader would time out first.
- A 429 reply is never retried: its reset header closes the window for every subreddit at once, so one refusal costs exactly one request.
- Read failures and limiter refusals degrade to the last good listing (up to 24 hours old) with `X-Feedmesh-Degraded: 1` and `X-Feedmesh-Source: stale`; with no cached listing the route returns `UPSTREAM_UNAVAILABLE` (504).
- A successful read that comes back with no entries keeps the cached listing instead of blanking the feed.
- An unknown subreddit returns `USER_NOT_FOUND` (404): the site answers such a name with a redirect to its subreddit search rather than a 404, and the client reads that redirect instead of following it (following it would spend a second request in the same quota window). A name that cannot be a subreddit at all (empty, spaces, slashes) returns `BAD_REQUEST` (400).
- Every upstream read is logged (`reddit upstream read`) with the subreddit, sort, status and duration, so the pacing above can be audited from the journal.

---

## JSON endpoints

Every `/api/v1/*` feed endpoint (except the two downloader-specific `/timeline` adapters below) returns the same envelope and item shape. Timestamps are RFC 3339 (UTC); `items` and `images` are always arrays (`[]` when empty, never `null`). Degraded responses carry both `"degraded": true` and the `X-Feedmesh-Degraded: 1` header; providers with multiple upstream paths also set `"source"` and `X-Feedmesh-Source`.

### Unified envelope

```json
{
  "provider": "x",
  "title": "4KAestheticHQ / X",
  "description": "@4KAestheticHQ latest posts (via Nitter instances)",
  "fetched_at": "2026-11-04T06:50:00Z",
  "cached": false,
  "degraded": false,
  "source": "atom",
  "meta": {"handle": "4kaesthetichq"},
  "items": [
    {
      "id": "2117824259859034220",
      "title": "…",
      "author": "4KAestheticHQ",
      "text": "…",
      "html": "…",
      "url": "https://x.com/4KAestheticHQ/status/2117824259859034220",
      "images": ["https://pbs.twimg.com/media/HWQF3-EWQAEkvBh.jpg?name=orig"],
      "video": {
        "url": "https://video.twimg.com/…/vid/avc1/720x1558/….mp4",
        "thumbnail": "https://pbs.twimg.com/amplify_video_thumb/…jpg",
        "duration_ms": 4308,
        "views": 1234
      },
      "created_at": "2026-11-04T06:49:32Z",
      "extra": {
        "author_id": "1507222724757925889",
        "card_image": "https://…",
        "likes": 8,
        "replies": 0,
        "quoted": {
          "id": "2117127236843184565",
          "url": "https://x.com/…/status/2117127236843184565",
          "author": "4KAestheticHQ",
          "author_name": "4K Wallpapers | Aesthetic HQ",
          "text": "…",
          "images": ["https://pbs.twimg.com/media/…jpg?name=orig"]
        }
      }
    }
  ]
}
```

- `source` and `meta` are omitted when unused.
- On items, `author`, `video` and `extra` are omitted when empty or absent.
- `feedmesh fetch <uid> --json` uses the same shape plus `"ok": true` and `"count"`.

### Per-endpoint `provider`, `meta` and `extra`

| Route | `provider` | `meta` | Item `video` / `extra` |
|---|---|---|---|
| `GET /api/v1/feed?uid=<uid>&limit=N` | `weibo` | `{"uid","screen_name"}` | `video.url`; `extra: {"bid","page_url"}` |
| `GET /api/v1/hot?limit=N` | `hot` | — | `extra: {"rank","heat"}` |
| `GET /api/v1/sspai?limit=N&full=1` | `sspai` | — | — |
| `GET /api/v1/v2ex?section=latest\|hot&limit=N` | `v2ex` | `{"section"}` | — |
| `GET /api/v1/smzdm?channel=deals\|post\|haitao&limit=N` | `smzdm` | `{"channel"}` | — (`author` carries the poster/writer when present) |
| `GET /api/v1/smzdm?channel=fenlei&slug=<slug>&limit=N` | `smzdm` | `{"channel":"fenlei","slug"}` | `extra: {"price","slug","date_source"}` (`price` is a number or `null`; `date_source` is `fetched` or `card`) |
| `GET /api/v1/x?handle=<handle>&limit=N` | `x` | `{"handle"}` | `video: {"url","thumbnail","duration_ms","views"}`; `extra: {"author_id","card_image","likes","replies","quoted"}` |
| `GET /api/v1/youtube?ref=<channel>&limit=N` | `youtube` | `{"ref","channel_id"}` | `source`: `atom` \| `browse` \| `stale`; `extra: {"views"}` |
| `GET /api/v1/douyin?user=<sec_uid>&limit=N` | `douyin` | `{"user"}` | — |
| `GET /api/v1/tiktok?user=<handle>&limit=N` | `tiktok` | `{"user"}` | — |
| `GET /api/v1/bilibili?user=<mid>&limit=N` | `bilibili` | `{"user"}` | `extra: {"views"}` |
| `GET /api/v1/telegram?channel=<channel>&limit=N` | `telegram` | `{"channel"}` | `video.thumbnail` (on video posts); `extra: {"views"}` |
| `GET /api/v1/apple?id=<id>&limit=N` | `apple` | `{"id"}` | `video: {"url","mime","bytes","duration_ms"}`; `extra: {"duration"}` (seconds) |
| `GET /api/v1/apple?chart=top&country=<cc>&limit=N` | `apple` | `{"chart","country"}` | — |
| `GET /api/v1/xiaoyuzhou?id=<id>&limit=N` | `xiaoyuzhou` | `{"id"}` | `video: {"url","mime","duration_ms"}`; `extra: {"duration","views"}` |
| `GET /api/v1/trumpstruth?limit=N` | `trumpstruth` | — | `extra: {"post_type","removed","original_url"}` |
| `GET /api/v1/threads?user=<user>&limit=N` | `threads` | `{"user"}` | `extra: {"likes"}` |
| `GET /api/v1/artificialanalysis?board=&creator=&limit=N` | `artificialanalysis` | `{"board","creator"?,"open_weights"?}` | `extra`: rank, metrics and movement against yesterday when available |
| `GET /api/v1/producthunt?feed=&category=&limit=N` | `producthunt` | `{"feed","category"?,"period"?}` | `extra`: optional `website` for launches; `rank`, `comments` and either `votes` or `score` for boards |
| `GET /api/v1/onlyfans?user=<user>&limit=N` | `onlyfans` | `{"user"}` | `extra: {"favorites_count","reactions"?,"media_count","media_locked"}` |
| `GET /api/v1/pornhub?model=<slug>&limit=N` | `pornhub` | `{"model"}` | `video: {"thumbnail","duration_ms","views"}` |
| `GET /api/v1/pinterest?user=<user>&board=<board>&limit=N` | `pinterest` | `{"user","board"?}` | — |
| `GET /api/v1/polymarket?feed=new\|hot\|event\|user` | `polymarket` | `{"feed","tag"?,"slug"?,"address"?}` | `extra: {"volume_24h","liquidity","ends_at"}` (omitted on wallet `user` activity) |
| `GET /api/v1/linuxdo?feed=<kind>&limit=N` | `linuxdo` | `{"feed"}` | `extra: {"category","pinned","closed","archived"}` |
| `GET /api/v1/reddit?sub=<sub>&sort=<sort>&window=<window>&limit=N` | `reddit` | `{"sub","sort","window"}` | `source`: `atom` \| `stale` |

### Provider-specific notes

- **SMZDM**: `channel` defaults to `deals`; `post` is community articles, `haitao` is overseas deals, `fenlei` requires `slug`. `limit` defaults to 20 (max 30). For `fenlei`, `created_at` is the page read time (shared across the cached hour) and `extra.date_source` reports `fetched` or `card`; one upstream read per slug per hour applies.
- **X**: `handle` is required (`@` allowed); `limit` defaults to 20 (max 20). `images` holds only the post's own photos (`?name=orig`); video posters live in `video.thumbnail`, link-card banners in `extra.card_image`, and quoted-post media inside `extra.quoted`. Enrichment (`video.url`, `duration_ms`, `views`, `likes`, `replies`) costs one embed request per post (at most 4 concurrent, 6 s each, 15 s per page) and can be disabled with `--no-x-enrich` / `FEEDMESH_X_ENRICH=0`.
- **YouTube**: `ref` accepts a channel id, `@handle`, or channel URL (`/channel/UC…`, `/@name`, `/c/…`, `/user/…`); `limit` defaults to 15 (max 15). `extra.views` is exact on `atom` and rounded on `browse`.
- **Polymarket**: `feed` defaults to `new`; `tag=` filters `new`/`hot`, `slug=` selects an `event`, `address=` selects wallet `user` activity.
- **LINUX DO**: `feed` defaults to `latest` (`order=created|activity`), `top` (`period=`), `hot`, `category` (`category=<slug>/<id>` or `<id>`), or `tag` (`tag=`); `limit` defaults to 30 (max 90). `meta.feed` echoes the canonical key (e.g. `latest:created`).
- **Reddit**: `sub` accepts names with or without `r/`; `sort` defaults to `hot`, `window` to `day`, `limit` to 20 (max 25). `author` drops the `/u/` prefix; `text` is the outbound link for link posts and empty for self posts.

### Downloader timeline endpoints (dedicated schema)

These two endpoints keep the fixed downloader schema (`aweme_id`, Unix `create_time`, `play_url`, `cover_url`) so an external download tool can consume them without touching a browser or solving a WAF challenge.

#### `GET /api/v1/douyin/timeline?user=<sec_uid>&limit=N`

```json
{"author":"Creator","sec_uid":"MS4w…","fetched_at":"…","source":"douyin",
 "items":[{"aweme_id":"7706127120845719717","desc":"…","author":"Creator","sec_uid":"MS4w…",
           "create_time":1794222538,"duration_ms":93202,"width":1080,"height":1920,
           "is_top":0,"play_url":"https://v3-dy-o.zjcdn.com/…","cover_url":"https://p3-pic.douyinpic.com/…"}]}
```

- `play_url` is a time-limited, watermark-free MP4 address; download it promptly instead of storing it for later.

#### `GET /api/v1/tiktok/timeline?user=<handle>&limit=N`

```json
{"author":"NASA","user":"nasa","fetched_at":"…","source":"tiktok",
 "items":[{"aweme_id":"7708867568920038669","desc":"…","author":"nasa",
           "create_time":1794860611,"duration_ms":63000,"width":720,"height":1280,
           "is_top":0,"play_url":"https://v16-webapp-prime.tiktok.com/…","cover_url":"https://p16-common-sign.tiktokcdn.com/…"}]}
```

- `play_url` is a time-limited, watermark-free MP4 address (highest-bitrate rendition); `is_top` is `1` for a pinned video. Photo posts carry `cover_url` with an empty `play_url`.

---

## Errors

A single envelope, the matching HTTP status code, and the `X-Feedmesh-Code` header (the legacy name `X-Weibo-RSS-Code` is also sent for compatibility):

```json
{"error":{"code":"USER_NOT_FOUND","message":"weibo user 999 not found: no content here yet"}}
```

| code | HTTP |
|---|---|
| `BAD_REQUEST` | 400 (405 for a wrong method, with an `Allow` header) |
| `UNAUTHORIZED` | 401 (missing or wrong Bearer token once `--token` is enabled) |
| `USER_NOT_FOUND` / `LOGIN_REQUIRED` | 404 |
| `UPSTREAM_BLOCKED` | 502 |
| `BREAKER_OPEN` | 503 |
| `NETWORK` / `TIMEOUT` / `UPSTREAM_UNAVAILABLE` | 504 |
| `RATE_LIMITED` | 429 (with `Retry-After`) |

---

## RSS output details

- `description`: HTML wrapped in CDATA. It always carries the body text, images (`<img>` with `width`/`height` and `loading="lazy"`), repost quote blocks `<blockquote>`, and link cards (cover + title + summary + link).
- `content:encoded`: the same HTML as `description`, for readers that prefer the full-text namespace (Inoreader / Feedly / NetNewsWire).
- Media RSS: the first image as `<media:thumbnail>`, every image as `<media:content medium="image">`; Weibo videos additionally emit `<media:content medium="video">` plus `<enclosure type="video/mp4" length="0">`.
- `link` / `guid`: `https://weibo.com/<uid>/<bid>` for Weibo (falling back to `m.weibo.cn/detail/<id>` when bid is missing); the search URL for hot search; the original-site permalink for sspai/V2EX.
- `pubDate`: RFC822.
- Escaping covers `& < > " '`; a `]]>` inside CDATA is split safely and never closes the section early.
- The channel `<title>` / `<link>` / `<description>` are always present (required by RSS 2.0).

### Known limitations

- Weibo video direct links are **signed URLs that expire in about an hour** (`Expires=`); use `page_url` for long-term archiving. The direct link requires `Referer: https://weibo.com/`, and players that omit that header get a 403.
- sspai `full=1` depends on the upstream detail endpoint and takes 3–20 seconds per article; member-only articles return the summary only ("Member-only article; summary shown.").
- V2EX hot comes from page parsing, so it relies on the official API as a fallback whenever the structure changes.

---

## Cache behavior (API view)

| Platform | Cache key | TTL |
|---|---|---|
| Weibo timeline | `timeline:<uid>` | 5 minutes |
| Weibo profile | `profile:<uid>` | 1 hour |
| Weibo long post | `longtext:<uid>:<id>` | 24 hours |
| Weibo domain | `domain:<name>` | 24 hours |
| Weibo hot search | `hot:top` | 5 minutes (last good kept for 1 hour) |
| sspai list | `sspai:list` | 10 minutes |
| sspai article body | `sspai:detail:<id>` | 24 hours |
| V2EX latest/hot | `v2ex:latest` / `v2ex:hot` | 10 minutes |
| SMZDM deals | `smzdm:deals` | 5 minutes |
| SMZDM articles | `smzdm:post` | 10 minutes |
| SMZDM overseas | `smzdm:haitao` | 5 minutes |
| SMZDM category page | `smzdm:fenlei:<slug>` | 60 minutes (also the per-slug upstream budget) |
| SMZDM category failure marker | `smzdm:fenlei:<slug>:retry` | 60 minutes: the rest of the budget window after a failed read |
| X timeline | `x:<handle>` | 40 minutes |
| YouTube uploads | `youtube:feed:<channel_id>` | 10 minutes (last good kept for 24 hours) |
| YouTube handle mapping | `youtube:channel:<ref>` | 24 hours |
| `douyin:user:<sec_uid>` | 10 minutes (last good kept for 6 hours) |
| `tiktok:user:<handle>` | 10 minutes (last good kept for 6 hours) |
| `bilibili:user:<mid>` | 10 minutes (last good kept for 6 hours) |
| Reddit listing | `reddit:list:<sub>:<sort>:<window>` | 10 minutes (last good kept for 24 hours) |
| Telegram channel | `telegram:channel:<name>` | 10 minutes (last good kept for 6 hours) |
| Apple Podcasts show | `apple:show:<id>` | 30 minutes (last good kept for 6 hours) |
| Apple Podcasts chart | `apple:chart:<country>` | 30 minutes (last good kept for 6 hours) |
| Xiaoyuzhou show | `xiaoyuzhou:show:<id>` | 30 minutes (last good kept for 6 hours) |
| Trump's Truth | `trumpstruth:latest` | 10 minutes (last good kept for 6 hours) |
| Artificial Analysis | `artificialanalysis:<source>` | 6 hours, shared by boards using the same dataset |
| Product Hunt | `producthunt:<feed>:<category>:<period>` | 15 minutes (same key only, last good kept for 6 hours) |
| OnlyFans text posts | `onlyfans:user:<user>` | 15 minutes (last good kept for 6 hours) |
| Threads profile | `threads:user:<user>` | 10 minutes (last good kept for 6 hours) |
| LINUX DO feed | `linuxdo:feed:<kind>:<params>` | 15 minutes (last good kept for 24 hours) |
| Pinterest profile / board | `pinterest:user:<user>` / `pinterest:board:<user>/<board>` | 10 minutes (last good kept for 6 hours) |
| Polymarket event list | `polymarket:events:<order>:<tag>` | 10 minutes (last good kept for 6 hours) |
| Polymarket single event | `polymarket:event:<slug>` | 5 minutes (last good kept for 6 hours) |
| Polymarket wallet activity | `polymarket:activity:<address>` | 5 minutes (last good kept for 6 hours) |

- **Last good copy**: every entry is stored for at least 6 hours (a provider whose freshness TTL is longer keeps it longer; the hot-search ranking keeps its copy for one hour); the TTL above only decides when the entry stops counting as *fresh*. When an upstream read fails, the last stored value inside that window is served with a normal 200, `X-Feedmesh-Degraded: 1` and `Cache-Control: max-age=60`, so a reader keeps polling instead of marking the feed broken; the next successful read replaces it, and a key that just failed is not retried for 60 seconds (the last good copy is served straight away instead). Every JSON response carries a `degraded` field that is true when that copy is served. A list served this way may be narrower than the requested `limit` (it has whatever width the last good entry had). With nothing cached the route still returns `UPSTREAM_UNAVAILABLE` (504). This covers the Weibo timeline, profile, hot search, sspai, V2EX, SMZDM (including category pages), X, YouTube, Douyin, TikTok, Bilibili, Telegram, Pinterest, Polymarket, LINUX DO, Reddit, Apple Podcasts, Xiaoyuzhou and Trump's Truth.
- `refresh=1` skips reading the stale value and overwrites the cache on write-back; to keep the cache width it reads the width of the old entry. Both the RSS and the JSON endpoints support it.
- Cache entries record their width from the `limit` of the request, and neither a normal request nor `refresh=1` truncates a wider cache with a smaller `limit` (the entry is widened by fetching upstream as needed).
- Cache directory: `--cache-dir` / `FEEDMESH_CACHE`, default `~/.cache/feedmesh`; one JSON file per key, written atomically. The directory mode is 0700 and the file mode 0600; expired entries are cleaned at startup. `cache purge --all` deletes only entries it can verify were written by feedmesh (it checks the `key` inside the entry against the file name) and leaves other `.json` files in the same directory alone.

Implementation details (concurrency, circuit breaking, retries) are in [ARCHITECTURE.md](ARCHITECTURE.md).