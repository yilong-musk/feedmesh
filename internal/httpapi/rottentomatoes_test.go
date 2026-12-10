package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yilong-musk/feedmesh/internal/cache"
	"github.com/yilong-musk/feedmesh/internal/feed"
	"github.com/yilong-musk/feedmesh/internal/httpapi"
	"github.com/yilong-musk/feedmesh/internal/logx"
	"github.com/yilong-musk/feedmesh/internal/rottentomatoes"
)

const rtPageA = `<!DOCTYPE html><html><head>
<title>Oppenheimer (2023) | Rotten Tomatoes</title>
<meta property="og:image" content="https://resizing.flixster.com/poster.jpg">
</head><body><media-scorecard>
  <rt-text slot="critics-score">93%</rt-text>
  <rt-link slot="critics-reviews">510 Reviews</rt-link>
  <rt-text slot="audience-score">91%</rt-text>
  <rt-link slot="audience-reviews">25,000+ Verified Ratings</rt-link>
</media-scorecard></body></html>`

const rtPageB = `<!DOCTYPE html><html><head>
<title>Oppenheimer (2023) | Rotten Tomatoes</title>
<meta property="og:image" content="https://resizing.flixster.com/poster.jpg">
</head><body><media-scorecard>
  <rt-text slot="critics-score">94%</rt-text>
  <rt-link slot="critics-reviews">520 Reviews</rt-link>
  <rt-text slot="audience-score">92%</rt-text>
  <rt-link slot="audience-reviews">25,000+ Verified Ratings</rt-link>
</media-scorecard></body></html>`

// rtUpstream serves one mutable page so a test can simulate a score move.
type rtUpstream struct {
	mu   sync.Mutex
	page string
}

func (u *rtUpstream) set(page string) {
	u.mu.Lock()
	u.page = page
	u.mu.Unlock()
}

func (u *rtUpstream) handler(w http.ResponseWriter, r *http.Request) {
	u.mu.Lock()
	page := u.page
	u.mu.Unlock()
	if r.URL.Path != "/m/oppenheimer_2023" {
		http.NotFound(w, r)
		return
	}
	_, _ = w.Write([]byte(page))
}

func newRottenTomatoesServer(t *testing.T) (http.Handler, *rtUpstream) {
	t.Helper()
	up := &rtUpstream{page: rtPageA}
	upstream := httptest.NewServer(http.HandlerFunc(up.handler))
	t.Cleanup(upstream.Close)

	c, err := cache.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := feed.NewService(feed.Clients{
		RottenTomatoes: rottentomatoes.New(rottentomatoes.Config{BaseURL: upstream.URL, Timeout: 2 * time.Second}),
	}, c, logx.Discard(), feed.DefaultTTLs())
	api := httpapi.New(httpapi.Config{
		Version: "test",
		Service: svc,
		Cache:   c,
		Log:     logx.Discard(),
	})
	return api.Handler(), up
}

func TestRottenTomatoesScoreChanges(t *testing.T) {
	h, up := newRottenTomatoesServer(t)

	// First read records the baseline.
	rec := get(t, h, "/rss/rottentomatoes/movie/oppenheimer_2023")
	if rec.Code != http.StatusOK {
		t.Fatalf("baseline status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=1800" {
		t.Fatalf("cache-control = %q", got)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Tomatometer 93% · Popcornmeter 91%") {
		t.Fatalf("baseline missing score: %s", body[:400])
	}
	if strings.Count(body, "<item>") != 1 {
		t.Fatalf("baseline items = %d", strings.Count(body, "<item>"))
	}

	// A refresh with the same page records nothing new.
	rec = get(t, h, "/rss/rottentomatoes/movie/oppenheimer_2023?refresh=1")
	if strings.Count(rec.Body.String(), "<item>") != 1 {
		t.Fatalf("unchanged refresh items = %d", strings.Count(rec.Body.String(), "<item>"))
	}

	// A score move appends one event.
	up.set(rtPageB)
	rec = get(t, h, "/rss/rottentomatoes/movie/oppenheimer_2023?refresh=1")
	body = rec.Body.String()
	if strings.Count(body, "<item>") != 2 {
		t.Fatalf("changed refresh items = %d", strings.Count(body, "<item>"))
	}
	if !strings.Contains(body, "Tomatometer 93% → 94%") || !strings.Contains(body, "Critic reviews 510 → 520") {
		t.Fatalf("change missing: %s", body[:600])
	}

	// The next read is served from the recorded history.
	rec = get(t, h, "/rss/rottentomatoes/movie/oppenheimer_2023")
	if strings.Count(rec.Body.String(), "<item>") != 2 {
		t.Fatalf("cached read items = %d", strings.Count(rec.Body.String(), "<item>"))
	}
}

func TestRottenTomatoesJSON(t *testing.T) {
	h, _ := newRottenTomatoesServer(t)
	rec := get(t, h, "/api/v1/rottentomatoes?type=movie&slug=oppenheimer_2023")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Provider string `json:"provider"`
		Title    string `json:"title"`
		Meta     struct {
			Type string `json:"type"`
			Slug string `json:"slug"`
		} `json:"meta"`
		Items []struct {
			Title  string   `json:"title"`
			Images []string `json:"images"`
			Extra  struct {
				Kind          string `json:"kind"`
				Tomatometer   int    `json:"tomatometer"`
				Popcornmeter  int    `json:"popcornmeter"`
				CriticReviews int    `json:"critic_reviews"`
				Baseline      bool   `json:"baseline"`
			} `json:"extra"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Provider != "rottentomatoes" || body.Meta.Type != "movie" || body.Meta.Slug != "oppenheimer_2023" {
		t.Fatalf("body = %+v", body)
	}
	if len(body.Items) != 1 {
		t.Fatalf("items = %d", len(body.Items))
	}
	it := body.Items[0]
	if it.Extra.Kind != "movie" || it.Extra.Tomatometer != 93 || it.Extra.Popcornmeter != 91 {
		t.Fatalf("extra = %+v", it.Extra)
	}
	if it.Extra.CriticReviews != 510 || !it.Extra.Baseline {
		t.Fatalf("baseline = %+v", it.Extra)
	}
	if len(it.Images) != 1 || !strings.Contains(it.Images[0], "poster.jpg") {
		t.Fatalf("images = %v", it.Images)
	}
}

func TestRottenTomatoesErrors(t *testing.T) {
	h, _ := newRottenTomatoesServer(t)
	rec := get(t, h, "/rss/rottentomatoes/movie/missing_title")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = get(t, h, "/rss/rottentomatoes/film/oppenheimer_2023")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad type status = %d body=%s", rec.Code, rec.Body.String())
	}
}
