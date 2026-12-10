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
	"github.com/yilong-musk/feedmesh/internal/metacritic"
)

// Metacritic feed bounds and cadence. The backend returns ten reviews per
// request and ignores limit/offset/page, so the request page is the ceiling.
// Scores move slowly and reviews arrive in bursts, so half an hour is a
// sensible freshness window.
const (
	// DefaultMetacriticLimit is the number of reviews returned when the caller
	// is silent.
	DefaultMetacriticLimit = metacritic.MaxReviews
	// MaxMetacriticLimit is the widest answer: one review page.
	MaxMetacriticLimit = metacritic.MaxReviews

	metacriticTTL = 30 * time.Minute
)

// MetacriticTTL is the cache lifetime of one title feed.
func MetacriticTTL() time.Duration { return metacriticTTL }

// metacriticExtra is the provider-specific item metadata published under
// item.extra.
type metacriticExtra struct {
	Type        string  `json:"type"`
	Reviews     string  `json:"reviews"`
	Score       float64 `json:"score,omitempty"`
	ScoreMax    int     `json:"score_max,omitempty"`
	Author      string  `json:"author,omitempty"`
	Publication string  `json:"publication,omitempty"`
	Spoiler     bool    `json:"spoiler,omitempty"`
	ThumbsUp    int     `json:"thumbs_up,omitempty"`
	ThumbsDown  int     `json:"thumbs_down,omitempty"`
	Metascore   float64 `json:"metascore,omitempty"`
	UserScore   float64 `json:"user_score,omitempty"`
}

// GetMetacritic builds one title feed: the newest critic or user reviews with
// the title's score summary in the channel description.
func (s *Service) GetMetacritic(ctx context.Context, media, slug, reviews string, limit int, refresh bool) (*Feed, error) {
	if s.clients.Metacritic == nil {
		return nil, &apperr.Error{Code: apperr.CodeInternal, Message: "metacritic provider is not configured"}
	}
	kind, err := metacritic.NormalizeKind(media)
	if err != nil {
		return nil, metacriticError(err, media)
	}
	title, err := metacritic.NormalizeSlug(slug)
	if err != nil {
		return nil, metacriticError(err, slug)
	}
	stream, err := metacritic.NormalizeReviews(reviews)
	if err != nil {
		return nil, metacriticError(err, reviews)
	}
	if limit <= 0 {
		limit = DefaultMetacriticLimit
	}
	if limit > MaxMetacriticLimit {
		limit = MaxMetacriticLimit
	}

	key := cachekey.Metacritic.Key(string(kind), title, string(stream))
	res, cached, degraded, err := fetchCached(ctx, s, key, metacriticTTL, refresh,
		func(ctx context.Context) (*metacritic.Result, error) {
			return s.clients.Metacritic.Feed(ctx, kind, title, stream)
		})
	if err != nil {
		return nil, metacriticError(err, string(kind)+"/"+title)
	}
	return metacriticFeed(res, kind, stream, limit, cached, degraded), nil
}

// metacriticFeed maps one title read onto the unified feed model.
func metacriticFeed(res *metacritic.Result, kind metacritic.Kind, stream metacritic.ReviewKind, limit int, cached, degraded bool) *Feed {
	if res == nil {
		return &Feed{Items: []Item{}, Cached: cached, Degraded: degraded}
	}
	n := len(res.Reviews)
	if limit < n {
		n = limit
	}
	items := make([]Item, 0, n)
	pageURL := metacriticPageURL(kind, res.Product.Slug)
	for _, r := range res.Reviews[:n] {
		link := safeURLString(r.URL)
		if link == "" {
			link = pageURL
			if stream == metacritic.ReviewsUser {
				link += "user-reviews/"
			}
		}
		created := r.Date
		if created.IsZero() {
			created = res.FetchedAt
		}
		id := strings.TrimSpace(r.ID)
		if id == "" {
			id = strings.Join([]string{string(kind), res.Product.Slug, string(stream), r.Author, metacriticDay(r.Date)}, ":")
		}
		items = append(items, Item{
			ID:        id,
			Title:     metacriticReviewTitle(res.Product.Title, stream, r),
			Author:    metacriticReviewAuthor(r),
			Text:      r.Quote,
			HTML:      metacriticReviewHTML(r, stream, pageURL),
			URL:       link,
			Images:    []string{},
			CreatedAt: created.UTC(),
			Extra: metacriticExtra{
				Type:        string(kind),
				Reviews:     string(stream),
				Score:       r.Score,
				ScoreMax:    metacriticScoreMax(stream),
				Author:      r.Author,
				Publication: r.Publication,
				Spoiler:     r.Spoiler,
				ThumbsUp:    r.ThumbsUp,
				ThumbsDown:  r.ThumbsDown,
				Metascore:   res.Product.Metascore,
				UserScore:   res.Product.UserScore,
			},
		})
	}
	label := "critic reviews"
	if stream == metacritic.ReviewsUser {
		label = "user reviews"
	}
	return &Feed{
		UID:         string(kind) + "/" + res.Product.Slug + "/" + string(stream),
		ScreenName:  res.Product.Title,
		Description: metacriticDescription(res.Product),
		FetchedAt:   res.FetchedAt.UTC(),
		Cached:      cached,
		Degraded:    degraded,
		TitleText:   res.Product.Title + " — Metacritic " + label,
		LinkText:    pageURL,
		TTL:         int(metacriticTTL.Minutes()),
		Items:       items,
	}
}

// metacriticReviewTitle renders one review's headline: the title, the score and
// the reviewer.
func metacriticReviewTitle(title string, stream metacritic.ReviewKind, r metacritic.Review) string {
	parts := make([]string, 0, 3)
	parts = append(parts, title)
	if r.Score > 0 {
		parts = append(parts, strconv.FormatFloat(r.Score, 'f', -1, 64)+"/"+strconv.Itoa(metacriticScoreMax(stream)))
	}
	if author := metacriticReviewAuthor(r); author != "" {
		parts = append(parts, author)
	}
	return strings.Join(parts, " — ")
}

// metacriticReviewAuthor joins the reviewer and the outlet for critics.
func metacriticReviewAuthor(r metacritic.Review) string {
	switch {
	case r.Author != "" && r.Publication != "":
		return r.Author + " (" + r.Publication + ")"
	case r.Author != "":
		return r.Author
	default:
		return r.Publication
	}
}

// metacriticReviewHTML renders the quote, the attribution and the source link.
func metacriticReviewHTML(r metacritic.Review, stream metacritic.ReviewKind, pageURL string) string {
	var b strings.Builder
	b.WriteString("<blockquote><p>")
	b.WriteString(EscapeXML(r.Quote))
	b.WriteString("</p></blockquote>")
	meta := make([]string, 0, 3)
	if r.Score > 0 {
		meta = append(meta, strconv.FormatFloat(r.Score, 'f', -1, 64)+"/"+strconv.Itoa(metacriticScoreMax(stream)))
	}
	if author := metacriticReviewAuthor(r); author != "" {
		meta = append(meta, EscapeXML(author))
	}
	if day := metacriticDay(r.Date); day != "" {
		meta = append(meta, EscapeXML(day))
	}
	if r.Spoiler {
		meta = append(meta, "Spoiler")
	}
	if len(meta) > 0 {
		b.WriteString("<p>")
		b.WriteString(strings.Join(meta, " · "))
		b.WriteString("</p>")
	}
	if link := safeURLString(r.URL); link != "" {
		b.WriteString(`<p><a href="`)
		b.WriteString(EscapeXML(link))
		b.WriteString(`">Read the full review</a></p>`)
	} else {
		b.WriteString(`<p><a href="`)
		b.WriteString(EscapeXML(pageURL + "user-reviews/"))
		b.WriteString(`">Read user reviews on Metacritic</a></p>`)
	}
	return b.String()
}

// metacriticDescription summarises the scores for the channel description.
func metacriticDescription(p metacritic.Product) string {
	parts := make([]string, 0, 3)
	if p.Metascore > 0 {
		parts = append(parts, "Metascore "+strconv.FormatFloat(p.Metascore, 'f', -1, 64)+"/100 ("+strconv.Itoa(p.CriticReviews)+" critic reviews)")
	}
	if p.UserScore > 0 {
		parts = append(parts, "User score "+strconv.FormatFloat(p.UserScore, 'f', -1, 64)+"/10 ("+strconv.Itoa(p.UserReviews)+" ratings)")
	}
	if p.Sentiment != "" {
		parts = append(parts, p.Sentiment)
	}
	if len(parts) == 0 {
		return "Metacritic reviews for " + p.Title
	}
	return strings.Join(parts, " · ")
}

// metacriticPageURL is the public page of one title.
func metacriticPageURL(kind metacritic.Kind, slug string) string {
	switch kind {
	case metacritic.KindMovie:
		return "https://www.metacritic.com/movie/" + slug + "/"
	case metacritic.KindGame:
		return "https://www.metacritic.com/game/" + slug + "/"
	case metacritic.KindShow:
		return "https://www.metacritic.com/tv/" + slug + "/"
	default:
		return "https://www.metacritic.com/"
	}
}

// metacriticScoreMax is the scale of one review stream.
func metacriticScoreMax(stream metacritic.ReviewKind) int {
	if stream == metacritic.ReviewsUser {
		return 10
	}
	return 100
}

// metacriticDay formats a review date, or "" when the backend has none.
func metacriticDay(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format("2006-01-02")
}

// metacriticError classifies a provider failure for the HTTP layer.
func metacriticError(err error, target string) error {
	if err == nil {
		return nil
	}
	var we *apperr.Error
	if errors.As(err, &we) {
		return err
	}
	switch {
	case errors.Is(err, metacritic.ErrInvalidKind), errors.Is(err, metacritic.ErrInvalidSlug),
		errors.Is(err, metacritic.ErrInvalidReviews):
		return &apperr.Error{Code: apperr.CodeBadRequest, Message: fmt.Sprintf("invalid metacritic target %q", target), Err: err}
	case errors.Is(err, metacritic.ErrNotFound):
		return &apperr.Error{Code: apperr.CodeUserNotFound, Message: "metacritic title " + target + " not found", Err: err}
	case errors.Is(err, metacritic.ErrRateLimited):
		return &apperr.Error{Code: apperr.CodeRateLimited, Message: "metacritic rate limited", Err: err}
	case errors.Is(err, metacritic.ErrBlocked):
		return &apperr.Error{Code: apperr.CodeUpstreamBlocked, Message: "metacritic blocked the request for " + target, Err: err}
	case errors.Is(err, metacritic.ErrBadResponse), errors.Is(err, metacritic.ErrUpstream):
		return &apperr.Error{Code: apperr.CodeUpstreamUnavailable, Message: "metacritic feed for " + target + " is unavailable", Err: err}
	case errors.Is(err, context.DeadlineExceeded):
		return &apperr.Error{Code: apperr.CodeTimeout, Message: "metacritic feed timed out", Err: err}
	default:
		return &apperr.Error{Code: apperr.CodeNetwork, Message: err.Error(), Err: err}
	}
}
