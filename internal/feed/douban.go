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

// doubanSubjectResult is one cached subject read. The subject is cached
// separately from its comment page so a rating-only consumer never pays for
// the page and a narrow comment request does not pin the cache at that width.
type doubanSubjectResult struct {
	Subject   douban.Subject `json:"subject"`
	FetchedAt time.Time      `json:"fetched_at"`
}

// doubanResult is one rendered subject feed.
type doubanResult struct {
	Subject             douban.Subject
	Comments            []douban.Comment
	Total               int
	FetchedAt           time.Time
	CommentsUnavailable bool
}

// GetDouban builds one subject feed: short comments by default, long reviews
// through ?type=review. ratingOnly skips the comment page and serves only the
// subject's rating; it is the cheap path for score consumers.
func (s *Service) GetDouban(ctx context.Context, kindRaw, idRaw, reviewsRaw string, limit int, refresh, ratingOnly bool) (*Feed, error) {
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
	maxLimit := MaxDoubanLimit
	if stream == douban.ReviewsLong {
		maxLimit = douban.MaxLongLimit
	}
	if limit > maxLimit {
		limit = maxLimit
	}

	subject, subjectCached, subjectDegraded, err := s.getDoubanSubject(ctx, kind, id, refresh)
	if err != nil {
		s.log.Warn("douban subject read failed",
			"kind", string(kind), "id", id, "rating_only", ratingOnly, "error", err.Error())
		return nil, doubanError(err, string(kind)+"/"+id)
	}
	if ratingOnly {
		return doubanFeedRating(subject, kind, subjectCached, subjectDegraded), nil
	}

	// The page width follows the request. A limit=1 consumer therefore reads
	// one comment, not the whole fifty-comment page; a later wider request
	// widens the cached page through fetchCachedList.
	commentsKey := cachekey.Douban.Key("comments", string(kind), id, string(stream))
	page, commentsCached, commentsDegraded, err := fetchCachedList(ctx, s, commentsKey, doubanTTL, refresh, limit,
		func(ctx context.Context, n int) ([]douban.Comment, error) {
			comments, _, cerr := s.clients.Douban.Comments(ctx, kind, id, stream, 0, n)
			return comments, cerr
		})
	if err != nil {
		// A caller that disconnected gets no synthetic answer.
		if errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			return nil, doubanError(err, string(kind)+"/"+id)
		}
		// The subject (and its rating) is still useful when the comment page
		// is slow or down: serve it marked degraded instead of a 5xx.
		s.log.Warn("douban comments read failed, serving the subject rating",
			"kind", string(kind), "id", id, "stream", string(stream), "error", err.Error())
		return doubanFeed(&doubanResult{
			Subject:             subject.Subject,
			FetchedAt:           subject.FetchedAt,
			CommentsUnavailable: true,
		}, kind, stream, limit, subjectCached, true), nil
	}

	total := subject.Subject.CommentCount
	if stream == douban.ReviewsLong {
		total = subject.Subject.ReviewCount
	}
	if total == 0 {
		total = len(page.Items)
	}
	fetchedAt := page.FetchedAt
	if fetchedAt.IsZero() {
		fetchedAt = subject.FetchedAt
	}
	return doubanFeed(&doubanResult{
		Subject:   subject.Subject,
		Comments:  page.Items,
		Total:     total,
		FetchedAt: fetchedAt,
	}, kind, stream, limit, subjectCached && commentsCached, subjectDegraded || commentsDegraded), nil
}

// getDoubanSubject reads and caches the subject alone.
func (s *Service) getDoubanSubject(ctx context.Context, kind douban.Kind, id string, refresh bool) (*doubanSubjectResult, bool, bool, error) {
	key := cachekey.Douban.Key("subject", string(kind), id)
	return fetchCached(ctx, s, key, doubanTTL, refresh,
		func(ctx context.Context) (*doubanSubjectResult, error) {
			subject, err := s.clients.Douban.Subject(ctx, kind, id)
			if err != nil {
				return nil, err
			}
			return &doubanSubjectResult{Subject: *subject, FetchedAt: time.Now().UTC()}, nil
		})
}

// GetDoubanSearch resolves a name and serves the first match's feed.
func (s *Service) GetDoubanSearch(ctx context.Context, query, kindRaw string, limit int, refresh, ratingOnly bool) (*Feed, error) {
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
	return s.GetDouban(ctx, string(kind), items[0].ID, "", limit, refresh, ratingOnly)
}

// doubanFeedRating renders the subject-only feed used by rating_only. It has
// no items: the rating lives in the channel description.
func doubanFeedRating(res *doubanSubjectResult, kind douban.Kind, cached, degraded bool) *Feed {
	if res == nil {
		return &Feed{Items: []Item{}, Cached: cached, Degraded: degraded}
	}
	name := doubanSubjectName(res.Subject)
	return &Feed{
		UID:         string(kind) + "/" + res.Subject.ID + "/rating",
		ScreenName:  name,
		Description: doubanRatingDescription(res.Subject),
		FetchedAt:   res.FetchedAt.UTC(),
		Cached:      cached,
		Degraded:    degraded,
		TitleText:   name + " — Douban rating",
		LinkText:    doubanPageURL(kind, res.Subject.ID),
		TTL:         int(doubanTTL.Minutes()),
		Items:       []Item{},
	}
}

// doubanRatingDescription is the subject-only summary: no comment count.
func doubanRatingDescription(s douban.Subject) string {
	parts := make([]string, 0, 2)
	if s.Rating > 0 {
		parts = append(parts, "Douban rating "+trimFloat(s.Rating)+"/10")
	} else {
		parts = append(parts, "Douban rating unavailable")
	}
	if s.Votes > 0 {
		parts = append(parts, commaInt(int64(s.Votes))+" ratings")
	}
	return strings.Join(parts, " · ")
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
	source := ""
	if res.CommentsUnavailable {
		source = "subject"
	}
	return &Feed{
		UID:         string(kind) + "/" + res.Subject.ID + "/" + string(stream),
		ScreenName:  name,
		Description: doubanDescription(res.Subject, stream, res.Total, res.CommentsUnavailable),
		FetchedAt:   res.FetchedAt.UTC(),
		Cached:      cached,
		Degraded:    degraded,
		Source:      source,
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
func doubanDescription(s douban.Subject, stream douban.Reviews, total int, unavailable bool) string {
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
	if unavailable {
		parts = append(parts, label+" unavailable")
	} else {
		parts = append(parts, commaInt(int64(total))+" "+label)
	}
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
	case errors.Is(err, context.DeadlineExceeded):
		return &apperr.Error{Code: apperr.CodeTimeout, Message: "douban feed timed out", Err: err}
	case errors.Is(err, context.Canceled):
		return &apperr.Error{Code: apperr.CodeNetwork, Message: "douban request canceled", Err: err}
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
	default:
		return &apperr.Error{Code: apperr.CodeNetwork, Message: err.Error(), Err: err}
	}
}
