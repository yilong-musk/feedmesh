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
	"github.com/yilong-musk/feedmesh/internal/letterboxd"
)

const (
	letterboxdFilmTTL       = 6 * time.Hour
	letterboxdFilmRetention = 7 * 24 * time.Hour
	letterboxdFilmMaxEvents = 50
)

// LetterboxdFilmExtra is a community score, distinct from a member's rating.
type LetterboxdFilmExtra struct {
	FilmTitle       string  `json:"film_title"`
	FilmYear        int     `json:"film_year,omitempty"`
	CommunityRating float64 `json:"community_rating,omitempty"`
	RatingCount     int     `json:"rating_count"`
	ReviewCount     int     `json:"review_count"`
	BestRating      int     `json:"best_rating"`
}

type letterboxdFilmEvent struct {
	At     time.Time           `json:"at"`
	Score  LetterboxdFilmExtra `json:"score"`
	Change string              `json:"change,omitempty"`
}

// Store the latest snapshot and its history atomically, independent of limit.
type letterboxdFilmHistory struct {
	CheckedAt time.Time             `json:"checked_at"`
	Events    []letterboxdFilmEvent `json:"events"`
}

// GetLetterboxdFilm returns the current community score followed by older observations.
func (s *Service) GetLetterboxdFilm(ctx context.Context, slug string, limit int, refresh bool) (*Feed, error) {
	if !letterboxd.ValidSlug(slug) {
		return nil, &apperr.Error{Code: apperr.CodeBadRequest, Message: "invalid letterboxd film slug", Err: letterboxd.ErrInvalidUser}
	}
	if s.clients.Letterboxd == nil {
		return nil, &apperr.Error{Code: apperr.CodeInternal, Message: "letterboxd provider is not configured"}
	}

	key := cachekey.Letterboxd.Key("film", slug)
	if !refresh {
		h, _ := s.readStale[letterboxdFilmHistory](key, letterboxdFilmRetention)
		if now := s.now(); len(h.Events) > 0 && now.Sub(h.CheckedAt) < letterboxdFilmTTL {
			f := h.feed(slug, limit, now, false)
			f.Cached = true
			return f, nil
		}
	}
	// Every flight checks upstream. Reload history in case another flight just wrote it.
	history, err, _ := guard.Do(ctx, s.group, key, func() (letterboxdFilmHistory, error) {
		h, _ := s.readStale[letterboxdFilmHistory](key, letterboxdFilmRetention)
		fctx, cancel := detach(ctx)
		defer cancel()
		film, err := s.clients.Letterboxd.Film(fctx, slug)
		if err != nil {
			return h, err
		}
		h.record(LetterboxdFilmExtra{
			FilmTitle: film.Title, FilmYear: film.Year,
			CommunityRating: film.Rating, BestRating: 5,
			RatingCount: film.RatingCount, ReviewCount: film.ReviewCount,
		}, s.now().UTC())
		if s.cache != nil {
			if err := s.cache.Set(key, h, letterboxdFilmRetention); err != nil {
				s.log.Warn("cache write failed", "key", key, "error", err.Error())
			}
		}
		return h, nil
	})
	if err != nil && (len(history.Events) == 0 || callerGone(ctx, err)) {
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			return nil, &apperr.Error{Code: apperr.CodeTimeout, Message: "letterboxd film timed out", Err: err}
		case errors.Is(err, letterboxd.ErrUserNotFound):
			return nil, &apperr.Error{Code: apperr.CodeUserNotFound, Message: "letterboxd film " + slug + " not found", Err: err}
		default:
			return nil, letterboxdError(err, slug)
		}
	}
	return history.feed(slug, limit, s.now(), err != nil), nil
}

func (h *letterboxdFilmHistory) record(score LetterboxdFilmExtra, now time.Time) {
	h.CheckedAt = now
	change := ""
	if len(h.Events) > 0 {
		prev := h.Events[0].Score
		var parts []string
		if prev.CommunityRating != score.CommunityRating {
			parts = append(parts, prev.ratingText()+" → "+score.ratingText())
		}
		if prev.RatingCount != score.RatingCount {
			parts = append(parts, fmt.Sprintf("Ratings %d → %d", prev.RatingCount, score.RatingCount))
		}
		if prev.ReviewCount != score.ReviewCount {
			parts = append(parts, fmt.Sprintf("Reviews %d → %d", prev.ReviewCount, score.ReviewCount))
		}
		if len(parts) == 0 {
			h.Events[0].Score = score
			h.Events = h.recent(now, letterboxdFilmMaxEvents)
			return
		}
		change = strings.Join(parts, " · ")
		// Distinct changes must have distinct RSS IDs even on a coarse clock.
		if !now.After(h.Events[0].At) {
			now = h.Events[0].At.Add(time.Nanosecond)
		}
	}
	h.Events = append([]letterboxdFilmEvent{{At: now, Score: score, Change: change}}, h.Events...)
	h.Events = h.recent(now, letterboxdFilmMaxEvents)
}

func (h letterboxdFilmHistory) recent(now time.Time, limit int) []letterboxdFilmEvent {
	// Keep the current snapshot even when the score has not moved in a week.
	events := h.Events[:min(len(h.Events), limit)]
	for len(events) > 1 && now.Sub(events[len(events)-1].At) >= letterboxdFilmRetention {
		events = events[:len(events)-1]
	}
	return events
}

func (score LetterboxdFilmExtra) ratingText() string {
	if score.CommunityRating <= 0 {
		return "Not yet rated"
	}
	return strconv.FormatFloat(score.CommunityRating, 'f', 2, 64) + "/5"
}

func (h letterboxdFilmHistory) feed(slug string, limit int, now time.Time, degraded bool) *Feed {
	if limit <= 0 {
		limit = 20
	}
	url := letterboxd.DefaultBaseURL + "/film/" + slug + "/"
	score := h.Events[0].Score
	name := letterboxdTitle(letterboxd.Entry{FilmTitle: score.FilmTitle, FilmYear: score.FilmYear})
	f := &Feed{
		UID: "film/" + slug, ScreenName: name, TitleText: name + " on Letterboxd", LinkText: url,
		Description: "Letterboxd community rating changes for " + name + " — " + score.ratingText(),
		FetchedAt:   h.CheckedAt, Degraded: degraded, TTL: int(letterboxdFilmTTL.Minutes()),
	}
	for _, event := range h.recent(now, limit) {
		title := event.Change
		text := fmt.Sprintf("%s · %d ratings · %d reviews", event.Score.ratingText(), event.Score.RatingCount, event.Score.ReviewCount)
		if title == "" {
			title = event.Score.ratingText()
			text = "Baseline: " + text
		}
		f.Items = append(f.Items, Item{
			ID: slug + ":" + event.At.Format(time.RFC3339Nano), Title: title,
			Text: text, HTML: "<p>" + EscapeXML(text) + "</p>",
			// The RSS renderer uses the item URL as its GUID.
			URL:    url + "#rating-" + event.At.Format(time.RFC3339Nano),
			Images: []string{}, CreatedAt: event.At, Extra: event.Score,
		})
	}
	return f
}
