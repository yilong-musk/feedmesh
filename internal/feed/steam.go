package feed

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/yilong-musk/feedmesh/internal/apperr"
	"github.com/yilong-musk/feedmesh/internal/cachekey"
	"github.com/yilong-musk/feedmesh/internal/guard"
	"github.com/yilong-musk/feedmesh/internal/steam"
)

// Steam feeds cover game news, store specials, new releases and the current
// player count. The store and Web APIs answer anonymously; only the review API
// is gone (appreviews redirects to the store front page).
const (
	// DefaultSteamLimit is the number of items returned when the caller is
	// silent.
	DefaultSteamLimit = 20
	// MaxSteamLimit is the widest page this provider serves.
	MaxSteamLimit = 100

	steamNewsTTL      = 10 * time.Minute
	steamFeaturedTTL  = 30 * time.Minute
	steamPlayersTTL   = 30 * time.Minute
	steamPlayerGap    = 6 * time.Hour
	steamPlayerEvents = 50
	steamPlayerTTL    = 7 * 24 * time.Hour
)

// SteamNewsTTL is the cache lifetime of one app's news feed.
func SteamNewsTTL() time.Duration { return steamNewsTTL }

// SteamFeaturedTTL is the cache lifetime of the store categories.
func SteamFeaturedTTL() time.Duration { return steamFeaturedTTL }

// SteamPlayersTTL is the cache lifetime of one player-count read.
func SteamPlayersTTL() time.Duration { return steamPlayersTTL }

// steamNewsKind is one supported store category.
type steamNewsKind string

// Supported store categories.
const (
	steamKindSpecials   steamNewsKind = "specials"
	steamKindNew        steamNewsKind = "new_releases"
	steamKindTop        steamNewsKind = "top_sellers"
	steamKindComingSoon steamNewsKind = "coming_soon"
)

// normalizeSteamKind validates a category name.
func normalizeSteamKind(raw string) (steamNewsKind, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "specials", "special", "deals", "discounts":
		return steamKindSpecials, nil
	case "new", "new-releases", "new_releases", "newreleases", "releases":
		return steamKindNew, nil
	case "top", "top-sellers", "top_sellers", "topsellers", "best", "bestsellers":
		return steamKindTop, nil
	case "coming", "coming-soon", "coming_soon", "upcoming":
		return steamKindComingSoon, nil
	default:
		return "", fmt.Errorf("steam: unknown category %q", raw)
	}
}

// steamKindLabel is the human label of one category.
func steamKindLabel(k steamNewsKind) string {
	switch k {
	case steamKindNew:
		return "new releases"
	case steamKindTop:
		return "top sellers"
	case steamKindComingSoon:
		return "coming soon"
	default:
		return "specials"
	}
}

// steamNewsExtra is the provider-specific item metadata for news.
type steamNewsExtra struct {
	AppID     string `json:"appid"`
	GID       string `json:"gid,omitempty"`
	FeedLabel string `json:"feedlabel,omitempty"`
	Author    string `json:"author,omitempty"`
}

// steamStoreExtra is the provider-specific item metadata for store items.
type steamStoreExtra struct {
	AppID           int    `json:"appid"`
	DiscountPercent int    `json:"discount_percent,omitempty"`
	OriginalPrice   int    `json:"original_price,omitempty"`
	FinalPrice      int    `json:"final_price,omitempty"`
	Currency        string `json:"currency,omitempty"`
	ExpiresAt       string `json:"expires_at,omitempty"`
}

// steamPlayerExtra is the provider-specific item metadata for a player count.
type steamPlayerExtra struct {
	AppID       string `json:"appid"`
	Players     int    `json:"players"`
	PrevPlayers int    `json:"prev_players,omitempty"`
	Baseline    bool   `json:"baseline,omitempty"`
}

// steamNewsResult is one cached news read.
type steamNewsResult struct {
	App       steam.App
	Items     []steam.NewsItem
	FetchedAt time.Time
}

// steamFeaturedResult is one cached store front-page read.
type steamFeaturedResult struct {
	Featured  steam.Featured
	FetchedAt time.Time
}

// steamPlayersSnapshot is the last player-count read.
type steamPlayersSnapshot struct {
	AppID     string    `json:"appid"`
	AppName   string    `json:"app_name"`
	Count     int       `json:"count"`
	CheckedAt time.Time `json:"checked_at"`
}

// steamPlayerEvent is one recorded player-count point.
type steamPlayerEvent struct {
	At       time.Time `json:"at"`
	Count    int       `json:"count"`
	Prev     int       `json:"prev,omitempty"`
	Baseline bool      `json:"baseline,omitempty"`
}

// GetSteamNews builds one app's news feed.
func (s *Service) GetSteamNews(ctx context.Context, appidRaw string, limit int, refresh bool) (*Feed, error) {
	if s.clients.Steam == nil {
		return nil, &apperr.Error{Code: apperr.CodeInternal, Message: "steam provider is not configured"}
	}
	appid, err := steam.NormalizeAppID(appidRaw)
	if err != nil {
		return nil, steamError(err, appidRaw)
	}
	if limit <= 0 {
		limit = DefaultSteamLimit
	}
	if limit > MaxSteamLimit {
		limit = MaxSteamLimit
	}

	key := cachekey.Steam.Key("news", appid)
	res, cached, degraded, err := fetchCached(ctx, s, key, steamNewsTTL, refresh,
		func(ctx context.Context) (*steamNewsResult, error) {
			app, err := s.clients.Steam.App(ctx, appid)
			if err != nil {
				return nil, err
			}
			// Read the widest page so a narrow first request cannot pin the
			// cache at that width.
			items, err := s.clients.Steam.News(ctx, appid, steam.MaxNewsCount, 1200)
			if err != nil {
				return nil, err
			}
			return &steamNewsResult{App: *app, Items: items, FetchedAt: time.Now().UTC()}, nil
		})
	if err != nil {
		return nil, steamError(err, appid)
	}
	return steamNewsFeed(res, limit, cached, degraded), nil
}

// GetSteamFeatured builds one store category feed.
func (s *Service) GetSteamFeatured(ctx context.Context, kindRaw string, limit int, refresh bool) (*Feed, error) {
	if s.clients.Steam == nil {
		return nil, &apperr.Error{Code: apperr.CodeInternal, Message: "steam provider is not configured"}
	}
	kind, err := normalizeSteamKind(kindRaw)
	if err != nil {
		return nil, &apperr.Error{Code: apperr.CodeBadRequest, Message: err.Error(), Err: err}
	}
	if limit <= 0 {
		limit = DefaultSteamLimit
	}
	if limit > MaxSteamLimit {
		limit = MaxSteamLimit
	}

	key := cachekey.Steam.Key("featured")
	res, cached, degraded, err := fetchCached(ctx, s, key, steamFeaturedTTL, refresh,
		func(ctx context.Context) (*steamFeaturedResult, error) {
			f, err := s.clients.Steam.Featured(ctx)
			if err != nil {
				return nil, err
			}
			return &steamFeaturedResult{Featured: *f, FetchedAt: time.Now().UTC()}, nil
		})
	if err != nil {
		return nil, steamError(err, string(kind))
	}
	return steamFeaturedFeed(res, kind, limit, cached, degraded), nil
}

// GetSteamPlayers builds one app's player-count history feed.
func (s *Service) GetSteamPlayers(ctx context.Context, appidRaw string, limit int, refresh bool) (*Feed, error) {
	if s.clients.Steam == nil {
		return nil, &apperr.Error{Code: apperr.CodeInternal, Message: "steam provider is not configured"}
	}
	appid, err := steam.NormalizeAppID(appidRaw)
	if err != nil {
		return nil, steamError(err, appidRaw)
	}
	if limit <= 0 {
		limit = DefaultSteamLimit
	}
	if limit > MaxSteamLimit {
		limit = MaxSteamLimit
	}

	snapKey := cachekey.Steam.Key("players", appid)
	eventsKey := cachekey.Steam.Key("players", appid, "events")

	var snap steamPlayersSnapshot
	hit, storedAt, _ := s.cache.Get(snapKey, &snap)
	if refresh || !hit || time.Since(storedAt) > steamPlayersTTL {
		_, rerr, _ := guard.Do(ctx, s.group, snapKey, func() (struct{}, error) {
			return struct{}{}, s.refreshSteamPlayers(ctx, appid, snapKey, eventsKey)
		})
		if rerr != nil {
			var events []steamPlayerEvent
			evHit, _, _ := s.cache.Get(eventsKey, &events)
			if !evHit || len(events) == 0 {
				return nil, steamError(rerr, appid)
			}
			return steamPlayersFeed(snap, events, limit, false, true), nil
		}
		var fresh steamPlayersSnapshot
		_, _, _ = s.cache.Get(snapKey, &fresh)
		snap = fresh
	}

	var events []steamPlayerEvent
	_, _, _ = s.cache.Get(eventsKey, &events)
	return steamPlayersFeed(snap, events, limit, !refresh, false), nil
}

// refreshSteamPlayers reads one player count and records a point when six
// hours passed since the previous one. The caller holds the single-flight slot
// for snapKey.
func (s *Service) refreshSteamPlayers(ctx context.Context, appid, snapKey, eventsKey string) error {
	count, err := s.clients.Steam.Players(ctx, appid)
	if err != nil {
		return err
	}
	// The name is cosmetic: a failed lookup must not drop the count.
	name := ""
	if app, aerr := s.clients.Steam.App(ctx, appid); aerr == nil {
		name = app.Name
	}
	var prev steamPlayersSnapshot
	hit, _, _ := s.cache.Get(snapKey, &prev)
	var events []steamPlayerEvent
	_, _, _ = s.cache.Get(eventsKey, &events)

	now := time.Now().UTC()
	if len(events) == 0 || now.Sub(events[0].At) >= steamPlayerGap {
		ev := steamPlayerEvent{At: now, Count: count}
		if hit {
			ev.Prev = prev.Count
		} else {
			ev.Baseline = true
		}
		events = append([]steamPlayerEvent{ev}, events...)
		if len(events) > steamPlayerEvents {
			events = events[:steamPlayerEvents]
		}
		if err := s.cache.Set(eventsKey, events, steamPlayerTTL); err != nil {
			return err
		}
	}
	if name == "" && hit {
		name = prev.AppName
	}
	return s.cache.Set(snapKey, steamPlayersSnapshot{
		AppID:     appid,
		AppName:   name,
		Count:     count,
		CheckedAt: now,
	}, steamPlayerTTL)
}

// steamNewsFeed maps one news read onto the unified feed model.
func steamNewsFeed(res *steamNewsResult, limit int, cached, degraded bool) *Feed {
	if res == nil {
		return &Feed{Items: []Item{}, Cached: cached, Degraded: degraded}
	}
	n := len(res.Items)
	if limit < n {
		n = limit
	}
	items := make([]Item, 0, n)
	for _, it := range res.Items[:n] {
		created := it.Date
		if created.IsZero() {
			created = res.FetchedAt
		}
		text, html, images := steamNewsBody(it.Contents)
		meta := it.Author
		if it.FeedLabel != "" {
			if meta != "" {
				meta += " · "
			}
			meta += it.FeedLabel
		}
		if meta != "" {
			html += "<p>" + EscapeXML(meta) + "</p>"
		}
		author := it.Author
		if author == "" {
			author = it.FeedLabel
		}
		items = append(items, Item{
			ID:        it.GID,
			Title:     it.Title,
			Author:    author,
			Text:      text,
			HTML:      html,
			URL:       safeURLString(it.URL),
			Images:    images,
			CreatedAt: created.UTC(),
			Extra: steamNewsExtra{
				AppID:     strconv.Itoa(res.App.ID),
				GID:       it.GID,
				FeedLabel: it.FeedLabel,
				Author:    it.Author,
			},
		})
	}
	description := "Steam news for " + res.App.Name
	if len(res.App.Genres) > 0 {
		description += " · " + strings.Join(res.App.Genres, ", ")
	}
	return &Feed{
		UID:         "steam/news/" + strconv.Itoa(res.App.ID),
		ScreenName:  res.App.Name,
		Description: description,
		FetchedAt:   res.FetchedAt.UTC(),
		Cached:      cached,
		Degraded:    degraded,
		TitleText:   res.App.Name + " — Steam news",
		LinkText:    "https://store.steampowered.com/app/" + strconv.Itoa(res.App.ID) + "/",
		TTL:         int(steamNewsTTL.Minutes()),
		Items:       items,
	}
}

// steamFeaturedFeed maps one store category onto the unified feed model.
func steamFeaturedFeed(res *steamFeaturedResult, kind steamNewsKind, limit int, cached, degraded bool) *Feed {
	if res == nil {
		return &Feed{Items: []Item{}, Cached: cached, Degraded: degraded}
	}
	var group []steam.StoreItem
	switch kind {
	case steamKindNew:
		group = res.Featured.NewReleases
	case steamKindTop:
		group = res.Featured.TopSellers
	case steamKindComingSoon:
		group = res.Featured.ComingSoon
	default:
		group = res.Featured.Specials
	}
	n := len(group)
	if limit < n {
		n = limit
	}
	items := make([]Item, 0, n)
	for _, it := range group[:n] {
		url := "https://store.steampowered.com/app/" + strconv.Itoa(it.ID) + "/"
		title := it.Name
		if it.DiscountPercent > 0 {
			title = fmt.Sprintf("%s -%d%%", it.Name, it.DiscountPercent)
		}
		text := steamPrice(it.FinalPrice, it.Currency)
		if it.DiscountPercent > 0 && it.OriginalPrice > 0 {
			text = steamPrice(it.OriginalPrice, it.Currency) + " → " + text
		}
		html := "<p>" + EscapeXML(text) + "</p>"
		if it.Discounted && !it.DiscountExpiration.IsZero() && it.DiscountExpiration.Year() > 1 {
			html += "<p>Offer ends " + EscapeXML(it.DiscountExpiration.Format("2006-01-02 15:04 UTC")) + "</p>"
		}
		html += `<p><a href="` + EscapeXML(url) + `">View on Steam</a></p>`
		var images []string
		if u := safeURLString(it.HeaderImage); u != "" {
			images = []string{u}
		}
		extra := steamStoreExtra{
			AppID:           it.ID,
			DiscountPercent: it.DiscountPercent,
			OriginalPrice:   it.OriginalPrice,
			FinalPrice:      it.FinalPrice,
			Currency:        it.Currency,
		}
		if !it.DiscountExpiration.IsZero() && it.DiscountExpiration.Year() > 1 {
			extra.ExpiresAt = it.DiscountExpiration.Format(time.RFC3339)
		}
		items = append(items, Item{
			ID:        strconv.Itoa(it.ID),
			Title:     title,
			Text:      text,
			HTML:      html,
			URL:       url,
			Images:    images,
			CreatedAt: res.FetchedAt.UTC(),
			Extra:     extra,
		})
	}
	label := steamKindLabel(kind)
	return &Feed{
		UID:         "steam/" + string(kind),
		ScreenName:  "Steam " + label,
		Description: "Steam " + label + " · prices in " + steamCurrency(group),
		FetchedAt:   res.FetchedAt.UTC(),
		Cached:      cached,
		Degraded:    degraded,
		TitleText:   "Steam " + label,
		LinkText:    "https://store.steampowered.com/",
		TTL:         int(steamFeaturedTTL.Minutes()),
		Items:       items,
	}
}

// steamPlayersFeed maps the recorded player-count points onto the unified
// feed model.
func steamPlayersFeed(snap steamPlayersSnapshot, events []steamPlayerEvent, limit int, cached, degraded bool) *Feed {
	name := snap.AppName
	if name == "" {
		name = "app " + snap.AppID
	}
	n := len(events)
	if limit < n {
		n = limit
	}
	items := make([]Item, 0, n)
	for _, ev := range events[:n] {
		title := commaInt(int64(ev.Count)) + " players online"
		text := title
		if ev.Prev > 0 {
			delta := ev.Count - ev.Prev
			if delta != 0 {
				text += fmt.Sprintf(" (%+d since the previous point)", delta)
			}
		}
		if ev.Baseline {
			text += " (baseline)"
		}
		items = append(items, Item{
			ID:        ev.At.Format(time.RFC3339),
			Title:     title,
			Text:      text,
			HTML:      "<p>" + EscapeXML(text) + "</p>",
			URL:       "https://store.steampowered.com/app/" + snap.AppID + "/",
			CreatedAt: ev.At.UTC(),
			Extra: steamPlayerExtra{
				AppID:       snap.AppID,
				Players:     ev.Count,
				PrevPlayers: ev.Prev,
				Baseline:    ev.Baseline,
			},
		})
	}
	return &Feed{
		UID:         "steam/players/" + snap.AppID,
		ScreenName:  name,
		Description: "Steam player count for " + name,
		FetchedAt:   snap.CheckedAt.UTC(),
		Cached:      cached,
		Degraded:    degraded,
		TitleText:   name + " — Steam players",
		LinkText:    "https://store.steampowered.com/app/" + snap.AppID + "/",
		TTL:         int(steamPlayersTTL.Minutes()),
		Items:       items,
	}
}

// steamError classifies a provider failure for the HTTP layer.
func steamError(err error, target string) error {
	if err == nil {
		return nil
	}
	var we *apperr.Error
	if errors.As(err, &we) {
		return err
	}
	switch {
	case errors.Is(err, steam.ErrInvalidAppID), errors.Is(err, steam.ErrInvalidCC):
		return &apperr.Error{Code: apperr.CodeBadRequest, Message: fmt.Sprintf("invalid steam target %q", target), Err: err}
	case errors.Is(err, steam.ErrNotFound):
		return &apperr.Error{Code: apperr.CodeUserNotFound, Message: "steam app " + target + " not found", Err: err}
	case errors.Is(err, steam.ErrRateLimited):
		return &apperr.Error{Code: apperr.CodeRateLimited, Message: "steam rate limited", Err: err}
	case errors.Is(err, steam.ErrBadResponse), errors.Is(err, steam.ErrUpstream):
		return &apperr.Error{Code: apperr.CodeUpstreamUnavailable, Message: "steam feed for " + target + " is unavailable", Err: err}
	case errors.Is(err, context.DeadlineExceeded):
		return &apperr.Error{Code: apperr.CodeTimeout, Message: "steam feed timed out", Err: err}
	default:
		return &apperr.Error{Code: apperr.CodeNetwork, Message: err.Error(), Err: err}
	}
}

// steamPrice formats a minor-unit price.
func steamPrice(cents int, currency string) string {
	if cents <= 0 {
		return "free"
	}
	s := strconv.FormatFloat(float64(cents)/100, 'f', 2, 64)
	if currency != "" {
		return s + " " + currency
	}
	return s
}

// steamCurrency reads the currency of the first priced item.
func steamCurrency(group []steam.StoreItem) string {
	for _, it := range group {
		if it.Currency != "" {
			return it.Currency
		}
	}
	return "USD"
}

// steamNewsImageRe matches the bare image URL Steam puts in the news body.
var steamNewsImageRe = regexp.MustCompile(`https?://[^\s"']+\.(?:png|jpe?g|gif|webp)`)

// steamNewsBody turns a Steam news body into plain text, HTML and images. The
// API returns plain text that starts with a bare image URL, so the URL is
// lifted into an image and removed from the text.
func steamNewsBody(contents string) (string, string, []string) {
	plain := HTMLToText(contents)
	var images []string
	if m := steamNewsImageRe.FindString(plain); m != "" {
		images = append(images, m)
		plain = strings.TrimSpace(strings.Replace(plain, m, "", 1))
	}
	var b strings.Builder
	for _, img := range images {
		b.WriteString(`<p><img src="` + EscapeXML(img) + `" alt="" /></p>`)
	}
	for _, para := range strings.Split(plain, "\n") {
		if p := strings.TrimSpace(para); p != "" {
			b.WriteString("<p>" + EscapeXML(p) + "</p>")
		}
	}
	return Truncate(plain, 700), b.String(), images
}
