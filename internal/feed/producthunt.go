package feed

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yilong-musk/feedmesh/internal/apperr"
	"github.com/yilong-musk/feedmesh/internal/cachekey"
	"github.com/yilong-musk/feedmesh/internal/producthunt"
)

const ProductHuntTTL = 15 * time.Minute

type productHuntExtra struct {
	Rank     int    `json:"rank,omitempty"`
	Votes    *int   `json:"votes,omitempty"`
	Score    *int   `json:"score,omitempty"`
	Comments *int   `json:"comments,omitempty"`
	Website  string `json:"website,omitempty"`
}

func (s *Service) GetProductHunt(ctx context.Context, q producthunt.Query, limit int, refresh bool) (*Feed, error) {
	if s.clients.ProductHunt == nil {
		return nil, apperr.New(apperr.CodeInternal, 0, "product hunt provider is not configured")
	}
	maxItems := 50
	if q.Kind != "new" {
		maxItems = 10
	}
	if limit <= 0 {
		limit = 20
	}
	limit = min(limit, maxItems)
	// Each source returns a fixed page. Cache it under the actual Pacific period.
	key := cachekey.ProductHunt.Key(q.Kind, q.Category, q.Period)
	entry, hit, degraded, err := fetchCachedList(ctx, s, key, ProductHuntTTL, refresh, maxItems, func(ctx context.Context, _ int) ([]producthunt.Post, error) {
		return s.clients.ProductHunt.Posts(ctx, q)
	})
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, &apperr.Error{Code: apperr.CodeTimeout, Message: "product hunt request timed out", Err: err}
		}
		var classified *apperr.Error
		if errors.As(err, &classified) {
			return nil, err
		}
		return nil, &apperr.Error{Code: apperr.CodeUpstreamUnavailable, Message: "product hunt feed unavailable", Err: err}
	}
	title := "Product Hunt: new launches"
	link := producthunt.Official
	desc := "Data sourced from Product Hunt (https://www.producthunt.com/)"
	if q.Category != "" {
		title += " / " + q.Category
		link += q.Path
	}
	if q.Period != "" {
		title = "Product Hunt: " + q.Kind + " / " + q.Period
		link += strings.TrimSuffix(q.Path, ".md")
	}
	if q.Kind == "yesterday" {
		link = producthunt.History + q.Path
		desc = "Product Hunt daily ranking via Hunted.Space for " + q.Period + " (Pacific time)."
	}
	f := &Feed{TitleText: title, LinkText: link, Description: desc, Language: "en", Source: q.Source, TTL: int(ProductHuntTTL.Minutes()), Cached: hit, Degraded: degraded, FetchedAt: entry.FetchedAt.UTC()}
	for _, p := range entry.Items[:min(limit, len(entry.Items))] {
		extra := productHuntExtra{Rank: p.Rank, Score: p.Score, Votes: p.Votes, Comments: p.Comments}
		it := Item{ID: p.ID, Title: p.Name, Author: p.Author, URL: p.URL, Text: p.Tagline, HTML: "<p>" + EscapeXML(p.Tagline) + "</p>", CreatedAt: p.Published.UTC()}
		if p.Rank == 0 {
			it.URL += "#post-" + p.ID
			if p.Website != "" {
				extra.Website = p.Website
				it.HTML += `<p><a href="` + EscapeXML(extra.Website) + `">Website</a></p>`
			}
		} else {
			it.ID = q.Kind + ":" + q.Period + ":" + p.ID
			it.URL += "#ph-" + q.Kind + "-" + strings.ReplaceAll(q.Period, "/", "-") + "-" + p.ID
			it.Title = fmt.Sprintf("%d. %s", p.Rank, p.Name)
			if p.Votes != nil {
				it.HTML += fmt.Sprintf("<p>%d votes · %d comments</p>", *p.Votes, *p.Comments)
			} else if p.Score != nil {
				it.HTML += fmt.Sprintf("<p>Score: %d · %d comments</p>", *p.Score, *p.Comments)
			}
			if img := safeURLString(p.Image); img != "" {
				it.Images = []string{img}
				it.HTML += `<p><img src="` + EscapeXML(img) + `" alt="" loading="lazy"></p>`
			}
		}
		if q.Period != "" {
			it.HTML += `<p>` + EscapeXML(desc) + `</p>`
		}
		it.Extra = extra
		f.Items = append(f.Items, it)
	}
	return f, nil
}
