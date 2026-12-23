package feed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yilong-musk/feedmesh/internal/cache"
	"github.com/yilong-musk/feedmesh/internal/cachekey"
	"github.com/yilong-musk/feedmesh/internal/letterboxd"
	"github.com/yilong-musk/feedmesh/internal/logx"
)

func TestLetterboxdScorePrecision(t *testing.T) {
	if got := (LetterboxdFilmExtra{CommunityRating: 4.5}).ratingText(); got != "4.50/5" {
		t.Fatal(got)
	}
}

func TestLetterboxdFilmChanges(t *testing.T) {
	c, err := cache.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	var page atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body := page.Load().(string)
		if body == "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()
	client := letterboxd.New(letterboxd.Config{BaseURL: server.URL})
	s := NewService(Clients{Letterboxd: client}, c, logx.Discard(), DefaultTTLs())
	now := time.Now().UTC()
	s.now = func() time.Time { return now }
	snapshot := LetterboxdFilmExtra{FilmTitle: "Dune", FilmYear: 2021, BestRating: 5}
	blocked := false
	get := func(limit int, refresh bool) *Feed {
		t.Helper()
		if blocked {
			page.Store("")
		} else {
			page.Store(fmt.Sprintf(`<script type="application/ld+json">{"@type":"Movie","name":%q,"dateCreated":"2021-10-22","url":"https://letterboxd.com/film/dune/","aggregateRating":{"bestRating":5,"ratingValue":%g,"ratingCount":%d,"reviewCount":%d}}</script>`, snapshot.FilmTitle, snapshot.CommunityRating, snapshot.RatingCount, snapshot.ReviewCount))
		}
		f, err := s.GetLetterboxdFilm(t.Context(), "dune", limit, refresh)
		if err != nil || len(f.Items) == 0 || f.Items[0].Extra.(LetterboxdFilmExtra) != snapshot {
			t.Fatalf("feed = %+v, err = %v", f, err)
		}
		return f
	}
	f := get(1, false)
	data, err := json.Marshal(f.Items[0].Extra)
	if err != nil || strings.Contains(string(data), `"community_rating"`) || !strings.Contains(f.Items[0].Title, "Not yet rated") || !strings.Contains(f.Items[0].Text, "Baseline") || f.Cached || f.TTL != 360 {
		t.Fatalf("baseline = %+v, JSON = %s", f, data)
	}
	id := f.Items[0].ID
	now = now.Add(5 * time.Hour)
	if !get(1, false).Cached || calls.Load() != 1 {
		t.Fatal("expected a cache hit before six hours")
	}
	snapshot.FilmTitle = "Dune: Part One"
	if f = get(50, true); len(f.Items) != 1 || f.Items[0].ID != id || calls.Load() != 2 {
		t.Fatal("metadata changes should not add events")
	}
	snapshot.CommunityRating, snapshot.RatingCount = 4.1, 100
	get(1, true)
	snapshot.RatingCount++
	get(1, true)
	snapshot.ReviewCount++
	get(1, true)
	snapshot.CommunityRating = 4.2
	get(1, true)
	f = get(50, false)
	if len(f.Items) != 5 || f.Items[4].ID != id || f.Items[1].Extra.(LetterboxdFilmExtra).CommunityRating != 4.1 || !strings.Contains(f.Items[0].Title, "4.2") {
		t.Fatalf("history = %+v", f.Items)
	}
	rss := string(RenderRSS(f))
	for _, item := range f.Items {
		if strings.Count(rss, `<guid isPermaLink="true">`+item.URL+`</guid>`) != 1 {
			t.Fatal("each film event must have a distinct RSS permalink")
		}
	}
	if f.Items[0].ID == f.Items[1].ID {
		t.Fatal("different events share an ID")
	}
	now = now.Add(6 * time.Hour)
	blocked = true
	before := calls.Load()
	if f = get(1, false); !f.Degraded || calls.Load() != before+1 || !f.FetchedAt.Equal(now.Add(-6*time.Hour)) {
		t.Fatalf("last good = %+v", f)
	}
	if _, err = s.GetLetterboxdFilm(t.Context(), "other", 1, false); !errors.Is(err, letterboxd.ErrBlocked) {
		t.Fatalf("cold error = %v", err)
	}
}

func TestLetterboxdFilmRetention(t *testing.T) {
	var h letterboxdFilmHistory
	now := time.Now().UTC()
	for i := range 55 {
		h.record(LetterboxdFilmExtra{RatingCount: i}, now.Add(time.Duration(i)*time.Minute))
	}
	if len(h.Events) != 50 || h.Events[49].Score.RatingCount != 5 {
		t.Fatalf("unexpected retained events: %d", len(h.Events))
	}
	later := now.Add(7*24*time.Hour + time.Hour)
	h.record(h.Events[0].Score, later)
	if len(h.Events) != 1 || h.Events[0].Score.RatingCount != 54 {
		t.Fatalf("expected only the current snapshot, got %d", len(h.Events))
	}
}

func TestLetterboxdFilmRefreshDuringFreshRead(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Connection", "close")
		fmt.Fprint(w, `<script type="application/ld+json">{"@type":"Movie","name":"Dune","url":"https://letterboxd.com/film/dune/","aggregateRating":{"bestRating":5,"ratingValue":4,"ratingCount":10,"reviewCount":2}}</script>`)
	}))
	defer server.Close()
	synctest.Test(t, func(t *testing.T) {
		c, err := cache.New(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		var h letterboxdFilmHistory
		h.record(LetterboxdFilmExtra{FilmTitle: "Dune", BestRating: 5}, time.Now().Add(-time.Hour))
		if err := c.Set(cachekey.Letterboxd.Key("film", "dune"), h, letterboxdFilmRetention); err != nil {
			t.Fatal(err)
		}
		client := letterboxd.New(letterboxd.Config{BaseURL: server.URL})
		s := NewService(Clients{Letterboxd: client}, c, logx.Discard(), DefaultTTLs())
		// Pause the ordinary read after it loads history, before it checks freshness.
		var paused atomic.Bool
		release := make(chan struct{})
		s.now = func() time.Time {
			if !paused.Swap(true) {
				<-release
			}
			return time.Now()
		}
		go func() {
			if f, err := s.GetLetterboxdFilm(t.Context(), "dune", 1, false); err != nil || !f.Cached {
				t.Errorf("ordinary read = %+v, err = %v", f, err)
			}
		}()
		synctest.Wait()
		go func() {
			if f, err := s.GetLetterboxdFilm(t.Context(), "dune", 2, true); err != nil || f.Cached || len(f.Items) != 2 {
				t.Errorf("refresh = %+v, err = %v", f, err)
			}
		}()
		synctest.Wait()
		close(release)
		synctest.Wait()
		if calls.Load() != 1 {
			t.Fatalf("upstream calls = %d, want 1", calls.Load())
		}
	})
}

func TestLetterboxdFilmSingleFlight(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()
	s := NewService(Clients{Letterboxd: letterboxd.New(letterboxd.Config{BaseURL: server.URL})}, nil, logx.Discard(), DefaultTTLs())
	done := make(chan error, 1)
	go func() { _, err := s.GetLetterboxdFilm(t.Context(), "dune", 1, true); done <- err }()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("request did not start: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := s.GetLetterboxdFilm(ctx, "dune", 50, true)
	close(release)
	if first := <-done; !errors.Is(first, letterboxd.ErrUserNotFound) || !errors.Is(err, context.Canceled) || calls.Load() != 1 {
		t.Fatalf("first=%v waiter=%v calls=%d", first, err, calls.Load())
	}
}
