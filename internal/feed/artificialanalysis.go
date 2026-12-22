package feed

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"html"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/yilong-musk/feedmesh/internal/apperr"
	"github.com/yilong-musk/feedmesh/internal/artificialanalysis"
	"github.com/yilong-musk/feedmesh/internal/cachekey"
	"github.com/yilong-musk/feedmesh/internal/guard"
)

var aaShanghai = time.FixedZone("Asia/Shanghai", 8*60*60)

func aaDate(t time.Time) string { return t.In(aaShanghai).Format(time.DateOnly) }

type aaSnapshot struct {
	At     time.Time                  `json:"at"`
	Models []artificialanalysis.Model `json:"models"`
}

type aaHistory struct {
	Current  aaSnapshot `json:"current"`
	Previous aaSnapshot `json:"previous"`
}

type aaExtra struct {
	Board        string             `json:"board"`
	ModelID      string             `json:"model_id"`
	Slug         string             `json:"slug,omitempty"`
	Creator      string             `json:"creator"`
	Metrics      map[string]float64 `json:"metrics"`
	Score        float64            `json:"score"`
	OpenWeights  *bool              `json:"open_weights,omitempty"`
	Rank         int                `json:"rank"`
	PreviousRank *int               `json:"previous_rank"`
	RankChange   *int               `json:"rank_change"`
	IsNew        bool               `json:"is_new"`
	SnapshotDate string             `json:"snapshot_date"`
	BaselineDate string             `json:"baseline_date,omitempty"`
}

func (snap aaSnapshot) ranked(board, creator string) []artificialanalysis.Model {
	var ranked []artificialanalysis.Model
	for _, m := range snap.Models {
		if _, ok := m.Metrics[board]; ok && (creator == "" || strings.EqualFold(creator, m.Creator)) {
			ranked = append(ranked, m)
		}
	}
	slices.SortFunc(ranked, func(a, b artificialanalysis.Model) int {
		order := cmp.Compare(a.Metrics[board], b.Metrics[board])
		if order == 0 {
			return strings.Compare(a.ID, b.ID)
		}
		if artificialanalysis.Ascending[board] {
			return order
		}
		return -order
	})
	return ranked
}

func (h aaHistory) items(board, creator string, limit int) []Item {
	ranks := make(map[string]int)
	for i, m := range h.Previous.ranked(board, creator) {
		ranks[m.ID] = i + 1
	}
	date := aaDate(h.Current.At)
	ranked := h.Current.ranked(board, creator)
	ranked = ranked[:min(limit, len(ranked))]
	items := make([]Item, 0, len(ranked))
	for i, m := range ranked {
		e := aaExtra{Board: board, ModelID: m.ID, Slug: m.Slug, Creator: m.Creator, Metrics: maps.Clone(m.Metrics), Score: m.Metrics[board], Rank: i + 1, SnapshotDate: date}
		if artificialanalysis.Boards[board] == "language" {
			e.OpenWeights = &m.OpenWeights
		}
		movement := ""
		if len(ranks) > 0 {
			e.BaselineDate = aaDate(h.Previous.At)
			if prev, ok := ranks[m.ID]; ok {
				delta := prev - e.Rank
				e.PreviousRank = &prev
				e.RankChange = &delta
				movement = fmt.Sprintf(" (%+d vs %s)", delta, e.BaselineDate)
			} else {
				e.IsNew = true
				movement = " (new)"
			}
		}
		id := board + ":" + date + ":" + m.ID
		link := artificialanalysis.DefaultBaseURL + artificialanalysis.Page(artificialanalysis.Boards[board])
		// RSS uses the URL as GUID; keep mutable model slugs out of it.
		link += "#" + url.QueryEscape(id)
		title := fmt.Sprintf("%d. %s — %s: %.6g%s", e.Rank, m.Name, board, e.Score, movement)
		text := date + " · " + title
		if m.Creator != "" {
			text = m.Creator + " · " + text
		}
		body := "<p>" + html.EscapeString(text) + "</p>"
		if artificialanalysis.Boards[board] == "language" && m.Slug != "" {
			modelURL := artificialanalysis.DefaultBaseURL + "/models/" + url.PathEscape(m.Slug)
			body += `<p><a href="` + html.EscapeString(modelURL) + `">View model</a></p>`
		}
		items = append(items, Item{ID: id, URL: link, Author: m.Creator, Title: title, Text: text, HTML: body, CreatedAt: h.Current.At, Extra: e})
	}
	return items
}

const (
	aaTTL  = 6 * time.Hour
	aaKeep = 72 * time.Hour
)

func aaRemaining(at, now time.Time) time.Duration {
	year, month, day := at.In(aaShanghai).Date()
	midnight := time.Date(year, month, day+1, 0, 0, 0, 0, aaShanghai)
	if now.Before(at) {
		return 0
	}
	return max(0, min(at.Add(aaTTL).Sub(now), midnight.Sub(now)))
}

// ArtificialAnalysisMaxAge bounds reader caching by the snapshot's remaining lifetime.
func (s *Service) ArtificialAnalysisMaxAge(f *Feed) int {
	if f == nil {
		return 0
	}
	return int(aaRemaining(f.FetchedAt, s.now()) / time.Second)
}

func (h aaHistory) advance(at time.Time, models []artificialanalysis.Model) aaHistory {
	prev := h.Previous
	if aaDate(at) != aaDate(h.Current.At) {
		prev = h.Current
	}
	if aaDate(prev.At) != aaDate(at.Add(-24*time.Hour)) {
		prev = aaSnapshot{}
	}
	return aaHistory{Current: aaSnapshot{At: at, Models: models}, Previous: prev}
}

// GetArtificialAnalysis shares one complete source across all board and filter views.
func (s *Service) GetArtificialAnalysis(ctx context.Context, board, creator string, limit int, refresh, openOnly bool) (*Feed, error) {
	source, ok := artificialanalysis.Boards[board]
	if !ok {
		return nil, apperr.New(apperr.CodeBadRequest, 0, "invalid artificial analysis board")
	}
	if s.clients.ArtificialAnalysis == nil {
		return nil, aaError(artificialanalysis.ErrUpstream)
	}
	if limit <= 0 {
		limit = 20
	}
	key := cachekey.ArtificialAnalysis.Key(source)
	h, cached, degraded, err := s.aaRead(ctx, key, source, refresh)
	if err != nil {
		return nil, aaError(err)
	}
	title := "Artificial Analysis: " + board
	if openOnly {
		title += " (open weights)"
		filter := func(models []artificialanalysis.Model) []artificialanalysis.Model {
			var result []artificialanalysis.Model
			for _, m := range models {
				if m.OpenWeights {
					result = append(result, m)
				}
			}
			return result
		}
		h.Current.Models = filter(h.Current.Models)
		h.Previous.Models = filter(h.Previous.Models)
	}
	if creator != "" {
		title += " — " + creator
	}
	return &Feed{
		TitleText: title, LinkText: artificialanalysis.DefaultBaseURL + artificialanalysis.Page(source),
		Description: "Model rankings from Artificial Analysis (https://artificialanalysis.ai/)",
		TTL:         int(aaTTL.Minutes()), Language: "en", Source: source,
		FetchedAt: h.Current.At, Cached: cached, Degraded: degraded,
		Items: h.items(board, creator, min(limit, 100)),
	}, nil
}

func (s *Service) aaRead(ctx context.Context, key, source string, refresh bool) (aaHistory, bool, bool, error) {
	type read struct {
		history aaHistory
		cached  bool
	}
	load := func() (read, error) {
		var h aaHistory
		hit, _, _ := s.cache.Get(key, &h)
		if !hit {
			h = aaHistory{}
		}
		if !refresh && hit && aaRemaining(h.Current.At, s.now()) > 0 {
			return read{h, true}, nil
		}
		upstream, cancel := detach(ctx)
		defer cancel()
		models, err := s.clients.ArtificialAnalysis.Fetch(upstream, source)
		if err != nil {
			return read{h, true}, err
		}
		next := h.advance(s.now().UTC(), models)
		if err := s.cache.Set(key, next, aaKeep); err != nil {
			s.log.Warn("cannot persist artificial analysis snapshot", "key", key, "error", err)
		}
		return read{next, false}, nil
	}
	for {
		result, err, shared := guard.Do(ctx, s.group, key, load)
		if err != nil {
			last := result.history.Current
			if len(last.Models) == 0 || s.now().Sub(last.At) >= aaKeep || callerGone(ctx, err) {
				return aaHistory{}, false, false, err
			}
			s.log.Warn("serving stale artificial analysis snapshot", "key", key, "error", err)
			return result.history, true, true, nil
		}
		// A forced refresh may join a cache-only read. Only an upstream read satisfies it.
		if refresh && shared && result.cached {
			continue
		}
		return result.history, result.cached, false, nil
	}
}

func aaError(err error) error {
	code, msg := apperr.CodeUpstreamUnavailable, "artificial analysis upstream unavailable"
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		code, msg = apperr.CodeTimeout, "artificial analysis request timed out"
	case errors.Is(err, artificialanalysis.ErrBlocked):
		code, msg = apperr.CodeUpstreamBlocked, "artificial analysis blocked"
	case errors.Is(err, artificialanalysis.ErrRateLimited):
		code, msg = apperr.CodeRateLimited, "artificial analysis rate limited"
	}
	return &apperr.Error{Code: code, Message: msg, Err: err}
}
