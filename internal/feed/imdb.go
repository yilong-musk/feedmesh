package feed

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/yilong-musk/feedmesh/internal/apperr"
	"github.com/yilong-musk/feedmesh/internal/cachekey"
	"github.com/yilong-musk/feedmesh/internal/guard"
	"github.com/yilong-musk/feedmesh/internal/imdb"
)

// IMDb feeds are rating-change logs, not review streams: the site itself is
// behind an AWS WAF challenge, and the only anonymous sources are the daily
// ratings dataset and the suggestion endpoint. Both carry scores, not reviews.
const (
	// DefaultIMDbLimit is the number of events returned when the caller is silent.
	DefaultIMDbLimit = 10
	// MaxIMDbLimit is the widest answer.
	MaxIMDbLimit = 50

	imdbTTL       = 6 * time.Hour
	imdbEventTTL  = 7 * 24 * time.Hour
	imdbMaxEvents = 50
)

// IMDbTTL is the cache lifetime of one title read.
func IMDbTTL() time.Duration { return imdbTTL }

// imdbSnapshot is the last observed rating.
type imdbSnapshot struct {
	Tconst    string    `json:"tconst"`
	Title     string    `json:"title,omitempty"`
	Year      int       `json:"year,omitempty"`
	Image     string    `json:"image,omitempty"`
	Rating    float64   `json:"rating"`
	Votes     int       `json:"votes"`
	CheckedAt time.Time `json:"checked_at"`
}

// imdbEvent is one recorded change (or the baseline).
type imdbEvent struct {
	At         time.Time `json:"at"`
	Baseline   bool      `json:"baseline,omitempty"`
	Title      string    `json:"title,omitempty"`
	Year       int       `json:"year,omitempty"`
	Image      string    `json:"image,omitempty"`
	Rating     float64   `json:"rating"`
	Votes      int       `json:"votes"`
	PrevRating float64   `json:"prev_rating,omitempty"`
	PrevVotes  int       `json:"prev_votes,omitempty"`
}

// imdbExtra is the provider-specific item metadata.
type imdbExtra struct {
	Tconst     string  `json:"tconst"`
	Rating     float64 `json:"rating"`
	Votes      int     `json:"votes"`
	PrevRating float64 `json:"prev_rating,omitempty"`
	PrevVotes  int     `json:"prev_votes,omitempty"`
	Baseline   bool    `json:"baseline,omitempty"`
}

// GetIMDb builds one title's rating-change feed.
func (s *Service) GetIMDb(ctx context.Context, tconst string, limit int, refresh bool) (*Feed, error) {
	if s.clients.IMDb == nil {
		return nil, &apperr.Error{Code: apperr.CodeInternal, Message: "imdb provider is not configured"}
	}
	id, err := imdb.NormalizeTconst(tconst)
	if err != nil {
		return nil, imdbError(err, tconst)
	}
	return s.getIMDbByID(ctx, id, limit, refresh)
}

// GetIMDbSearch resolves a name through the suggestion endpoint and returns the
// first match's rating feed.
func (s *Service) GetIMDbSearch(ctx context.Context, query string, limit int, refresh bool) (*Feed, error) {
	if s.clients.IMDb == nil {
		return nil, &apperr.Error{Code: apperr.CodeInternal, Message: "imdb provider is not configured"}
	}
	q := strings.TrimSpace(query)
	if q == "" || len(q) > 200 {
		return nil, &apperr.Error{Code: apperr.CodeBadRequest, Message: "invalid imdb query"}
	}
	items, err := s.clients.IMDb.Suggest(ctx, q)
	if err != nil {
		return nil, imdbError(err, q)
	}
	if len(items) == 0 {
		return nil, &apperr.Error{Code: apperr.CodeUserNotFound, Message: "imdb has no match for " + q}
	}
	return s.getIMDbByID(ctx, items[0].Tconst, limit, refresh)
}

// getIMDbByID refreshes and renders one title.
func (s *Service) getIMDbByID(ctx context.Context, tconst string, limit int, refresh bool) (*Feed, error) {
	if limit <= 0 {
		limit = DefaultIMDbLimit
	}
	if limit > MaxIMDbLimit {
		limit = MaxIMDbLimit
	}
	snapKey := cachekey.IMDb.Key("snapshot", tconst)
	eventsKey := cachekey.IMDb.Key("events", tconst)

	var snap imdbSnapshot
	hit, storedAt, _ := s.cache.Get(snapKey, &snap)
	if refresh || !hit || time.Since(storedAt) > imdbTTL {
		_, rerr, _ := guard.Do(ctx, s.group, snapKey, func() (struct{}, error) {
			return struct{}{}, s.refreshIMDb(ctx, tconst, snapKey, eventsKey)
		})
		if rerr != nil {
			var events []imdbEvent
			evHit, _, _ := s.cache.Get(eventsKey, &events)
			if !evHit || len(events) == 0 {
				return nil, imdbError(rerr, tconst)
			}
			return imdbFeed(tconst, snap, events, limit, false, true), nil
		}
		var fresh imdbSnapshot
		_, _, _ = s.cache.Get(snapKey, &fresh)
		snap = fresh
	}
	var events []imdbEvent
	_, _, _ = s.cache.Get(eventsKey, &events)
	return imdbFeed(tconst, snap, events, limit, !refresh, false), nil
}

// refreshIMDb reads the suggestion metadata and the dataset row and records a
// change when the rating or the vote count moved.
func (s *Service) refreshIMDb(ctx context.Context, tconst, snapKey, eventsKey string) error {
	// The suggestion endpoint supplies the title and the poster; a failure
	// there must not block the rating.
	var meta imdb.Title
	if items, err := s.clients.IMDb.Suggest(ctx, tconst); err == nil && len(items) > 0 {
		meta = items[0]
	}
	rating, err := s.clients.IMDb.Rating(ctx, tconst)
	if err != nil {
		return err
	}

	var prev imdbSnapshot
	hit, _, _ := s.cache.Get(snapKey, &prev)
	var events []imdbEvent
	_, _, _ = s.cache.Get(eventsKey, &events)

	now := time.Now().UTC()
	title := strings.TrimSpace(meta.Title)
	if title == "" {
		title = prev.Title
	}
	if title == "" {
		title = tconst
	}
	year := meta.Year
	if year == 0 {
		year = prev.Year
	}
	image := strings.TrimSpace(meta.ImageURL)
	if image == "" {
		image = prev.Image
	}

	changed := !hit || prev.Rating != rating.Average || prev.Votes != rating.Votes
	if changed {
		ev := imdbEvent{
			At:       now,
			Baseline: !hit,
			Title:    title,
			Year:     year,
			Image:    image,
			Rating:   rating.Average,
			Votes:    rating.Votes,
		}
		if hit {
			ev.PrevRating = prev.Rating
			ev.PrevVotes = prev.Votes
		}
		events = append([]imdbEvent{ev}, events...)
		if len(events) > imdbMaxEvents {
			events = events[:imdbMaxEvents]
		}
		if err := s.cache.Set(eventsKey, events, imdbEventTTL); err != nil {
			return err
		}
	}
	return s.cache.Set(snapKey, imdbSnapshot{
		Tconst:    tconst,
		Title:     title,
		Year:      year,
		Image:     image,
		Rating:    rating.Average,
		Votes:     rating.Votes,
		CheckedAt: now,
	}, imdbEventTTL)
}

// imdbFeed maps the recorded events onto the unified feed model.
func imdbFeed(tconst string, snap imdbSnapshot, events []imdbEvent, limit int, cached, degraded bool) *Feed {
	n := len(events)
	if limit < n {
		n = limit
	}
	items := make([]Item, 0, n)
	for _, ev := range events[:n] {
		images := []string{}
		if ev.Image != "" {
			images = []string{ev.Image}
		}
		items = append(items, Item{
			ID:        tconst + ":" + ev.At.UTC().Format(time.RFC3339),
			Title:     imdbEventTitle(ev),
			Text:      imdbEventText(ev),
			HTML:      imdbEventHTML(ev, tconst),
			URL:       "https://www.imdb.com/title/" + tconst + "/",
			Images:    images,
			CreatedAt: ev.At.UTC(),
			Extra: imdbExtra{
				Tconst:     tconst,
				Rating:     ev.Rating,
				Votes:      ev.Votes,
				PrevRating: ev.PrevRating,
				PrevVotes:  ev.PrevVotes,
				Baseline:   ev.Baseline,
			},
		})
	}
	name := imdbDisplayName(snap, tconst)
	return &Feed{
		UID:         tconst,
		ScreenName:  name,
		Description: imdbDescription(snap),
		FetchedAt:   time.Now().UTC(),
		Cached:      cached,
		Degraded:    degraded,
		TitleText:   name + " — IMDb rating changes",
		LinkText:    "https://www.imdb.com/title/" + tconst + "/",
		TTL:         int(imdbTTL.Minutes()),
		Items:       items,
	}
}

// imdbEventTitle renders one event as a headline.
func imdbEventTitle(ev imdbEvent) string {
	name := imdbDisplayName(imdbSnapshot{Title: ev.Title, Year: ev.Year}, "")
	if ev.Baseline {
		return fmt.Sprintf("%s — IMDb %s/10", name, trimFloat(ev.Rating))
	}
	parts := make([]string, 0, 2)
	if ev.Rating != ev.PrevRating {
		parts = append(parts, fmt.Sprintf("IMDb %s → %s", trimFloat(ev.PrevRating), trimFloat(ev.Rating)))
	}
	if ev.Votes != ev.PrevVotes {
		parts = append(parts, fmt.Sprintf("Votes %s → %s", commaInt(int64(ev.PrevVotes)), commaInt(int64(ev.Votes))))
	}
	return name + " — " + strings.Join(parts, " · ")
}

// imdbEventText is the body line of one event.
func imdbEventText(ev imdbEvent) string {
	if ev.Baseline {
		return fmt.Sprintf("%s/10 from %s votes", trimFloat(ev.Rating), commaInt(int64(ev.Votes)))
	}
	parts := make([]string, 0, 2)
	if ev.Rating != ev.PrevRating {
		parts = append(parts, fmt.Sprintf("Rating %s → %s", trimFloat(ev.PrevRating), trimFloat(ev.Rating)))
	}
	if ev.Votes != ev.PrevVotes {
		parts = append(parts, fmt.Sprintf("Votes %s → %s", commaInt(int64(ev.PrevVotes)), commaInt(int64(ev.Votes))))
	}
	return strings.Join(parts, " · ")
}

// imdbEventHTML renders the score card and the title link.
func imdbEventHTML(ev imdbEvent, tconst string) string {
	var b strings.Builder
	b.WriteString("<p>")
	if ev.Baseline {
		b.WriteString("Baseline: ")
	} else {
		b.WriteString("Change: ")
	}
	b.WriteString(EscapeXML(fmt.Sprintf("%s/10", trimFloat(ev.Rating))))
	b.WriteString(" · ")
	b.WriteString(EscapeXML(commaInt(int64(ev.Votes)) + " votes"))
	b.WriteString("</p>")
	b.WriteString(`<p><a href="https://www.imdb.com/title/`)
	b.WriteString(EscapeXML(tconst))
	b.WriteString(`/">View on IMDb</a></p>`)
	return b.String()
}

// imdbDescription summarises the latest rating.
func imdbDescription(snap imdbSnapshot) string {
	if snap.Rating == 0 {
		return "IMDb rating (not yet rated)"
	}
	return fmt.Sprintf("IMDb rating %s/10 · %s votes", trimFloat(snap.Rating), commaInt(int64(snap.Votes)))
}

// imdbDisplayName renders "Title (Year)" and falls back to the id.
func imdbDisplayName(snap imdbSnapshot, fallback string) string {
	name := strings.TrimSpace(snap.Title)
	if name == "" {
		name = fallback
	}
	if name == "" {
		name = "IMDb title"
	}
	if snap.Year > 0 {
		return fmt.Sprintf("%s (%d)", name, snap.Year)
	}
	return name
}

// trimFloat renders a rating without a trailing zero.
func trimFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// imdbError classifies a provider failure for the HTTP layer.
func imdbError(err error, target string) error {
	if err == nil {
		return nil
	}
	var we *apperr.Error
	if errors.As(err, &we) {
		return err
	}
	switch {
	case errors.Is(err, imdb.ErrInvalidTconst):
		return &apperr.Error{Code: apperr.CodeBadRequest, Message: fmt.Sprintf("invalid imdb id %q", target), Err: err}
	case errors.Is(err, imdb.ErrNotFound):
		return &apperr.Error{Code: apperr.CodeUserNotFound, Message: "imdb title " + target + " not found", Err: err}
	case errors.Is(err, imdb.ErrRateLimited):
		return &apperr.Error{Code: apperr.CodeRateLimited, Message: "imdb rate limited", Err: err}
	case errors.Is(err, imdb.ErrBlocked):
		return &apperr.Error{Code: apperr.CodeUpstreamBlocked, Message: "imdb blocked the request for " + target, Err: err}
	case errors.Is(err, imdb.ErrBadResponse), errors.Is(err, imdb.ErrUpstream):
		return &apperr.Error{Code: apperr.CodeUpstreamUnavailable, Message: "imdb feed for " + target + " is unavailable", Err: err}
	case errors.Is(err, context.DeadlineExceeded):
		return &apperr.Error{Code: apperr.CodeTimeout, Message: "imdb feed timed out", Err: err}
	default:
		return &apperr.Error{Code: apperr.CodeNetwork, Message: err.Error(), Err: err}
	}
}
