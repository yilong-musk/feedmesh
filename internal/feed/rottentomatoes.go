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
	"github.com/yilong-musk/feedmesh/internal/rottentomatoes"
)

// Rotten Tomatoes feeds report score changes, not reviews: the site's review
// API answers 401 to anonymous clients, while title pages serve the
// Tomatometer and Popcornmeter. A feed is therefore a small change log: the
// first read records a baseline and every later read appends an entry when a
// score or a review count moves.
const (
	// DefaultRottenTomatoesLimit is the number of events returned when the
	// caller is silent.
	DefaultRottenTomatoesLimit = 10
	// MaxRottenTomatoesLimit is the widest answer.
	MaxRottenTomatoesLimit = 50

	rtTTL       = 30 * time.Minute
	rtEventTTL  = 7 * 24 * time.Hour
	rtMaxEvents = 50
)

// RottenTomatoesTTL is the cache lifetime of one title read.
func RottenTomatoesTTL() time.Duration { return rtTTL }

// rtSnapshot is the last observed scorecard.
type rtSnapshot struct {
	Tomatometer     int       `json:"tomatometer"`
	Popcornmeter    int       `json:"popcornmeter"`
	CriticReviews   int       `json:"critic_reviews"`
	AudienceRatings string    `json:"audience_ratings,omitempty"`
	PosterURL       string    `json:"poster_url,omitempty"`
	Title           string    `json:"title,omitempty"`
	CheckedAt       time.Time `json:"checked_at"`
}

// rtEvent is one recorded change (or the baseline).
type rtEvent struct {
	At                  time.Time `json:"at"`
	Baseline            bool      `json:"baseline,omitempty"`
	Title               string    `json:"title,omitempty"`
	Tomatometer         int       `json:"tomatometer"`
	Popcornmeter        int       `json:"popcornmeter"`
	CriticReviews       int       `json:"critic_reviews"`
	AudienceRatings     string    `json:"audience_ratings,omitempty"`
	PosterURL           string    `json:"poster_url,omitempty"`
	PrevTomatometer     int       `json:"prev_tomatometer"`
	PrevPopcornmeter    int       `json:"prev_popcornmeter"`
	PrevCriticReviews   int       `json:"prev_critic_reviews"`
	PrevAudienceRatings string    `json:"prev_audience_ratings,omitempty"`
}

// rtConsistent reports whether a recorded score can be real: a percentage
// always has reviews or ratings behind it. Entries written before the parser
// stopped reading recommendation cards can violate this, and such a score must
// not become the "previous" side of a reported change.
func rtConsistent(tomatometer, popcornmeter, criticReviews int, audienceRatings string) bool {
	if tomatometer != 0 && criticReviews == 0 {
		return false
	}
	if popcornmeter != 0 && rottentomatoes.AudienceCount(audienceRatings) == 0 {
		return false
	}
	return true
}

// rtSnapshotConsistent applies rtConsistent to a snapshot.
func rtSnapshotConsistent(s rtSnapshot) bool {
	return rtConsistent(s.Tomatometer, s.Popcornmeter, s.CriticReviews, s.AudienceRatings)
}

// rtConsistentEvents drops events a correct parser cannot produce.
func rtConsistentEvents(events []rtEvent) []rtEvent {
	kept := make([]rtEvent, 0, len(events))
	for _, ev := range events {
		if rtConsistent(ev.Tomatometer, ev.Popcornmeter, ev.CriticReviews, ev.AudienceRatings) {
			kept = append(kept, ev)
		}
	}
	return kept
}

// rtExtra is the provider-specific item metadata.
type rtExtra struct {
	Kind              string `json:"kind"`
	Tomatometer       int    `json:"tomatometer"`
	Popcornmeter      int    `json:"popcornmeter"`
	CriticReviews     int    `json:"critic_reviews"`
	AudienceRatings   string `json:"audience_ratings,omitempty"`
	PrevTomatometer   int    `json:"prev_tomatometer,omitempty"`
	PrevPopcornmeter  int    `json:"prev_popcornmeter,omitempty"`
	PrevCriticReviews int    `json:"prev_critic_reviews,omitempty"`
	Baseline          bool   `json:"baseline,omitempty"`
}

// GetRottenTomatoes builds one title's score-change feed.
func (s *Service) GetRottenTomatoes(ctx context.Context, media, slug string, limit int, refresh bool) (*Feed, error) {
	if s.clients.RottenTomatoes == nil {
		return nil, &apperr.Error{Code: apperr.CodeInternal, Message: "rottentomatoes provider is not configured"}
	}
	kind, err := rottentomatoes.NormalizeKind(media)
	if err != nil {
		return nil, rottentomatoesError(err, media)
	}
	title, err := rottentomatoes.NormalizeSlug(slug)
	if err != nil {
		return nil, rottentomatoesError(err, slug)
	}
	if limit <= 0 {
		limit = DefaultRottenTomatoesLimit
	}
	if limit > MaxRottenTomatoesLimit {
		limit = MaxRottenTomatoesLimit
	}

	snapKey := cachekey.RottenTomatoes.Key("snapshot", string(kind), title)
	eventsKey := cachekey.RottenTomatoes.Key("events", string(kind), title)

	var snap rtSnapshot
	hit, storedAt, _ := s.cache.Get(snapKey, &snap)
	if refresh || !hit || time.Since(storedAt) > rtTTL {
		_, rerr, _ := guard.Do(ctx, s.group, snapKey, func() (struct{}, error) {
			return struct{}{}, s.refreshRottenTomatoes(ctx, kind, title, snapKey, eventsKey)
		})
		if rerr != nil {
			// Serve the recorded history when a refresh fails; only an empty
			// history turns the failure into an error.
			var events []rtEvent
			evHit, _, _ := s.cache.Get(eventsKey, &events)
			if !evHit || len(events) == 0 {
				return nil, rottentomatoesError(rerr, string(kind)+"/"+title)
			}
			return rtFeed(kind, title, snap, events, limit, false, true), nil
		}
		var fresh rtSnapshot
		_, _, _ = s.cache.Get(snapKey, &fresh)
		snap = fresh
	}

	var events []rtEvent
	_, _, _ = s.cache.Get(eventsKey, &events)
	return rtFeed(kind, title, snap, events, limit, !refresh, false), nil
}

// refreshRottenTomatoes reads one title and records a change when a score or a
// count moved. The caller holds the single-flight slot for snapKey.
func (s *Service) refreshRottenTomatoes(ctx context.Context, kind rottentomatoes.Kind, slug, snapKey, eventsKey string) error {
	card, err := s.clients.RottenTomatoes.Scorecard(ctx, kind, slug)
	if err != nil {
		return err
	}
	var prev rtSnapshot
	hit, _, _ := s.cache.Get(snapKey, &prev)
	var events []rtEvent
	_, _, _ = s.cache.Get(eventsKey, &events)

	eventsDirty := false
	if hit && !rtSnapshotConsistent(prev) {
		// A snapshot written before the parser stopped reading
		// recommendation cards can carry another title's score. Treat it as
		// absent so the fix does not surface as a phantom "94% → 0%" change.
		hit = false
		prev = rtSnapshot{}
	}
	if kept := rtConsistentEvents(events); len(kept) != len(events) {
		events = kept
		eventsDirty = true
	}

	now := time.Now().UTC()
	changed := !hit ||
		prev.Tomatometer != card.Tomatometer ||
		prev.Popcornmeter != card.Popcornmeter ||
		prev.CriticReviews != card.CriticReviews ||
		prev.AudienceRatings != card.AudienceRatings
	if changed {
		ev := rtEvent{
			At:              now,
			Title:           card.Title,
			Tomatometer:     card.Tomatometer,
			Popcornmeter:    card.Popcornmeter,
			CriticReviews:   card.CriticReviews,
			AudienceRatings: card.AudienceRatings,
			PosterURL:       card.PosterURL,
		}
		if hit {
			ev.PrevTomatometer = prev.Tomatometer
			ev.PrevPopcornmeter = prev.Popcornmeter
			ev.PrevCriticReviews = prev.CriticReviews
			ev.PrevAudienceRatings = prev.AudienceRatings
		} else {
			ev.Baseline = true
		}
		events = append([]rtEvent{ev}, events...)
		if len(events) > rtMaxEvents {
			events = events[:rtMaxEvents]
		}
	}
	if changed || eventsDirty {
		if err := s.cache.Set(eventsKey, events, rtEventTTL); err != nil {
			return err
		}
	}
	return s.cache.Set(snapKey, rtSnapshot{
		Title:           card.Title,
		Tomatometer:     card.Tomatometer,
		Popcornmeter:    card.Popcornmeter,
		CriticReviews:   card.CriticReviews,
		AudienceRatings: card.AudienceRatings,
		PosterURL:       card.PosterURL,
		CheckedAt:       now,
	}, rtEventTTL)
}

// rtFeed maps the recorded events onto the unified feed model.
func rtFeed(kind rottentomatoes.Kind, slug string, snap rtSnapshot, events []rtEvent, limit int, cached, degraded bool) *Feed {
	n := len(events)
	if limit < n {
		n = limit
	}
	items := make([]Item, 0, n)
	pageURL := rtPageURL(kind, slug)
	for _, ev := range events[:n] {
		title, text := rtEventText(ev)
		images := []string{}
		if ev.PosterURL != "" {
			images = []string{ev.PosterURL}
		}
		items = append(items, Item{
			ID:        strings.Join([]string{string(kind), slug, ev.At.UTC().Format(time.RFC3339)}, ":"),
			Title:     title,
			Text:      text,
			HTML:      rtEventHTML(snap, ev, pageURL),
			URL:       pageURL,
			Images:    images,
			CreatedAt: ev.At.UTC(),
			Extra: rtExtra{
				Kind:              string(kind),
				Tomatometer:       ev.Tomatometer,
				Popcornmeter:      ev.Popcornmeter,
				CriticReviews:     ev.CriticReviews,
				AudienceRatings:   ev.AudienceRatings,
				PrevTomatometer:   ev.PrevTomatometer,
				PrevPopcornmeter:  ev.PrevPopcornmeter,
				PrevCriticReviews: ev.PrevCriticReviews,
				Baseline:          ev.Baseline,
			},
		})
	}
	return &Feed{
		UID:         string(kind) + "/" + slug,
		ScreenName:  rtDisplayTitle(snap, slug),
		Description: rtDescription(snap),
		FetchedAt:   time.Now().UTC(),
		Cached:      cached,
		Degraded:    degraded,
		TitleText:   rtDisplayTitle(snap, slug) + " — Rotten Tomatoes score changes",
		LinkText:    pageURL,
		TTL:         int(rtTTL.Minutes()),
		Items:       items,
	}
}

// rtEventText renders one event as a headline and a body line.
func rtEventText(ev rtEvent) (string, string) {
	if ev.Baseline {
		text := fmt.Sprintf("Baseline: %d critic reviews", ev.CriticReviews)
		if ev.AudienceRatings != "" {
			text += ", " + ev.AudienceRatings + " audience ratings"
		}
		// Zero is the unrated sentinel: a side without a score is omitted
		// rather than rendered as "0%".
		parts := make([]string, 0, 2)
		if ev.Tomatometer != 0 {
			parts = append(parts, fmt.Sprintf("Tomatometer %d%%", ev.Tomatometer))
		}
		if ev.Popcornmeter != 0 {
			parts = append(parts, fmt.Sprintf("Popcornmeter %d%%", ev.Popcornmeter))
		}
		if len(parts) == 0 {
			return "Not yet rated", text
		}
		return strings.Join(parts, " · "), text
	}
	parts := make([]string, 0, 3)
	if ev.Tomatometer != ev.PrevTomatometer {
		parts = append(parts, fmt.Sprintf("Tomatometer %d%% → %d%%", ev.PrevTomatometer, ev.Tomatometer))
	}
	if ev.Popcornmeter != ev.PrevPopcornmeter {
		parts = append(parts, fmt.Sprintf("Popcornmeter %d%% → %d%%", ev.PrevPopcornmeter, ev.Popcornmeter))
	}
	if ev.CriticReviews != ev.PrevCriticReviews {
		parts = append(parts, fmt.Sprintf("Critic reviews %d → %d", ev.PrevCriticReviews, ev.CriticReviews))
	}
	title := strings.Join(parts, " · ")
	text := title
	if ev.AudienceRatings != "" {
		text += " · " + ev.AudienceRatings + " audience ratings"
	}
	return title, text
}

// rtEventHTML renders the scorecard link and the changed fields.
func rtEventHTML(snap rtSnapshot, ev rtEvent, pageURL string) string {
	var b strings.Builder
	b.WriteString("<p>")
	if ev.Baseline {
		b.WriteString("Baseline scorecard: ")
	} else {
		b.WriteString("Score change: ")
	}
	if ev.Tomatometer == 0 && ev.Popcornmeter == 0 {
		b.WriteString("not yet rated")
	} else {
		if ev.Tomatometer != 0 {
			b.WriteString(EscapeXML(fmt.Sprintf("Tomatometer %d%%", ev.Tomatometer)))
		}
		if ev.Popcornmeter != 0 {
			if ev.Tomatometer != 0 {
				b.WriteString(" · ")
			}
			b.WriteString(EscapeXML(fmt.Sprintf("Popcornmeter %d%%", ev.Popcornmeter)))
		}
	}
	if ev.CriticReviews > 0 {
		b.WriteString(" · ")
		b.WriteString(EscapeXML(strconv.Itoa(ev.CriticReviews) + " critic reviews"))
	}
	b.WriteString("</p>")
	b.WriteString(`<p><a href="`)
	b.WriteString(EscapeXML(pageURL))
	b.WriteString(`">View on Rotten Tomatoes</a></p>`)
	return b.String()
}

// rtDescription summarises the latest known scorecard.
func rtDescription(snap rtSnapshot) string {
	parts := make([]string, 0, 3)
	if snap.Tomatometer != 0 {
		parts = append(parts, fmt.Sprintf("Tomatometer %d%%", snap.Tomatometer))
	}
	if snap.Popcornmeter != 0 {
		parts = append(parts, fmt.Sprintf("Popcornmeter %d%%", snap.Popcornmeter))
	}
	if len(parts) == 0 {
		return "Rotten Tomatoes scorecard (not yet rated)"
	}
	if snap.CriticReviews > 0 {
		parts = append(parts, fmt.Sprintf("%d critic reviews", snap.CriticReviews))
	}
	return strings.Join(parts, " · ")
}

// rtPageURL is the public title page.
func rtPageURL(kind rottentomatoes.Kind, slug string) string {
	if kind == rottentomatoes.KindTV {
		return "https://www.rottentomatoes.com/tv/" + slug
	}
	return "https://www.rottentomatoes.com/m/" + slug
}

// rtDisplayTitle prefers the stored page title and falls back to the slug.
func rtDisplayTitle(snap rtSnapshot, slug string) string {
	if t := strings.TrimSpace(snap.Title); t != "" {
		return t
	}
	parts := strings.Split(slug, "_")
	for i, p := range parts {
		if p == "" {
			continue
		}
		parts[i] = strings.ToUpper(p[:1]) + p[1:]
	}
	return strings.Join(parts, " ")
}

// rottentomatoesError classifies a provider failure for the HTTP layer.
func rottentomatoesError(err error, target string) error {
	if err == nil {
		return nil
	}
	var we *apperr.Error
	if errors.As(err, &we) {
		return err
	}
	switch {
	case errors.Is(err, rottentomatoes.ErrInvalidKind), errors.Is(err, rottentomatoes.ErrInvalidSlug):
		return &apperr.Error{Code: apperr.CodeBadRequest, Message: fmt.Sprintf("invalid rottentomatoes target %q", target), Err: err}
	case errors.Is(err, rottentomatoes.ErrNotFound):
		return &apperr.Error{Code: apperr.CodeUserNotFound, Message: "rottentomatoes title " + target + " not found", Err: err}
	case errors.Is(err, rottentomatoes.ErrRateLimited):
		return &apperr.Error{Code: apperr.CodeRateLimited, Message: "rottentomatoes rate limited", Err: err}
	case errors.Is(err, rottentomatoes.ErrBlocked):
		return &apperr.Error{Code: apperr.CodeUpstreamBlocked, Message: "rottentomatoes blocked the request for " + target, Err: err}
	case errors.Is(err, rottentomatoes.ErrBadPage), errors.Is(err, rottentomatoes.ErrUpstream):
		return &apperr.Error{Code: apperr.CodeUpstreamUnavailable, Message: "rottentomatoes feed for " + target + " is unavailable", Err: err}
	case errors.Is(err, context.DeadlineExceeded):
		return &apperr.Error{Code: apperr.CodeTimeout, Message: "rottentomatoes feed timed out", Err: err}
	default:
		return &apperr.Error{Code: apperr.CodeNetwork, Message: err.Error(), Err: err}
	}
}
