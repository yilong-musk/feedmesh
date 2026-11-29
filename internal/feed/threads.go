package feed

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/yilong-musk/feedmesh/internal/apperr"
	"github.com/yilong-musk/feedmesh/internal/cachekey"
	"github.com/yilong-musk/feedmesh/internal/threads"
)

// Threads feed bounds. One profile page embeds only the recent posts.
const (
	// DefaultThreadsLimit is the number of posts returned when the caller is silent.
	DefaultThreadsLimit = threads.DefaultLimit
	// MaxThreadsLimit is the widest answer. The page does not page past its embed.
	MaxThreadsLimit = threads.MaxLimit

	threadsTTL = 10 * time.Minute
)

// ThreadsTTL is the cache lifetime of one profile.
func ThreadsTTL() time.Duration { return threadsTTL }

// ThreadsProfile is the provider the Threads feed needs; tests substitute
// their own implementation.
type ThreadsProfile interface {
	Profile(ctx context.Context, user string, limit int) (*threads.Result, error)
}

// ThreadsExtra is the provider-specific item metadata.
type ThreadsExtra struct {
	Likes int64 `json:"likes,omitempty"`
}

// GetThreads builds a profile feed from the public Threads page.
func (s *Service) GetThreads(ctx context.Context, user string, limit int, refresh bool) (*Feed, error) {
	if s.clients.Threads == nil {
		return nil, &apperr.Error{Code: apperr.CodeInternal, Message: "threads provider is not configured"}
	}
	parsed, err := threads.ParseUser(user)
	if err != nil {
		return nil, &apperr.Error{Code: apperr.CodeBadRequest, Message: "invalid threads user " + strings.TrimSpace(user), Err: err}
	}
	if limit <= 0 {
		limit = DefaultThreadsLimit
	}
	if limit > MaxThreadsLimit {
		limit = MaxThreadsLimit
	}
	key := cachekey.Threads.Key("user", parsed)
	res, cached, degraded, err := fetchCached(ctx, s, key, threadsTTL, refresh,
		func(ctx context.Context) (*threads.Result, error) {
			return s.clients.Threads.Profile(ctx, parsed, threads.MaxLimit)
		})
	if err != nil {
		return nil, threadsError(err, parsed)
	}
	if res == nil {
		return nil, &apperr.Error{Code: apperr.CodeInternal, Message: "threads provider returned no result"}
	}
	return threadsFeed(res, limit, cached, degraded), nil
}

func threadsFeed(res *threads.Result, limit int, cached, degraded bool) *Feed {
	name := strings.TrimSpace(res.FullName)
	if name == "" {
		name = res.Username
	}
	title := name + " on Threads"
	description := strings.TrimSpace(res.Biography)
	if description == "" {
		description = "Threads posts by @" + res.Username
	}
	link := safeURLString(res.Link)
	if link == "" {
		link = "https://www.threads.com/@" + res.Username
	}
	n := len(res.Posts)
	if limit < n {
		n = limit
	}
	items := make([]Item, 0, n)
	for _, p := range res.Posts[:n] {
		permalink := safeURLString(p.URL)
		if permalink == "" {
			continue
		}
		text := strings.TrimSpace(p.Text)
		itemTitle := text
		if itemTitle == "" {
			itemTitle = "(no content)"
		}
		images := make([]string, 0, len(p.Images))
		for _, raw := range p.Images {
			if u := safeURLString(raw); u != "" {
				images = append(images, u)
			}
		}
		var video *Video
		if u := safeURLString(p.Video); u != "" {
			video = &Video{URL: u, MIME: "video/mp4"}
		}
		created := p.Published
		if created.IsZero() {
			created = res.FetchedAt
		} else {
			created = created.UTC()
		}
		author := strings.TrimSpace(p.Author)
		if author == "" {
			author = p.Username
		}
		var extra any
		if p.Likes > 0 {
			extra = &ThreadsExtra{Likes: p.Likes}
		}
		items = append(items, Item{
			ID:        p.ID,
			Title:     itemTitle,
			Author:    author,
			Text:      text,
			HTML:      threadsHTML(permalink, images, text),
			URL:       permalink,
			Images:    images,
			Video:     video,
			CreatedAt: created,
			Extra:     extra,
		})
	}
	return &Feed{
		UID:         res.Username,
		ScreenName:  name,
		Description: description,
		FetchedAt:   res.FetchedAt.UTC(),
		Cached:      cached,
		Degraded:    degraded,
		TitleText:   title,
		LinkText:    link,
		TTL:         int(threadsTTL.Minutes()),
		Items:       items,
	}
}

func threadsHTML(permalink string, images []string, text string) string {
	var b strings.Builder
	for _, image := range images {
		writeImage(&b, image, "", "")
	}
	if text != "" {
		b.WriteString("<p>")
		b.WriteString(EscapeXML(text))
		b.WriteString("</p>")
	}
	b.WriteString(`<p><a href="`)
	b.WriteString(EscapeXML(permalink))
	b.WriteString(`">View on Threads</a></p>`)
	return b.String()
}

func threadsError(err error, user string) error {
	if err == nil {
		return nil
	}
	var we *apperr.Error
	if errors.As(err, &we) {
		return err
	}
	switch {
	case errors.Is(err, threads.ErrInvalidUser):
		return &apperr.Error{Code: apperr.CodeBadRequest, Message: "invalid threads user " + user, Err: err}
	case errors.Is(err, threads.ErrUserNotFound):
		return &apperr.Error{Code: apperr.CodeUserNotFound, Message: "threads user " + user + " not found", Err: err}
	case errors.Is(err, threads.ErrRateLimited):
		return &apperr.Error{Code: apperr.CodeRateLimited, Message: "threads rate limited", Err: err}
	case errors.Is(err, threads.ErrBlocked):
		return &apperr.Error{Code: apperr.CodeUpstreamBlocked, Message: "threads blocked the request", Err: err}
	case errors.Is(err, threads.ErrUnexpectedPage):
		return &apperr.Error{Code: apperr.CodeUpstreamUnavailable, Message: "threads profile for " + user + " did not include posts", Err: err}
	case errors.Is(err, context.DeadlineExceeded):
		return &apperr.Error{Code: apperr.CodeTimeout, Message: "threads profile timed out", Err: err}
	case errors.Is(err, threads.ErrUpstream):
		return &apperr.Error{Code: apperr.CodeUpstreamUnavailable, Message: "threads profile for " + user + " is unavailable", Err: err}
	default:
		return &apperr.Error{Code: apperr.CodeNetwork, Message: err.Error(), Err: err}
	}
}
