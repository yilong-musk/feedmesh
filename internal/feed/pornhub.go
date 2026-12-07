package feed

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/yilong-musk/feedmesh/internal/apperr"
	"github.com/yilong-musk/feedmesh/internal/cachekey"
	"github.com/yilong-musk/feedmesh/internal/pornhub"
)

// Pornhub feed bounds. One listing page renders 33 cards and the client reads
// at most three pages.
const (
	// DefaultPornhubLimit is the number of videos returned when the caller is silent.
	DefaultPornhubLimit = pornhub.DefaultLimit
	// MaxPornhubLimit is the widest answer.
	MaxPornhubLimit = pornhub.MaxLimit

	// pornhubTTL keeps the listing fresh enough for a hub feed without
	// hammering the site; the page has no publish dates, so longer caching
	// buys nothing.
	pornhubTTL = 30 * time.Minute
)

// PornhubTTL is the cache lifetime of one model listing.
func PornhubTTL() time.Duration { return pornhubTTL }

// PornhubModel is the provider the Pornhub feed needs; tests substitute their
// own implementation.
type PornhubModel interface {
	Model(ctx context.Context, model string, limit int) (*pornhub.Result, error)
}

// GetPornhub builds a model feed from the public listing page.
func (s *Service) GetPornhub(ctx context.Context, model string, limit int, refresh bool) (*Feed, error) {
	if s.clients.Pornhub == nil {
		return nil, &apperr.Error{Code: apperr.CodeInternal, Message: "pornhub provider is not configured"}
	}
	slug, err := pornhub.ParseModel(model)
	if err != nil {
		return nil, &apperr.Error{Code: apperr.CodeBadRequest, Message: "invalid pornhub model " + strconv.Quote(strings.TrimSpace(model)), Err: err}
	}
	if limit <= 0 {
		limit = DefaultPornhubLimit
	}
	if limit > MaxPornhubLimit {
		limit = MaxPornhubLimit
	}
	key := cachekey.Pornhub.Key("model", slug)
	res, cached, degraded, err := fetchCached(ctx, s, key, pornhubTTL, refresh,
		func(ctx context.Context) (*pornhub.Result, error) {
			return s.clients.Pornhub.Model(ctx, slug, MaxPornhubLimit)
		})
	if err != nil {
		return nil, pornhubError(err, slug)
	}
	if res == nil {
		return nil, &apperr.Error{Code: apperr.CodeInternal, Message: "pornhub provider returned no result"}
	}
	return pornhubFeed(res, limit, cached, degraded), nil
}

func pornhubFeed(res *pornhub.Result, limit int, cached, degraded bool) *Feed {
	name := strings.TrimSpace(res.Model)
	if name == "" {
		name = res.Slug
	}
	link := "https://www.pornhub.com/model/" + res.Slug
	n := len(res.Videos)
	if limit < n {
		n = limit
	}
	items := make([]Item, 0, n)
	for _, v := range res.Videos[:n] {
		videoURL := safeURLString(v.URL)
		if videoURL == "" {
			continue
		}
		thumb := safeURLString(v.Thumbnail)
		var images []string
		if thumb != "" {
			images = append(images, thumb)
		}
		created := res.FetchedAt
		if created.IsZero() {
			created = time.Now().UTC()
		}
		var video *Video
		if thumb != "" || v.Duration > 0 || v.Views > 0 {
			video = &Video{
				Thumbnail:  thumb,
				DurationMS: int(v.Duration / time.Millisecond),
				Views:      v.Views,
			}
		}
		items = append(items, Item{
			ID:        v.ID,
			Title:     v.Title,
			Author:    v.Author,
			HTML:      pornhubHTML(videoURL, thumb, v.Duration, v.Views),
			URL:       videoURL,
			Images:    images,
			Video:     video,
			CreatedAt: created.UTC(),
		})
	}
	return &Feed{
		UID:         name,
		ScreenName:  name,
		Description: "Pornhub videos by " + name,
		FetchedAt:   res.FetchedAt,
		Cached:      cached,
		Degraded:    degraded,
		TitleText:   name + " on Pornhub",
		LinkText:    link,
		TTL:         int(pornhubTTL.Minutes()),
		Items:       items,
	}
}

// pornhubHTML renders the item body: the thumbnail, duration and view count,
// then a link to the video page. Adult feeds are expected to carry the
// thumbnail; the title alone would make the feed unreadable.
func pornhubHTML(videoURL, image string, duration time.Duration, views int64) string {
	var b strings.Builder
	if image != "" {
		writeImage(&b, image, "", "")
	}
	var meta []string
	if duration > 0 {
		meta = append(meta, formatDuration(duration.Seconds()))
	}
	if views > 0 {
		meta = append(meta, humanCount(views)+" views")
	}
	if len(meta) > 0 {
		b.WriteString("<p>")
		b.WriteString(EscapeXML(strings.Join(meta, " · ")))
		b.WriteString("</p>")
	}
	b.WriteString(`<p><a href="`)
	b.WriteString(EscapeXML(videoURL))
	b.WriteString(`">Watch on Pornhub</a></p>`)
	return b.String()
}

// humanCount formats a count the way the site does: 232K, 1.2M.
func humanCount(n int64) string {
	switch {
	case n >= 1_000_000_000:
		return trimTrailingZero(float64(n)/1e9) + "B"
	case n >= 1_000_000:
		return trimTrailingZero(float64(n)/1e6) + "M"
	case n >= 1_000:
		return trimTrailingZero(float64(n)/1e3) + "K"
	default:
		return strconv.FormatInt(n, 10)
	}
}

func trimTrailingZero(f float64) string {
	s := strconv.FormatFloat(f, 'f', 1, 64)
	return strings.TrimSuffix(s, ".0")
}

// pornhubError classifies a provider failure for the HTTP layer.
func pornhubError(err error, model string) error {
	if err == nil {
		return nil
	}
	var we *apperr.Error
	if errors.As(err, &we) {
		return err
	}
	switch {
	case errors.Is(err, pornhub.ErrInvalidModel):
		return &apperr.Error{Code: apperr.CodeBadRequest, Message: "invalid pornhub model " + model, Err: err}
	case errors.Is(err, pornhub.ErrModelNotFound):
		return &apperr.Error{Code: apperr.CodeUserNotFound, Message: "pornhub model " + model + " not found", Err: err}
	case errors.Is(err, pornhub.ErrRateLimited):
		return &apperr.Error{Code: apperr.CodeRateLimited, Message: "pornhub rate limited", Err: err}
	case errors.Is(err, pornhub.ErrBlocked):
		return &apperr.Error{Code: apperr.CodeUpstreamBlocked, Message: "pornhub blocked the request", Err: err}
	case errors.Is(err, pornhub.ErrUnexpectedPage):
		return &apperr.Error{Code: apperr.CodeUpstreamUnavailable, Message: "pornhub model " + model + " returned no videos", Err: err}
	case errors.Is(err, context.DeadlineExceeded):
		return &apperr.Error{Code: apperr.CodeTimeout, Message: "pornhub model timed out", Err: err}
	case errors.Is(err, context.Canceled):
		return &apperr.Error{Code: apperr.CodeTimeout, Message: "pornhub request canceled", Err: err}
	default:
		return &apperr.Error{Code: apperr.CodeUpstreamUnavailable, Message: "pornhub upstream unavailable", Err: err}
	}
}
