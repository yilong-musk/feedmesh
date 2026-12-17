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
	"github.com/yilong-musk/feedmesh/internal/onlyfans"
)

const (
	DefaultOnlyFansLimit = 20
	MaxOnlyFansLimit     = onlyfans.MaxLimit
)

func OnlyFansTTL() time.Duration { return 15 * time.Minute }

type onlyFansExtra struct {
	Favorites  int64            `json:"favorites_count"`
	Reactions  map[string]int64 `json:"reactions,omitempty"`
	MediaCount int              `json:"media_count"`
	Locked     bool             `json:"media_locked"`
}

func (s *Service) GetOnlyFans(ctx context.Context, raw string, limit int, refresh bool) (*Feed, error) {
	user, err := onlyfans.ParseUser(raw)
	if err != nil {
		return nil, err
	}
	if s.clients.OnlyFans == nil {
		return nil, &apperr.Error{Code: apperr.CodeInternal, Message: "onlyfans provider is not configured"}
	}
	if limit < 1 {
		limit = DefaultOnlyFansLimit
	}
	limit = min(limit, MaxOnlyFansLimit)
	entry, cached, degraded, err := fetchCachedList(ctx, s, cachekey.OnlyFans.Key("user", user), OnlyFansTTL(), refresh, limit, func(ctx context.Context, n int) ([]onlyfans.Post, error) {
		return s.clients.OnlyFans.Posts(ctx, user, n)
	})
	if err != nil {
		var classified *apperr.Error
		if errors.As(err, &classified) {
			return nil, err
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, &apperr.Error{Code: apperr.CodeTimeout, Message: "onlyfans request timed out", Err: err}
		}
		return nil, &apperr.Error{Code: apperr.CodeUpstreamUnavailable, Message: "onlyfans timeline unavailable", Err: err}
	}
	name := user
	if len(entry.Items) > 0 && strings.TrimSpace(entry.Items[0].Name) != "" {
		name = strings.TrimSpace(entry.Items[0].Name)
	}
	f := &Feed{UID: user, ScreenName: name, TitleText: name + " on OnlyFans", Description: "OnlyFans posts by @" + user, LinkText: onlyfans.BaseURL + "/" + user, TTL: int(OnlyFansTTL().Minutes()), FetchedAt: entry.FetchedAt.UTC(), Cached: cached, Degraded: degraded}
	for _, p := range entry.Items[:min(limit, len(entry.Items))] {
		f.Items = append(f.Items, onlyFansItem(p, user, name))
	}
	return f, nil
}

func onlyFansItem(p onlyfans.Post, user, name string) Item {
	id := strconv.FormatInt(p.ID, 10)
	link := safeURLString(onlyfans.BaseURL + "/" + id + "/" + user)
	text := HTMLToText(p.Text)
	title := text
	var body strings.Builder
	if text != "" {
		body.WriteString("<p>" + EscapeXML(text) + "</p>")
	}
	if p.Locked || p.MediaCount > 0 {
		summary := "Media on OnlyFans"
		if p.Locked {
			summary = "Locked media"
		}
		if p.MediaCount > 0 {
			summary += ": " + strconv.Itoa(p.MediaCount)
		}
		if title == "" {
			title = summary
		}
		body.WriteString("<p>" + summary + "</p>")
	}
	if title == "" {
		title = "Post by @" + user
	}
	fmt.Fprintf(&body, `<p>Favorites: %d</p><p><a href="%s">View on OnlyFans</a></p>`, p.Favorites, EscapeXML(link))
	return Item{ID: id, Title: title, Author: name, Text: text, HTML: body.String(), URL: link, Images: []string{}, CreatedAt: p.PostedAt.UTC(), Extra: onlyFansExtra{Favorites: p.Favorites, Reactions: p.Reactions, MediaCount: p.MediaCount, Locked: p.Locked}}
}
