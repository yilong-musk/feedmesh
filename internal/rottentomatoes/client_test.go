package rottentomatoes

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const samplePage = `<!DOCTYPE html><html><head>
<title>Oppenheimer (2023) | Rotten Tomatoes</title>
<meta property="og:image" content="https://resizing.flixster.com/poster.jpg">
</head><body>
<media-scorecard>
  <rt-text slot="critics-score" size="1.375">93%</rt-text>
  <rt-link slot="critics-reviews" size="small">510 Reviews</rt-link>
  <rt-text slot="audience-score" size="1.375">91%</rt-text>
  <rt-link slot="audience-reviews" size="small">25,000+ Verified Ratings</rt-link>
</media-scorecard>
</body></html>`

const unratedPage = `<!DOCTYPE html><html><head><title>New Film (2027) | Rotten Tomatoes</title></head><body>
<media-scorecard>
  <rt-text slot="critics-score" size="1.375"> </rt-text>
  <rt-link slot="critics-reviews" size="small"> No Reviews Yet</rt-link>
  <rt-text slot="audience-score" size="1.375"> </rt-text>
</media-scorecard>
</body></html>`

// unratedWithRecommendationsPage reproduces an unreleased title: the main
// scorecard has no scores, while the recommendation cards further down carry
// percentages borrowed from other films.
const unratedWithRecommendationsPage = `<!DOCTYPE html><html><head>
<title>Avengers: Doomsday (2026) | Rotten Tomatoes</title>
<meta property="og:image" content="https://resizing.flixster.com/poster.jpg">
</head><body>
<media-scorecard
    cta-override="false"
    hide-audience-score="false"
    data-MediaScorecardManager="mediaScorecard"
>
  <rt-text
      slot="critics-score"
      context="label"
      role="button"
      size="1.375"
  ></rt-text>
  <rt-text slot="critics-score-type" role="button" size="0.75">Tomatometer</rt-text>
  <rt-link slot="critics-reviews" size="small" href=""> 0 Reviews </rt-link>
  <rt-text
      slot="audience-score"
      context="label"
      role="button"
      size="1.375"
  ></rt-text>
  <rt-link slot="audience-reviews" size="small" href=""> 0 Verified Ratings </rt-link>
</media-scorecard>
<media-scorecard-manager>
  <script id="media-scorecard-json" data-json="mediaScorecard" type="application/json">
  {"audienceScore":{"bandedRatingCount":"0 Verified Ratings","certified":false,"title":"Popcornmeter"},"criticsScore":{"likedCount":0,"notLikedCount":0,"ratingCount":0,"reviewCount":0,"title":"Tomatometer"}}
  </script>
</media-scorecard-manager>
<section class="recommendations">
  <rt-text slot="critics-score" size="0.9" context="label"> 94% </rt-text>
  <rt-text slot="audience-score" size="0.9" context="label"> 96% </rt-text>
  <rt-text slot="critics-score" size="0.9" context="label"> 86% </rt-text>
  <rt-text slot="audience-score" size="0.9" context="label"> 90% </rt-text>
</section>
</body></html>`

// ratedWithRecommendationsPage repeats the same shape for a released title:
// the main score is 93% and a recommendation card says 58%.
const ratedWithRecommendationsPage = `<!DOCTYPE html><html><head>
<title>Oppenheimer (2023) | Rotten Tomatoes</title>
<meta property="og:image" content="https://resizing.flixster.com/poster.jpg">
</head><body>
<media-scorecard>
  <rt-text slot="critics-score" context="label" size="1.375">93%</rt-text>
  <rt-text slot="critics-score-type" size="0.75">Tomatometer</rt-text>
  <rt-link slot="critics-reviews" size="small" href="/m/oppenheimer_2023/reviews"> 510 Reviews </rt-link>
  <rt-text slot="audience-score" context="label" size="1.375">91%</rt-text>
  <rt-link slot="audience-reviews" size="small">25,000+ Verified Ratings</rt-link>
</media-scorecard>
<section class="recommendations">
  <rt-text slot="critics-score" size="0.9" context="label"> 58% </rt-text>
  <rt-text slot="audience-score" size="0.9" context="label"> 63% </rt-text>
</section>
</body></html>`

// jsonOnlyPage has the structured scorecard but no usable <media-scorecard>
// markup, so the JSON fallback is the only source.
const jsonOnlyPage = `<!DOCTYPE html><html><head>
<title>Oppenheimer (2023) | Rotten Tomatoes</title>
</head><body>
<script id="media-scorecard-json" data-json="mediaScorecard" type="application/json">
{"criticsScore":{"reviewCount":510,"scorePercent":"93%"},"audienceScore":{"bandedRatingCount":"10,000+ Verified Ratings","scorePercent":"91%"}}
</script>
<rt-text slot="critics-score" size="0.9" context="label"> 58% </rt-text>
</body></html>`

func newTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return New(Config{BaseURL: srv.URL, Timeout: 2 * time.Second})
}

func TestScorecardParses(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/m/oppenheimer_2023" {
			t.Errorf("path = %q", r.URL.Path)
		}
		_, _ = w.Write([]byte(samplePage))
	})
	card, err := c.Scorecard(context.Background(), KindMovie, "oppenheimer_2023")
	if err != nil {
		t.Fatalf("Scorecard: %v", err)
	}
	if card.Title != "Oppenheimer (2023)" || card.Tomatometer != 93 || card.Popcornmeter != 91 {
		t.Fatalf("card = %+v", card)
	}
	if card.CriticReviews != 510 || card.AudienceRatings != "25,000+" {
		t.Fatalf("counts = %d / %q", card.CriticReviews, card.AudienceRatings)
	}
	if card.PosterURL != "https://resizing.flixster.com/poster.jpg" {
		t.Fatalf("poster = %q", card.PosterURL)
	}
}

func TestScorecardUnrated(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tv/new_film" {
			t.Errorf("path = %q", r.URL.Path)
		}
		_, _ = w.Write([]byte(unratedPage))
	})
	card, err := c.Scorecard(context.Background(), KindTV, "new_film")
	if err != nil {
		t.Fatalf("Scorecard: %v", err)
	}
	if card.Tomatometer != 0 || card.Popcornmeter != 0 || card.CriticReviews != 0 {
		t.Fatalf("card = %+v", card)
	}
	if card.Title != "New Film (2027)" {
		t.Fatalf("title = %q", card.Title)
	}
}

// TestScorecardUnratedIgnoresRecommendationScores is the regression for an
// unreleased title reporting a recommendation card's 94% as its own score.
func TestScorecardUnratedIgnoresRecommendationScores(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(unratedWithRecommendationsPage))
	})
	card, err := c.Scorecard(context.Background(), KindMovie, "avengers_doomsday")
	if err != nil {
		t.Fatalf("Scorecard: %v", err)
	}
	if card.Tomatometer != 0 || card.Popcornmeter != 0 {
		t.Fatalf("scores = %d%% / %d%%, want unrated", card.Tomatometer, card.Popcornmeter)
	}
	if card.CriticReviews != 0 || card.AudienceRatings != "0" {
		t.Fatalf("counts = %d / %q", card.CriticReviews, card.AudienceRatings)
	}
	if card.Title != "Avengers: Doomsday (2026)" {
		t.Fatalf("title = %q", card.Title)
	}
}

// TestScorecardFallbackIgnoresRecommendationScores covers the markup path when
// the embedded JSON is absent: only the main <media-scorecard> block counts.
func TestScorecardFallbackIgnoresRecommendationScores(t *testing.T) {
	page := strings.Replace(ratedWithRecommendationsPage, "93%", "", 1)
	page = strings.Replace(page, "91%", "", 1)
	page = strings.Replace(page, "510 Reviews", "No Reviews Yet", 1)
	page = strings.Replace(page, "25,000+ Verified Ratings", "No Ratings Yet", 1)
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(page))
	})
	card, err := c.Scorecard(context.Background(), KindMovie, "oppenheimer_2023")
	if err != nil {
		t.Fatalf("Scorecard: %v", err)
	}
	if card.Tomatometer != 0 || card.Popcornmeter != 0 {
		t.Fatalf("scores = %d%% / %d%%, want unrated", card.Tomatometer, card.Popcornmeter)
	}
}

func TestScorecardRatedStaysInsideMainScorecard(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(ratedWithRecommendationsPage))
	})
	card, err := c.Scorecard(context.Background(), KindMovie, "oppenheimer_2023")
	if err != nil {
		t.Fatalf("Scorecard: %v", err)
	}
	if card.Tomatometer != 93 || card.Popcornmeter != 91 || card.CriticReviews != 510 || card.AudienceRatings != "25,000+" {
		t.Fatalf("card = %+v", card)
	}
}

func TestScorecardPrefersEmbeddedJSON(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(jsonOnlyPage))
	})
	card, err := c.Scorecard(context.Background(), KindMovie, "oppenheimer_2023")
	if err != nil {
		t.Fatalf("Scorecard: %v", err)
	}
	if card.Tomatometer != 93 || card.Popcornmeter != 91 || card.CriticReviews != 510 || card.AudienceRatings != "10,000+" {
		t.Fatalf("card = %+v", card)
	}
}

func TestScorecardErrors(t *testing.T) {
	cases := []struct {
		status int
		body   string
		want   error
	}{
		{http.StatusNotFound, "not found", ErrNotFound},
		{http.StatusForbidden, "blocked", ErrBlocked},
		{http.StatusTooManyRequests, "slow down", ErrRateLimited},
		{http.StatusBadGateway, "bad gateway", ErrUpstream},
		{http.StatusOK, "<html><body>no title here</body></html>", ErrBadPage},
	}
	for _, tc := range cases {
		c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(tc.body))
		})
		_, err := c.Scorecard(context.Background(), KindMovie, "x")
		if !errors.Is(err, tc.want) {
			t.Errorf("status %d: err = %v, want %v", tc.status, err, tc.want)
		}
	}
}

func TestNormalize(t *testing.T) {
	for _, raw := range []string{"movie", "TV", " Tv "} {
		if _, err := NormalizeKind(raw); err != nil {
			t.Errorf("kind %q rejected: %v", raw, err)
		}
	}
	for _, raw := range []string{"", "film", "show"} {
		if _, err := NormalizeKind(raw); !errors.Is(err, ErrInvalidKind) {
			t.Errorf("kind %q accepted", raw)
		}
	}
	for _, bad := range []string{"", "a/b", "a b", "../x", string(make([]byte, 121))} {
		if _, err := NormalizeSlug(bad); !errors.Is(err, ErrInvalidSlug) {
			t.Errorf("slug %q accepted", bad)
		}
	}
	if got, err := NormalizeSlug("Oppenheimer_2023"); err != nil || got != "oppenheimer_2023" {
		t.Fatalf("slug = %q, %v", got, err)
	}
}
