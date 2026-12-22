package feed

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yilong-musk/feedmesh/internal/apperr"
	"github.com/yilong-musk/feedmesh/internal/apple"
	"github.com/yilong-musk/feedmesh/internal/artificialanalysis"
	"github.com/yilong-musk/feedmesh/internal/bilibili"
	"github.com/yilong-musk/feedmesh/internal/cache"
	"github.com/yilong-musk/feedmesh/internal/cachekey"
	"github.com/yilong-musk/feedmesh/internal/douban"
	"github.com/yilong-musk/feedmesh/internal/douyin"
	"github.com/yilong-musk/feedmesh/internal/f1"
	"github.com/yilong-musk/feedmesh/internal/github"
	"github.com/yilong-musk/feedmesh/internal/guard"
	"github.com/yilong-musk/feedmesh/internal/imdb"
	"github.com/yilong-musk/feedmesh/internal/letterboxd"
	"github.com/yilong-musk/feedmesh/internal/linuxdo"
	"github.com/yilong-musk/feedmesh/internal/logx"
	"github.com/yilong-musk/feedmesh/internal/metacritic"
	"github.com/yilong-musk/feedmesh/internal/onlyfans"
	"github.com/yilong-musk/feedmesh/internal/pinterest"
	"github.com/yilong-musk/feedmesh/internal/polymarket"
	"github.com/yilong-musk/feedmesh/internal/producthunt"
	"github.com/yilong-musk/feedmesh/internal/reddit"
	"github.com/yilong-musk/feedmesh/internal/rottentomatoes"
	"github.com/yilong-musk/feedmesh/internal/smzdm"
	"github.com/yilong-musk/feedmesh/internal/sspai"
	"github.com/yilong-musk/feedmesh/internal/steam"
	"github.com/yilong-musk/feedmesh/internal/telegram"
	"github.com/yilong-musk/feedmesh/internal/tiktok"
	"github.com/yilong-musk/feedmesh/internal/v2ex"
	"github.com/yilong-musk/feedmesh/internal/weibo"
	"github.com/yilong-musk/feedmesh/internal/xiaoyuzhou"
	"github.com/yilong-musk/feedmesh/internal/xnitter"
	"github.com/yilong-musk/feedmesh/internal/youtube"
)

// Limits and cache lifetimes.
const (
	// DefaultLimit is the number of posts returned when the caller is silent.
	DefaultLimit = 10
	// MaxLimit is the weibo container page size: one getIndex call cannot
	// return more than ten posts.
	MaxLimit = 10
)

// TTLs configures per-kind cache lifetimes.
type TTLs struct {
	Profile  time.Duration
	Timeline time.Duration
	LongText time.Duration
	Domain   time.Duration
}

// DefaultTTLs returns the shipped cache policy.
func DefaultTTLs() TTLs {
	return TTLs{
		Profile:  time.Hour,
		Timeline: 5 * time.Minute,
		LongText: 24 * time.Hour,
		Domain:   24 * time.Hour,
	}
}

// DouyinTimeline is the timeline provider the Douyin feed needs; tests
// substitute their own implementation.
type DouyinTimeline interface {
	Timeline(ctx context.Context, secUID string, limit int) (*douyin.Timeline, error)
}

// TikTokTimeline is the timeline provider the TikTok feed needs; tests
// substitute their own implementation.
type TikTokTimeline interface {
	Timeline(ctx context.Context, user string, limit int) (*tiktok.Timeline, error)
}

// BilibiliTimeline is the timeline provider the Bilibili feed needs; tests
// substitute their own implementation.
type BilibiliTimeline interface {
	Timeline(ctx context.Context, mid string, limit int) (*bilibili.Timeline, error)
}

// TelegramChannel is the channel provider the Telegram feed needs; tests
// substitute their own implementation.
type TelegramChannel interface {
	Fetch(ctx context.Context, channel string, limit int) (*telegram.Channel, error)
}

// LinuxDoFeed is the provider the LINUX DO feed needs; tests substitute their
// own implementation.
type LinuxDoFeed interface {
	Fetch(ctx context.Context, ref linuxdo.Ref, limit int) (*linuxdo.Feed, error)
	Budget() time.Duration
}

// AppleCatalog is the provider the Apple Podcasts feeds need; tests substitute
// their own implementation.
type AppleCatalog interface {
	Episodes(ctx context.Context, id string, limit int) (*apple.Show, error)
	Chart(ctx context.Context, country string, limit int) (*apple.Chart, error)
}

// XiaoyuzhouCatalog is the provider the Xiaoyuzhou feed needs; tests substitute
// their own implementation.
type XiaoyuzhouCatalog interface {
	Episodes(ctx context.Context, id string, limit int) (*xiaoyuzhou.Show, error)
}

// Service coordinates the upstream client and the on-disk cache.
// Clients bundles the upstream providers a Service can serve.
type Clients struct {
	Weibo          *weibo.Client
	Sspai          *sspai.Client
	V2ex           *v2ex.Client
	X              *xnitter.Client
	Smzdm          *smzdm.Client
	Youtube        *youtube.Client
	Reddit         *reddit.Client
	Douyin         DouyinTimeline
	TikTok         TikTokTimeline
	Bilibili       BilibiliTimeline
	Telegram       TelegramChannel
	LinuxDo        LinuxDoFeed
	Pinterest      *pinterest.Client
	Polymarket     *polymarket.Client
	Apple          AppleCatalog
	Xiaoyuzhou     XiaoyuzhouCatalog
	TrumpTruth     TrumpTruthFeed
	Threads        ThreadsProfile
	Pornhub        PornhubModel
	GitHub         *github.Client
	Letterboxd     *letterboxd.Client
	Metacritic     *metacritic.Client
	RottenTomatoes *rottentomatoes.Client
	IMDb           *imdb.Client
	Douban         *douban.Client
	Steam          *steam.Client
	F1             *f1.Client
	OnlyFans       *onlyfans.Client
	ProductHunt    *producthunt.Client

	ArtificialAnalysis *artificialanalysis.Client
}

type Service struct {
	clients Clients
	cache   *cache.Cache
	log     *logx.Logger
	group   *guard.Group
	ttls    TTLs
	now     func() time.Time

	listMu    sync.Mutex
	listLocks map[string]*keyedMutex

	// fenleiMu serialises category-page reads across slugs: the upstream budget
	// is one page per hour per slug and the site only tolerates one connection
	// at a time, so two slugs never run concurrently.
	fenleiMu sync.Mutex

	// failMu guards failedAt, the per-key cool-off that keeps a failing
	// upstream from being retried on every poll.
	failMu   sync.Mutex
	failedAt map[string]time.Time
}

// keyedMutex serialises cache reads and writes for one list key. Locks are
// reference counted so the map does not grow with every account ever requested.
// The lock is a one-slot channel rather than a sync.Mutex so a waiter can give
// up when its own request ends: a cold read (a browser warm-up, a retry chain)
// can hold the key for tens of seconds.
type keyedMutex struct {
	slot chan struct{}
	refs int
}

// lockListKey blocks until the caller owns the lock for key, or ctx ends, and
// returns the matching unlock function.
func (s *Service) lockListKey(ctx context.Context, key string) (func(), error) {
	s.listMu.Lock()
	if s.listLocks == nil {
		s.listLocks = make(map[string]*keyedMutex)
	}
	lock := s.listLocks[key]
	if lock == nil {
		lock = &keyedMutex{slot: make(chan struct{}, 1)}
		s.listLocks[key] = lock
	}
	lock.refs++
	s.listMu.Unlock()

	release := func() {
		s.listMu.Lock()
		lock.refs--
		if lock.refs == 0 && s.listLocks[key] == lock {
			delete(s.listLocks, key)
		}
		s.listMu.Unlock()
	}

	select {
	case lock.slot <- struct{}{}:
	case <-ctx.Done():
		release()
		return nil, ctx.Err()
	}
	return func() {
		<-lock.slot
		release()
	}, nil
}

// detach returns a context for an upstream read that is shared with other
// callers (single-flight, or a list key they are queued on). It keeps ctx's
// values and deadline but not its cancellation: the read must not fail for
// everybody because the one reader that started it disconnected.
func detach(ctx context.Context) (context.Context, context.CancelFunc) {
	base := context.WithoutCancel(ctx)
	if deadline, ok := ctx.Deadline(); ok {
		return context.WithDeadline(base, deadline)
	}
	return context.WithCancel(base)
}

// callerGone reports whether err is only the caller's own context ending. That
// is not an upstream failure: it must not start the failure cool-off.
func callerGone(ctx context.Context, err error) bool {
	cerr := ctx.Err()
	return cerr != nil && errors.Is(err, cerr)
}

// NewService wires a Service.
func NewService(clients Clients, c *cache.Cache, log *logx.Logger, ttls TTLs) *Service {
	if log == nil {
		log = logx.Discard()
	}
	if ttls == (TTLs{}) {
		ttls = DefaultTTLs()
	}
	return &Service{
		clients: clients,
		cache:   c,
		log:     log,
		group:   guard.NewGroup(),
		ttls:    ttls,
		now:     time.Now,
	}
}

// ResolveUID accepts either a numeric uid or a vanity domain and returns a uid.
// refresh bypasses the domain->uid cache so "--refresh" is honest end to end.
func (s *Service) ResolveUID(ctx context.Context, target string, refresh bool) (string, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return "", &apperr.Error{Code: apperr.CodeBadRequest, Message: "uid or domain is required"}
	}
	if err := weibo.ValidateUID(target); err == nil {
		return target, nil
	}
	if err := weibo.ValidateDomain(target); err != nil {
		return "", err
	}
	uid, err := s.resolveDomain(ctx, target, refresh)
	if err != nil {
		return "", err
	}
	return uid, nil
}

func (s *Service) resolveDomain(ctx context.Context, domain string, refresh bool) (string, error) {
	uid, _, _, err := fetchCached(ctx, s, cachekey.Domain.Key(strings.ToLower(domain)), s.ttls.Domain, refresh,
		func(ctx context.Context) (string, error) { return s.clients.Weibo.ResolveDomain(ctx, domain) })
	return uid, err
}

// GetFeed builds a feed. refresh bypasses the cache (and overwrites it).
func (s *Service) GetFeed(ctx context.Context, uid string, limit int, refresh bool) (*Feed, error) {
	uid = strings.TrimSpace(uid)
	if err := weibo.ValidateUID(uid); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = DefaultLimit
	}
	if limit > MaxLimit {
		limit = MaxLimit
	}

	profile, profileHit, profileDegraded, err := fetchCached(ctx, s, cachekey.Profile.Key(uid), s.ttls.Profile, refresh,
		func(ctx context.Context) (*weibo.Profile, error) { return s.clients.Weibo.Profile(ctx, uid) })
	if err != nil {
		return nil, err
	}

	timeline, timelineHit, timelineDegraded, err := fetchCached(ctx, s, cachekey.Timeline.Key(uid), s.ttls.Timeline, refresh,
		func(ctx context.Context) (*weibo.Timeline, error) {
			return s.clients.Weibo.Timeline(ctx, uid, profile.ContainerID, 0)
		})
	if err != nil {
		return nil, err
	}

	posts := timeline.Items
	if len(posts) > limit {
		posts = posts[:limit]
	}
	// A timeline returned by single-flight is shared with every waiter. Hydrate
	// mutates MBlog.Text, so copy the selected posts before filling in long text.
	posts = cloneTimeline(posts)

	f := &Feed{
		Language:    langZhCN,
		UID:         uid,
		ScreenName:  profile.ScreenName,
		Description: profile.Description,
		FetchedAt:   s.now().UTC(),
		Cached:      profileHit && timelineHit,
		Degraded:    timelineDegraded || profileDegraded,
		Items:       make([]Item, 0, len(posts)),
	}
	for _, m := range posts {
		s.hydrate(ctx, uid, m, refresh, 0)
		f.Items = append(f.Items, s.toItem(uid, m))
	}
	return f, nil
}

// cloneTimeline copies the posts and the quoted-retweet chain so a caller can
// mutate the result (long-text hydration) without touching a timeline shared
// by concurrent single-flight waiters.
func cloneTimeline(items []*weibo.MBlog) []*weibo.MBlog {
	out := make([]*weibo.MBlog, len(items))
	for i, m := range items {
		out[i] = cloneMBlog(m)
	}
	return out
}

func cloneMBlog(m *weibo.MBlog) *weibo.MBlog {
	if m == nil {
		return nil
	}
	c := *m
	if m.Pics != nil {
		c.Pics = append([]weibo.Pic(nil), m.Pics...)
	}
	if m.User != nil {
		u := *m.User
		c.User = &u
	}
	if m.PageInfo != nil {
		p := *m.PageInfo
		c.PageInfo = &p
	}
	c.Retweeted = cloneMBlog(m.Retweeted)
	return &c
}

// hydrate fills in full text for long posts, recursing into the quoted retweet.
// Long-text failures are tolerated: the truncated text is still usable.
func (s *Service) hydrate(ctx context.Context, uid string, m *weibo.MBlog, refresh bool, depth int) {
	if m == nil || depth > 1 {
		return
	}
	if m.IsLongText {
		id := m.IDString()
		if id != "" {
			// Include the timeline owner so `cache purge --uid` can remove
			// long-text bodies even after the timeline entry has expired.
			key := cachekey.LongText.Key(uid, id)
			text, _, _, err := fetchCached(ctx, s, key, s.ttls.LongText, refresh,
				func(ctx context.Context) (string, error) { return s.clients.Weibo.LongText(ctx, id) })
			switch {
			case err == nil && strings.TrimSpace(text) != "":
				m.Text = text
			case err != nil:
				fallback, fbErr := s.clients.Weibo.StatusText(ctx, id)
				if fbErr == nil && strings.TrimSpace(fallback) != "" {
					m.Text = fallback
				} else {
					s.log.Warn("long text unavailable, keeping truncated text",
						"id", id, "error", err.Error(), "fallback_error", errorString(fbErr))
				}
			}
		}
	}
	s.hydrate(ctx, uid, m.Retweeted, refresh, depth+1)
}

// WeiboExtra carries Weibo-specific item fields.
type WeiboExtra struct {
	BID     string `json:"bid,omitempty"`
	PageURL string `json:"page_url,omitempty"`
}

func (s *Service) toItem(uid string, m *weibo.MBlog) Item {
	created, ok := ParseCreatedAt(m.CreatedAt)
	if !ok {
		created = s.now().UTC()
		s.log.Debug("unparsable created_at", "id", m.IDString(), "raw", m.CreatedAt)
	}
	it := Item{
		ID:        m.IDString(),
		CreatedAt: created.UTC(),
		Text:      HTMLToText(m.Text),
		HTML:      BuildDescription(m),
		URL:       safeURLString(ItemURL(uid, m)),
		Images:    []string{},
	}
	for _, p := range m.Pics {
		if u := safeURLString(p.BestURL()); u != "" {
			it.Images = append(it.Images, u)
		}
	}
	var pageURL string
	if pi := m.PageInfo; pi != nil {
		if pi.IsVideo() {
			if u := safeURLString(pi.BestVideoURL()); u != "" {
				it.Video = &Video{URL: u}
			}
		}
		pageURL = safeURLString(pi.Link())
	}
	if m.BID != "" || pageURL != "" {
		it.Extra = &WeiboExtra{BID: m.BID, PageURL: pageURL}
	}
	it.Title = ItemTitle(m.StatusTitle, it.Text)
	return it
}

// ItemURL builds the canonical permalink for a post. weibo.com permalinks need
// the base-62 bid; without one we fall back to the detail page.
func ItemURL(uid string, m *weibo.MBlog) string {
	if m == nil {
		return ""
	}
	if bid := m.BID; bid != "" && !strings.ContainsAny(bid, "/ ") {
		return fmt.Sprintf("https://weibo.com/%s/%s", uid, bid)
	}
	if id := m.IDString(); id != "" {
		return "https://m.weibo.cn/detail/" + id
	}
	return ""
}

// createdLayouts covers weibo's "Fri Oct 23 14:30:04 +0800 2026" timestamp.
var createdLayouts = []string{
	"Mon Jan _2 15:04:05 -0700 2006",
	"Mon Jan 02 15:04:05 -0700 2006",
	time.RFC1123Z,
}

// ParseCreatedAt parses a weibo created_at string.
func ParseCreatedAt(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	for _, layout := range createdLayouts {
		if t, err := time.Parse(layout, raw); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// fetchCached reads through the cache, collapsing concurrent identical fetches.
//
// fn receives a context detached from the caller's cancellation (see detach),
// because its result is shared with every caller that joined the flight.
func fetchCached[T any](ctx context.Context, s *Service, key string, ttl time.Duration, refresh bool,
	fn func(ctx context.Context) (T, error)) (T, bool, bool, error) {

	if !refresh {
		if v, ok := s.readFresh[T](key, ttl); ok {
			return v, true, false, nil
		}
		// A key that failed within the cool-off is answered from its last good
		// entry without another attempt: the retry chain is the expensive part
		// and repeating it on every poll only keeps the upstream down.
		if s.coolingDown(key) {
			if stale, ok := s.readStale[T](key, ttl); ok {
				s.log.Warn("upstream read is cooling down after a failure, serving the last good entry", "key", key)
				return stale, false, true, nil
			}
		}
	}

	var zero T
	value, err, _ := guard.Do(ctx, s.group, key, func() (T, error) {
		if !refresh {
			if v, ok := s.readFresh[T](key, ttl); ok {
				return v, nil
			}
		}
		fctx, cancel := detach(ctx)
		defer cancel()
		val, ferr := fn(fctx)
		if ferr != nil {
			return zero, ferr
		}
		if s.cache != nil {
			// Stored for the stale window so a later failure can still serve
			// this value; freshness is decided by readFresh from the stored time.
			if cerr := s.cache.Set(key, val, staleWindowFor(key, ttl)); cerr != nil {
				s.log.Warn("cache write failed", "key", key, "error", cerr.Error())
			}
		}
		return val, nil
	})
	if err != nil {
		if callerGone(ctx, err) {
			return zero, false, false, err
		}
		s.noteFailure(key)
		// Upstream failed: a stale value beats an error, because a reader that
		// gets 5xx treats the feed as broken and may stop polling.
		if stale, ok := s.readStale[T](key, ttl); ok {
			s.log.Warn("upstream read failed, serving the last good entry",
				"key", key, "error", err.Error())
			return stale, false, true, nil
		}
		return zero, false, false, err
	}
	s.noteSuccess(key)
	return value, false, false, nil
}

// cachedList is the on-disk shape of a paginated list. Want records how many
// entries the fetch asked upstream for, so a short list reads as "upstream had
// nothing more" instead of "somebody asked for fewer".
type cachedList[T any] struct {
	Items []T `json:"items"`
	Want  int `json:"want"`
	// FetchedAt is when the upstream read that produced Items finished. The
	// list answers reads for the whole TTL, so a caller served from the cache
	// must still report that instant: taking the request time instead would
	// re-stamp the same batch as new on every poll.
	FetchedAt time.Time `json:"fetched_at,omitempty"`
}

// maxListFetchWidth is the largest list width any provider exposes today
// (LINUX DO, three RSS pages). It caps the width carried over from an old cache
// entry so a forged or legacy value cannot make a refresh fetch an unbounded
// list.
const maxListFetchWidth = 90

// covers reports whether the entry can answer a request for n entries.
func (c cachedList[T]) covers(n int) bool {
	return c.Want >= n || len(c.Items) >= n
}

// readCachedEntry returns the entry for key without checking its width or age
// (the entry itself expires after the stale window).
func readCachedEntry[T any](s *Service, key string) (cachedList[T], bool) {
	if s.cache == nil {
		return cachedList[T]{}, false
	}
	var e cachedList[T]
	if hit, _, err := s.cache.Get(key, &e); err == nil && hit {
		return e, true
	}
	return cachedList[T]{}, false
}

// readCachedList returns the entry for key when it is still fresh and can
// satisfy want.
func readCachedList[T any](s *Service, key string, want int, ttl time.Duration) (cachedList[T], bool) {
	e, storedAt, ok := readCachedEntryAt[T](s, key)
	if !ok || !e.covers(want) || s.now().Sub(storedAt) > ttl {
		return cachedList[T]{}, false
	}
	return e, true
}

// readCachedListStale returns the stored list within the stale window,
// whatever its freshness TTL was. It is the last-good path a failed read falls
// back to; the list may be narrower than the caller asked for.
func readCachedListStale[T any](s *Service, key string, ttl time.Duration) (cachedList[T], bool) {
	e, storedAt, ok := readCachedEntryAt[T](s, key)
	if !ok || len(e.Items) == 0 || s.now().Sub(storedAt) > staleWindowFor(key, ttl) {
		return cachedList[T]{}, false
	}
	return e, true
}

// readCachedEntryAt is readCachedEntry plus the time the entry was stored.
func readCachedEntryAt[T any](s *Service, key string) (cachedList[T], time.Time, bool) {
	if s.cache == nil {
		return cachedList[T]{}, time.Time{}, false
	}
	var e cachedList[T]
	hit, storedAt, err := s.cache.Get(key, &e)
	if err != nil || !hit {
		return cachedList[T]{}, time.Time{}, false
	}
	return e, storedAt, true
}

// fetchCachedList reads a paginated list through the cache and returns the
// entry, whose Items hold at least want entries, or as many as upstream has.
//
// The entry remembers the width it was fetched at (Want), so one small request
// cannot truncate every larger request for the whole TTL: a wider request
// fetches again and widens the entry. FetchedAt records when the upstream read
// finished, so a cache hit reports the read time, not the request time.
func fetchCachedList[T any](ctx context.Context, s *Service, key string, ttl time.Duration, refresh bool, want int,
	fn func(ctx context.Context, n int) ([]T, error)) (cachedList[T], bool, bool, error) {

	if want < 1 {
		want = 1
	}
	// Cache read/widen/write must be atomic per key. With only single-flight
	// keyed by width, a narrow and a wide request could both miss and then write
	// in the wrong order, truncating the wider entry; refresh must merge too.
	unlock, err := s.lockListKey(ctx, key)
	if err != nil {
		return cachedList[T]{}, false, false, err
	}
	defer unlock()

	if refresh {
		// Refresh deliberately bypasses the old values, but keep the cache at
		// least as wide as the entry being replaced. Otherwise a small-limit
		// refresh would truncate a wider cache that another reader just warmed.
		// The caller still only sees its requested limit; every item in the
		// refreshed range comes from upstream.
		if prev, ok := readCachedEntry[T](s, key); ok {
			width := prev.Want
			if len(prev.Items) > width {
				width = len(prev.Items)
			}
			if width > want {
				want = width
				if want > maxListFetchWidth {
					want = maxListFetchWidth
				}
			}
		}
	}
	if !refresh {
		if e, ok := readCachedList[T](s, key, want, ttl); ok {
			return e, true, false, nil
		}
		// Same cool-off as fetchCached: a failing key is answered from its
		// last good list instead of buying the same failure again.
		if s.coolingDown(key) {
			if stale, ok := readCachedListStale[T](s, key, ttl); ok {
				s.log.Warn("upstream read is cooling down after a failure, serving the last good list", "key", key)
				return stale, false, true, nil
			}
		}
	}

	// Different widths get their own flight: a narrow request must never
	// answer (and so silently truncate) a wide one that joins it.
	flight := key + "#" + strconv.Itoa(want)
	e, err, _ := guard.Do(ctx, s.group, flight, func() (cachedList[T], error) {
		if !refresh {
			if cached, ok := readCachedList[T](s, key, want, ttl); ok {
				return cached, nil
			}
		}
		fctx, cancel := detach(ctx)
		defer cancel()
		items, ferr := fn(fctx, want)
		if ferr != nil {
			return cachedList[T]{}, ferr
		}
		// The read time is captured after the fetch returns: it is when the
		// page was actually read, and the same instant everyone served from
		// this entry will report.
		cur := cachedList[T]{Items: items, Want: want, FetchedAt: s.now().UTC()}
		// Another request may have just stored a wider list; keep the widest.
		// An explicit refresh must not be discarded in favour of the old entry:
		// the caller asked for fresh upstream data and we just fetched it.
		if !refresh {
			if prev, ok := readCachedList[T](s, key, want, ttl); ok && len(prev.Items) > len(cur.Items) {
				return prev, nil
			}
		}
		if s.cache != nil {
			// Stored for the stale window, not the freshness TTL: the last good
			// list has to outlive the moment it stops being fresh.
			if cerr := s.cache.Set(key, cur, staleWindowFor(key, ttl)); cerr != nil {
				s.log.Warn("cache write failed", "key", key, "error", cerr.Error())
			}
		}
		return cur, nil
	})
	if err != nil {
		if callerGone(ctx, err) {
			return cachedList[T]{}, false, false, err
		}
		s.noteFailure(key)
		// Upstream refused or timed out: a list up to staleWindow old beats an
		// error, because a reader that gets 5xx treats the feed as broken.
		if stale, ok := readCachedListStale[T](s, key, ttl); ok {
			s.log.Warn("upstream read failed, serving the last good list",
				"key", key, "error", err.Error())
			return stale, false, true, nil
		}
		return cachedList[T]{}, false, false, err
	}
	s.noteSuccess(key)
	return e, false, false, nil
}
