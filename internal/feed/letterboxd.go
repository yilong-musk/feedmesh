package feed

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/yilong-musk/feedmesh/internal/apperr"
	"github.com/yilong-musk/feedmesh/internal/cachekey"
	"github.com/yilong-musk/feedmesh/internal/letterboxd"
)

// Letterboxd feed bounds and cadence. One public RSS page carries at most 100
// entries and the feed has no pagination, so the page itself is the ceiling.
// Ten minutes matches the other social providers and keeps the anonymous read
// rate far below anything Letterboxd's edge would challenge.
const (
	// DefaultLetterboxdLimit is the number of entries returned when the caller
	// is silent.
	DefaultLetterboxdLimit = letterboxd.DefaultLimit
	// MaxLetterboxdLimit is the widest answer: one full RSS page.
	MaxLetterboxdLimit = letterboxd.MaxLimit

	letterboxdTTL = 10 * time.Minute
)

// LetterboxdTTL is the cache lifetime of one member feed.
func LetterboxdTTL() time.Duration { return letterboxdTTL }

// letterboxdExtra is the provider-specific item metadata published under
// item.extra. Kind tells reviews, watches and lists apart.
type letterboxdExtra struct {
	FilmSlug        string  `json:"film_slug,omitempty"`
	CommunityRating float64 `json:"community_rating,omitempty"`
	RatingCount     int     `json:"rating_count,omitempty"`
	ReviewCount     *int    `json:"review_count,omitempty"`
	BestRating      int     `json:"best_rating,omitempty"`
	CommunityStale  bool    `json:"community_stale,omitempty"`
	Kind            string  `json:"kind"`
	FilmTitle       string  `json:"film_title,omitempty"`
	FilmYear        int     `json:"film_year,omitempty"`
	Rating          float64 `json:"rating,omitempty"`
	Liked           bool    `json:"liked,omitempty"`
	Rewatch         bool    `json:"rewatch,omitempty"`
	WatchedDate     string  `json:"watched_date,omitempty"`
	MovieID         string  `json:"movie_id,omitempty"`
}

// imgSrc matches the first image tag of a review body. The sanitizer already
// rejects non-http(s) sources, so the match only needs to be structural.
var imgSrc = regexp.MustCompile(`(?is)<img\b[^>]*\bsrc\s*=\s*"([^"]+)"`)

// NormalizeLetterboxdFilter validates the optional entry-kind filter. An empty
// value or "all" keeps the mixed feed Letterboxd serves.
func NormalizeLetterboxdFilter(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "all":
		return "", nil
	case "review", "reviews":
		return "review", nil
	case "watch", "watches":
		return "watch", nil
	case "list", "lists":
		return "list", nil
	default:
		return "", &apperr.Error{Code: apperr.CodeBadRequest, Message: "invalid letterboxd filter: use review, watch or list"}
	}
}

// GetLetterboxd builds one member feed, optionally limited to one entry kind.
// The cache always holds the full page so filter changes never refetch.
func (s *Service) GetLetterboxd(ctx context.Context, user, filter string, limit int, refresh bool) (*Feed, error) {
	if s.clients.Letterboxd == nil {
		return nil, &apperr.Error{Code: apperr.CodeInternal, Message: "letterboxd provider is not configured"}
	}
	handle, err := letterboxd.NormalizeUser(user)
	if err != nil {
		return nil, letterboxdError(err, "user")
	}
	kind, err := NormalizeLetterboxdFilter(filter)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = DefaultLetterboxdLimit
	}
	if limit > MaxLetterboxdLimit {
		limit = MaxLetterboxdLimit
	}

	key := cachekey.Letterboxd.Key("feed", strings.ToLower(handle))
	res, cached, degraded, err := fetchCached(ctx, s, key, letterboxdTTL, refresh,
		func(ctx context.Context) (*letterboxd.Result, error) {
			// Always read the full page so a narrow first request cannot pin
			// the cache at that width.
			return s.clients.Letterboxd.Feed(ctx, handle, letterboxd.MaxLimit)
		})
	if err != nil {
		return nil, letterboxdError(err, handle)
	}
	out := letterboxdFeed(res, kind, limit, cached, degraded)
	s.addCommunityScores(ctx, out)
	return out, nil
}

// Only look up visible films. Member refresh never forces a fan-out of
// fresh film reads. A slow or unavailable score must not hide the diary.
func (s *Service) addCommunityScores(ctx context.Context, out *Feed) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	seen := make(map[string]*Feed)
	for i := range out.Items {
		it := &out.Items[i]
		x, ok := it.Extra.(letterboxdExtra)
		if !ok || x.Kind == "list" {
			continue
		}
		slug := letterboxd.FilmSlug(it.URL)
		if slug == "" {
			continue
		}
		x.FilmSlug = slug
		it.Extra = x
		film, found := seen[slug]
		if !found && ctx.Err() == nil {
			film, _ = s.GetLetterboxdFilm(ctx, slug, 1, false)
			seen[slug] = film
		}
		if film == nil || len(film.Items) == 0 {
			continue
		}
		score, ok := film.Items[0].Extra.(LetterboxdFilmExtra)
		if !ok || score.CommunityRating <= 0 {
			continue
		}
		x.CommunityRating = score.CommunityRating
		x.RatingCount = score.RatingCount
		x.ReviewCount = &score.ReviewCount
		x.BestRating = score.BestRating
		x.CommunityStale = film.Degraded
		it.Extra = x
		line := fmt.Sprintf("Community: %.2f/5 (%d ratings, %d reviews)", x.CommunityRating, x.RatingCount, score.ReviewCount)
		if x.CommunityStale {
			line += " [stale]"
		}
		it.HTML += "<p>" + line + "</p>"
		it.Text = strings.TrimSpace(it.Text + "\n" + line)
	}
}

// letterboxdFeed maps one member read onto the unified feed model. Entries keep
// the feed's own order; the kind filter is applied locally because the upstream
// stream is mixed and cannot be narrowed at the source.
func letterboxdFeed(res *letterboxd.Result, kind string, limit int, cached, degraded bool) *Feed {
	if res == nil {
		return &Feed{Items: []Item{}, Cached: cached, Degraded: degraded}
	}
	items := make([]Item, 0, min(len(res.Entries), limit))
	for _, e := range res.Entries {
		if len(items) >= limit {
			break
		}
		if kind != "" && e.Kind != kind {
			continue
		}
		link := safeURLString(e.URL)
		if link == "" {
			continue
		}
		created := e.Published
		if created.IsZero() {
			created = e.WatchedDate
		}
		if created.IsZero() {
			created = res.FetchedAt
		}
		html := NormalizeHTMLBase(e.DescriptionHTML, "https://letterboxd.com")
		items = append(items, Item{
			ID:        strings.TrimSpace(e.ID),
			Title:     letterboxdTitle(e),
			Author:    strings.TrimSpace(e.Author),
			Text:      letterboxdText(e),
			HTML:      letterboxdHTML(html, e),
			URL:       link,
			Images:    letterboxdImages(e.DescriptionHTML),
			CreatedAt: created.UTC(),
			Extra: letterboxdExtra{
				Kind:        e.Kind,
				FilmTitle:   e.FilmTitle,
				FilmYear:    e.FilmYear,
				Rating:      e.Rating,
				Liked:       e.Liked,
				Rewatch:     e.Rewatch,
				WatchedDate: letterboxdDay(e.WatchedDate),
				MovieID:     e.MovieID,
			},
		})
	}
	title := res.User + " on Letterboxd"
	label := ""
	switch kind {
	case "review":
		label, title = "reviews", res.User+" — Letterboxd reviews"
	case "watch":
		label, title = "watches", res.User+" — Letterboxd watches"
	case "list":
		label, title = "lists", res.User+" — Letterboxd lists"
	}
	uid := strings.ToLower(res.User)
	if label != "" {
		uid += "/" + label
	}
	desc := "Film reviews, watches and lists from " + res.User + " on Letterboxd"
	if label != "" {
		desc = "Letterboxd " + label + " from " + res.User
	}
	return &Feed{
		UID:         uid,
		ScreenName:  res.User,
		Description: desc,
		FetchedAt:   res.FetchedAt.UTC(),
		Cached:      cached,
		Degraded:    degraded,
		TitleText:   title,
		LinkText:    "https://letterboxd.com/" + res.User + "/",
		TTL:         int(letterboxdTTL.Minutes()),
		Items:       items,
	}
}

// letterboxdTitle renders the film and its score, or the list name.
func letterboxdTitle(e letterboxd.Entry) string {
	if e.Kind == "list" || e.FilmTitle == "" {
		if t := strings.TrimSpace(e.Title); t != "" {
			return t
		}
		return "(untitled)"
	}
	title := e.FilmTitle
	if e.FilmYear > 0 {
		title += fmt.Sprintf(" (%d)", e.FilmYear)
	}
	if stars := letterboxdStars(e.Rating); stars != "" {
		title += " — " + stars
	}
	return title
}

// letterboxdText is the plain-text body; a bare watch has no body.
func letterboxdText(e letterboxd.Entry) string {
	return strings.TrimSpace(HTMLToText(e.DescriptionHTML))
}

// letterboxdHTML keeps the review body and appends the diary metadata the RSS
// carries only as fields.
func letterboxdHTML(html string, e letterboxd.Entry) string {
	meta := make([]string, 0, 3)
	if e.Rating > 0 {
		meta = append(meta, EscapeXML(letterboxdStars(e.Rating)))
	}
	if e.Liked {
		meta = append(meta, "Liked")
	}
	if e.Rewatch {
		meta = append(meta, "Rewatch")
	}
	if day := letterboxdDay(e.WatchedDate); day != "" {
		meta = append(meta, "Watched "+EscapeXML(day))
	}
	if len(meta) == 0 {
		return html
	}
	if html != "" {
		html += "<p>"
	}
	html += strings.Join(meta, " · ") + "</p>"
	return html
}

// letterboxdImages extracts the poster URL from the review body.
func letterboxdImages(descHTML string) []string {
	if m := imgSrc.FindStringSubmatch(descHTML); len(m) == 2 {
		if u := safeURLString(strings.TrimSpace(m[1])); u != "" {
			return []string{u}
		}
	}
	return []string{}
}

// letterboxdStars renders a half-star score the way Letterboxd does: one star
// per point and a half star for the remainder.
func letterboxdStars(rating float64) string {
	if rating <= 0 {
		return ""
	}
	full := int(rating)
	stars := strings.Repeat("★", full)
	if rating-float64(full) >= 0.5 {
		stars += "½"
	}
	return stars
}

// letterboxdDay formats a diary date, or "" when the entry has none.
func letterboxdDay(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format("2006-01-02")
}

// letterboxdError classifies a provider failure for the HTTP layer.
func letterboxdError(err error, target string) error {
	if err == nil {
		return nil
	}
	var we *apperr.Error
	if errors.As(err, &we) {
		return err
	}
	switch {
	case errors.Is(err, letterboxd.ErrInvalidUser):
		return &apperr.Error{Code: apperr.CodeBadRequest, Message: fmt.Sprintf("invalid letterboxd user %q", target), Err: err}
	case errors.Is(err, letterboxd.ErrUserNotFound):
		return &apperr.Error{Code: apperr.CodeUserNotFound, Message: "letterboxd user " + target + " not found", Err: err}
	case errors.Is(err, letterboxd.ErrRateLimited):
		return &apperr.Error{Code: apperr.CodeRateLimited, Message: "letterboxd rate limited", Err: err}
	case errors.Is(err, letterboxd.ErrBlocked):
		return &apperr.Error{Code: apperr.CodeUpstreamBlocked, Message: "letterboxd blocked the request for " + target, Err: err}
	case errors.Is(err, letterboxd.ErrBadFeed), errors.Is(err, letterboxd.ErrUpstream):
		return &apperr.Error{Code: apperr.CodeUpstreamUnavailable, Message: "letterboxd feed for " + target + " is unavailable", Err: err}
	case errors.Is(err, context.DeadlineExceeded):
		return &apperr.Error{Code: apperr.CodeTimeout, Message: "letterboxd feed timed out", Err: err}
	default:
		return &apperr.Error{Code: apperr.CodeNetwork, Message: err.Error(), Err: err}
	}
}
