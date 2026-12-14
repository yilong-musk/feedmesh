package feed

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yilong-musk/feedmesh/internal/cache"
	"github.com/yilong-musk/feedmesh/internal/cachekey"
	"github.com/yilong-musk/feedmesh/internal/logx"
	"github.com/yilong-musk/feedmesh/internal/rottentomatoes"
)

// rtUnratedPage mirrors the live shape of an unreleased title: an empty main
// scorecard followed by recommendation cards that do carry percentages.
const rtUnratedPage = `<!DOCTYPE html><html><head>
<title>Avengers: Doomsday (2026) | Rotten Tomatoes</title>
</head><body>
<media-scorecard>
  <rt-text slot="critics-score" context="label" size="1.375"></rt-text>
  <rt-link slot="critics-reviews" size="small" href=""> 0 Reviews </rt-link>
  <rt-text slot="audience-score" context="label" size="1.375"></rt-text>
  <rt-link slot="audience-reviews" size="small" href=""> 0 Verified Ratings </rt-link>
</media-scorecard>
<section class="recommendations">
  <rt-text slot="critics-score" size="0.9" context="label"> 94% </rt-text>
  <rt-text slot="audience-score" size="0.9" context="label"> 96% </rt-text>
</section>
</body></html>`

// rtRatedPage is a normal released title.
const rtRatedPage = `<!DOCTYPE html><html><head>
<title>Oppenheimer (2023) | Rotten Tomatoes</title>
</head><body>
<media-scorecard>
  <rt-text slot="critics-score" size="1.375">93%</rt-text>
  <rt-link slot="critics-reviews" size="small"> 510 Reviews </rt-link>
  <rt-text slot="audience-score" size="1.375">91%</rt-text>
  <rt-link slot="audience-reviews" size="small">25,000+ Verified Ratings</rt-link>
</media-scorecard>
</body></html>`

// rtCriticsOnlyPage is a title with a Tomatometer but no audience score yet.
const rtCriticsOnlyPage = `<!DOCTYPE html><html><head>
<title>Dune: Part Three (2026) | Rotten Tomatoes</title>
</head><body>
<media-scorecard>
  <rt-text slot="critics-score" size="1.375">79%</rt-text>
  <rt-link slot="critics-reviews" size="small"> 168 Reviews </rt-link>
  <rt-text slot="audience-score" size="1.375"></rt-text>
  <rt-link slot="audience-reviews" size="small"> 0 Verified Ratings </rt-link>
</media-scorecard>
</body></html>`

func newRTService(t *testing.T, page string, c *cache.Cache) *Service {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(page))
	}))
	t.Cleanup(srv.Close)
	return NewService(Clients{
		RottenTomatoes: rottentomatoes.New(rottentomatoes.Config{BaseURL: srv.URL, Timeout: 2 * time.Second}),
	}, c, logx.Discard(), DefaultTTLs())
}

func TestRottenTomatoesDropsLegacyRecommendationBaseline(t *testing.T) {
	c, err := cache.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	snapKey := cachekey.RottenTomatoes.Key("snapshot", "movie", "avengers_doomsday")
	eventsKey := cachekey.RottenTomatoes.Key("events", "movie", "avengers_doomsday")
	old := time.Now().UTC().Add(-time.Hour)
	// What the old parser wrote: a recommendation card's score without any
	// reviews behind it.
	if err := c.Set(snapKey, rtSnapshot{
		Title:           "Avengers: Doomsday (2026)",
		Tomatometer:     94,
		Popcornmeter:    96,
		AudienceRatings: "0",
		CheckedAt:       old,
	}, rtEventTTL); err != nil {
		t.Fatal(err)
	}
	if err := c.Set(eventsKey, []rtEvent{{
		At: old, Baseline: true, Title: "Avengers: Doomsday (2026)",
		Tomatometer: 94, Popcornmeter: 96, AudienceRatings: "0",
	}}, rtEventTTL); err != nil {
		t.Fatal(err)
	}

	svc := newRTService(t, rtUnratedPage, c)

	f, err := svc.GetRottenTomatoes(context.Background(), "movie", "avengers_doomsday", 10, true)
	if err != nil {
		t.Fatalf("GetRottenTomatoes: %v", err)
	}
	if len(f.Items) != 1 {
		t.Fatalf("items = %d, want the rewritten baseline only", len(f.Items))
	}
	it := f.Items[0]
	extra, ok := it.Extra.(rtExtra)
	if !ok {
		t.Fatalf("extra type = %T", it.Extra)
	}
	if extra.Tomatometer != 0 || extra.Popcornmeter != 0 || !extra.Baseline {
		t.Fatalf("extra = %+v", extra)
	}
	if it.Title != "Not yet rated" {
		t.Fatalf("title = %q", it.Title)
	}
	if strings.Contains(it.HTML, "94%") || strings.Contains(it.HTML, "96%") {
		t.Fatalf("stale recommendation score leaked: %s", it.HTML)
	}

	var events []rtEvent
	if hit, _, _ := c.Get(eventsKey, &events); !hit || len(events) != 1 {
		t.Fatalf("events = %d (hit %v), want 1 clean baseline", len(events), hit)
	}
	if events[0].Tomatometer != 0 || !events[0].Baseline {
		t.Fatalf("event = %+v", events[0])
	}
}

func TestRottenTomatoesKeepsConsistentHistory(t *testing.T) {
	c, err := cache.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	snapKey := cachekey.RottenTomatoes.Key("snapshot", "movie", "oppenheimer_2023")
	eventsKey := cachekey.RottenTomatoes.Key("events", "movie", "oppenheimer_2023")
	old := time.Now().UTC().Add(-time.Hour)
	if err := c.Set(snapKey, rtSnapshot{
		Tomatometer: 93, Popcornmeter: 91, CriticReviews: 510,
		AudienceRatings: "25,000+", CheckedAt: old,
	}, rtEventTTL); err != nil {
		t.Fatal(err)
	}
	if err := c.Set(eventsKey, []rtEvent{{
		At: old, Baseline: true, Tomatometer: 93, Popcornmeter: 91,
		CriticReviews: 510, AudienceRatings: "25,000+",
	}}, rtEventTTL); err != nil {
		t.Fatal(err)
	}

	svc := newRTService(t, rtRatedPage, c)

	f, err := svc.GetRottenTomatoes(context.Background(), "movie", "oppenheimer_2023", 10, true)
	if err != nil {
		t.Fatalf("GetRottenTomatoes: %v", err)
	}
	if len(f.Items) != 1 {
		t.Fatalf("items = %d, want the unchanged baseline", len(f.Items))
	}
	var events []rtEvent
	if hit, _, _ := c.Get(eventsKey, &events); !hit || len(events) != 1 {
		t.Fatalf("events = %d (hit %v), want 1", len(events), hit)
	}
}

func TestRottenTomatoesCriticsOnlyDoesNotShowZeroPopcorn(t *testing.T) {
	c, err := cache.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := newRTService(t, rtCriticsOnlyPage, c)

	f, err := svc.GetRottenTomatoes(context.Background(), "movie", "dune_part_three", 10, true)
	if err != nil {
		t.Fatalf("GetRottenTomatoes: %v", err)
	}
	if len(f.Items) != 1 {
		t.Fatalf("items = %d", len(f.Items))
	}
	if f.Description != "Tomatometer 79% · 168 critic reviews" {
		t.Fatalf("description = %q", f.Description)
	}
	if f.Items[0].Title != "Tomatometer 79%" {
		t.Fatalf("item title = %q", f.Items[0].Title)
	}
	if strings.Contains(f.Items[0].HTML, "Popcornmeter") {
		t.Fatalf("unrated Popcornmeter rendered: %s", f.Items[0].HTML)
	}
}
