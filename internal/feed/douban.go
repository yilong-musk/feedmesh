package feed

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yilong-musk/feedmesh/internal/apperr"
	"github.com/yilong-musk/feedmesh/internal/cachekey"
	"github.com/yilong-musk/feedmesh/internal/douban"
)

// Douban feeds carry one subject's short comments or long reviews, read from
// the mobile rexxar API. The desktop pages answer a security redirect, so the
// provider only speaks JSON.
const (
	// DefaultDoubanLimit is the number of items returned when the caller is
	// silent.
	DefaultDoubanLimit = douban.DefaultLimit
	// MaxDoubanLimit is one full API page.
	MaxDoubanLimit = douban.MaxLimit

	doubanTTL = 10 * time.Minute
)

// DoubanTTL is the cache lifetime of one subject feed.
func DoubanTTL() time.Duration { return doubanTTL }

// doubanExtra is the provider-specific item metadata.
type doubanExtra struct {
	Kind          string  `json:"kind"`
	SubjectID     string  `json:"subject_id"`
	Reviews       string  `json:"reviews"`
	Rating        float64 `json:"rating,omitempty"`
	RatingScale   int     `json:"rating_scale,omitempty"`
	SubjectRating float64 `json:"subject_rating,omitempty"`
	Author        string  `json:"author,omitempty"`
	IPLocation    string  `json:"ip_location,omitempty"`
	Status        string  `json:"status,omitempty"`
	CommentsCount int     `json:"comments_count,omitempty"`
	UsefulCount   int     `json:"useful_count,omitempty"`
}

// doubanResult is one cached subject read.
type doubanResult struct {
	Subject   douban.Subject
	Comments  []douban.Comment
	Total     int
	FetchedAt time.Time
}

// GetDouban builds one subject feed: short comments by default, long reviews
// through ?type=review.
func (s *Service) GetDouban(ctx context.Context, kindRaw, idRaw, reviewsRaw string, limit int, refresh bool) (*Feed, error) {
	if s.clients.Douban == nil {
		return nil, &apperr.Error{Code: apperr.CodeInternal, Message: "douban provider is not configured"}
	}
	kind, err := douban.NormalizeKind(kindRaw)
	if err != nil {
		return nil, doubanError(err, kindRaw)
	}
	id, err := douban.NormalizeID(idRaw)
	if err != nil {
		return nil, doubanError(err, idRaw)
	}
	stream, err := douban.NormalizeReviews(reviewsRaw)
	if err != nil {
		return nil, doubanError(err, reviewsRaw)
	}
	if limit <= 0 {
		limit = DefaultDoubanLimit
	}
	if limit > MaxDoubanLimit {
		limit = MaxDoubanLimit
	}

	key := cachekey.Douban.Key("feed", string(kind), id, string(stream))
	res, cached, degraded, err := fetchCached(ctx, s, key, doubanTTL, refresh,
		func(ctx context.Context) (*doubanResult, error) {
			subject, err := s.clients.Douban.Subject(ctx, kind, id)
			if err != nil {
				return nil, err
			}
			// Always read a full page so a narrow first request cannot pin
			// the cache at that width.
			comments, total, err := s.clients.Douban.Comments(ctx, kind, id, stream, 0, douban.MaxLimit)
			if err != nil {
				return nil, err
			}
			return &doubanResult{Subject: *subject, Comments: comments, Total: total, FetchedAt: time.Now().UTC()}, nil
		})
	if err != nil {
		return nil, doubanError(err, string(kind)+"/"+id)
	}
	return doubanFeed(res, kind, stream, limit, cached, degraded), nil
}

// GetDoubanSearch resolves a name and serves the first match's feed.
func (s *Service) GetDoubanSearch(ctx context.Context, query, kindRaw string, limit int, refresh bool) (*Feed, error) {
	if s.clients.Douban == nil {
		return nil, &apperr.Error{Code: apperr.CodeInternal, Message: "douban provider is not configured"}
	}
	q := strings.TrimSpace(query)
	if q == "" || len(q) > 200 {
		return nil, &apperr.Error{Code: apperr.CodeBadRequest, Message: "invalid douban query"}
	}
	kind, err := douban.NormalizeKind(kindRaw)
	if err != nil {
		return nil, doubanError(err, kindRaw)
	}
	items, err := s.clients.Douban.Search(ctx, q, kind)
	if err != nil {
		return nil, doubanError(err, q)
	}
	if len(items) == 0 {
		return nil, &apperr.Error{Code: apperr.CodeUserNotFound, Message: "douban has no match for " + q}
	}
	return s.GetDouban(ctx, string(kind), items[0].ID, "", limit, refresh)
}

// doubanFeed maps one subject read onto the unified feed model.
func doubanFeed(res *doubanResult, kind douban.Kind, stream douban.Reviews, limit int, cached, degraded bool) *Feed {
	if res == nil {
		return &Feed{Items: []Item{}, Cached: cached, Degraded: degraded}
	}
	n := len(res.Comments)
	if limit < n {
		n = limit
	}
	items := make([]Item, 0, n)
	pageURL := doubanPageURL(kind, res.Subject.ID)
	for _, c := range res.Comments[:n] {
		created := c.CreatedAt
		if created.IsZero() {
			created = res.FetchedAt
		}
		link := safeURLString(c.URL)
		if link == "" {
			link = pageURL
		}
		images := make([]string, 0, len(c.Photos))
		for _, p := range c.Photos {
			if u := safeURLString(p); u != "" {
				images = append(images, u)
			}
		}
		items = append(items, Item{
			ID:        c.ID,
			Title:     doubanCommentTitle(res.Subject.Title, c),
			Author:    c.Author,
			Text:      c.Text,
			HTML:      doubanCommentHTML(c, pageURL),
			URL:       link,
			Images:    images,
			CreatedAt: created.UTC(),
			Extra: doubanExtra{
				Kind:          string(kind),
				SubjectID:     res.Subject.ID,
				Reviews:       string(stream),
				Rating:        c.Rating,
				RatingScale:   doubanRatingScale(stream),
				SubjectRating: res.Subject.Rating,
				Author:        c.Author,
				IPLocation:    c.IPLocation,
				Status:        c.Status,
				CommentsCount: c.CommentsCount,
				UsefulCount:   c.UsefulCount,
			},
		})
	}
	name := doubanSubjectName(res.Subject)
	label := "comments"
	if stream == douban.ReviewsLong {
		label = "reviews"
	}
	return &Feed{
		UID:         string(kind) + "/" + res.Subject.ID + "/" + string(stream),
		ScreenName:  name,
		Description: doubanDescription(res.Subject, stream, res.Total),
		FetchedAt:   res.FetchedAt.UTC(),
		Cached:      cached,
		Degraded:    degraded,
		TitleText:   name + " — Douban " + label,
		LinkText:    pageURL,
		TTL:         int(doubanTTL.Minutes()),
		Items:       items,
	}
}

// doubanSubjectName renders "Title (Year)".
func doubanSubjectName(s douban.Subject) string {
	if s.Year != "" {
		return s.Title + " (" + s.Year + ")"
	}
	return s.Title
}

// doubanCommentTitle is the item headline: the author and a snippet of the
// comment, or the review title.
func doubanCommentTitle(subject string, c douban.Comment) string {
	if c.Title != "" {
		return c.Title
	}
	text := []rune(strings.TrimSpace(c.Text))
	if len(text) > 42 {
		text = append(text[:42], '…')
	}
	if c.Author != "" {
		return c.Author + ": " + string(text)
	}
	return string(text)
}

// doubanCommentHTML renders the body with its rating and attribution.
func doubanCommentHTML(c douban.Comment, pageURL string) string {
	var b strings.Builder
	b.WriteString("<p>")
	b.WriteString(EscapeXML(c.Text))
	b.WriteString("</p>")
	meta := make([]string, 0, 4)
	if c.Rating > 0 {
		meta = append(meta, fmt.Sprintf("%s/5", trimFloat(c.Rating)))
	}
	if c.Author != "" {
		meta = append(meta, EscapeXML(c.Author))
	}
	if day := c.CreatedAt.Format("2006-01-02"); day != "0001-01-01" {
		meta = append(meta, EscapeXML(day))
	}
	if c.IPLocation != "" {
		meta = append(meta, "IP "+EscapeXML(c.IPLocation))
	}
	if len(meta) > 0 {
		b.WriteString("<p>")
		b.WriteString(strings.Join(meta, " · "))
		b.WriteString("</p>")
	}
	b.WriteString(`<p><a href="`)
	b.WriteString(EscapeXML(pageURL))
	b.WriteString(`">View on Douban</a></p>`)
	return b.String()
}

// doubanDescription summarises the subject.
func doubanDescription(s douban.Subject, stream douban.Reviews, total int) string {
	parts := make([]string, 0, 3)
	if s.Rating > 0 {
		parts = append(parts, "Douban rating "+trimFloat(s.Rating)+"/10")
	}
	if s.Votes > 0 {
		parts = append(parts, commaInt(int64(s.Votes))+" ratings")
	}
	label := "comments"
	if stream == douban.ReviewsLong {
		label = "reviews"
	}
	parts = append(parts, commaInt(int64(total))+" "+label)
	return strings.Join(parts, " · ")
}

// doubanPageURL is the public subject page.
func doubanPageURL(kind douban.Kind, id string) string {
	var host string
	switch kind {
	case douban.KindBook:
		host = "book.douban.com"
	case douban.KindMusic:
		host = "music.douban.com"
	default:
		host = "movie.douban.com"
	}
	return "https://" + host + "/subject/" + id + "/"
}

// doubanRatingScale is the raw scale of one review stream: short comments and
// long reviews both rate out of five.
func doubanRatingScale(douban.Reviews) int { return 5 }

// doubanError classifies a provider failure for the HTTP layer.
func doubanError(err error, target string) error {
	if err == nil {
		return nil
	}
	var we *apperr.Error
	if errors.As(err, &we) {
		return err
	}
	switch {
	case errors.Is(err, douban.ErrInvalidKind), errors.Is(err, douban.ErrInvalidID),
		errors.Is(err, douban.ErrInvalidReviews):
		return &apperr.Error{Code: apperr.CodeBadRequest, Message: fmt.Sprintf("invalid douban target %q", target), Err: err}
	case errors.Is(err, douban.ErrNotFound):
		return &apperr.Error{Code: apperr.CodeUserNotFound, Message: "douban subject " + target + " not found", Err: err}
	case errors.Is(err, douban.ErrRateLimited):
		return &apperr.Error{Code: apperr.CodeRateLimited, Message: "douban rate limited", Err: err}
	case errors.Is(err, douban.ErrBlocked):
		return &apperr.Error{Code: apperr.CodeUpstreamBlocked, Message: "douban blocked the request for " + target, Err: err}
	case errors.Is(err, douban.ErrBadRequest):
		return &apperr.Error{Code: apperr.CodeUpstreamUnavailable, Message: "douban rejected the request for " + target, Err: err}
	case errors.Is(err, douban.ErrBadResponse), errors.Is(err, douban.ErrUpstream):
		return &apperr.Error{Code: apperr.CodeUpstreamUnavailable, Message: "douban feed for " + target + " is unavailable", Err: err}
	case errors.Is(err, context.DeadlineExceeded):
		return &apperr.Error{Code: apperr.CodeTimeout, Message: "douban feed timed out", Err: err}
	default:
		return &apperr.Error{Code: apperr.CodeNetwork, Message: err.Error(), Err: err}
	}
}
