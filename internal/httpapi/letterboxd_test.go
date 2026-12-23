package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yilong-musk/feedmesh/internal/cache"
	"github.com/yilong-musk/feedmesh/internal/feed"
	"github.com/yilong-musk/feedmesh/internal/httpapi"
	"github.com/yilong-musk/feedmesh/internal/letterboxd"
	"github.com/yilong-musk/feedmesh/internal/logx"
)

// letterboxdFeed is a three-entry slice of a member feed: one review, one bare
// watch and one list.
const letterboxdFeed = `<?xml version='1.0' encoding='utf-8'?>
<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:letterboxd="https://letterboxd.com">
  <channel>
    <title>Letterboxd - acme</title>
    <link>https://letterboxd.com/acme/</link>
    <item>
      <title>Dune: Part Three, 2026 - ★★½</title>
      <link>https://letterboxd.com/acme/film/dune-part-three/</link>
      <guid isPermaLink="false">letterboxd-review-1623229016</guid>
      <pubDate>Thu, 10 Dec 2026 11:04:20 +1300</pubDate>
      <letterboxd:watchedDate>2026-12-09</letterboxd:watchedDate>
      <letterboxd:rewatch>Yes</letterboxd:rewatch>
      <letterboxd:filmTitle>Dune: Part Three</letterboxd:filmTitle>
      <letterboxd:filmYear>2026</letterboxd:filmYear>
      <letterboxd:memberRating>2.5</letterboxd:memberRating>
      <letterboxd:memberLike>Yes</letterboxd:memberLike>
      <letterboxd:movieId>1170608</letterboxd:movieId>
      <description><![CDATA[<p><img src="https://a.ltrbxd.com/resized/film-poster/dune.jpg"/></p><p>A patient sequel.</p>]]></description>
      <dc:creator>acme</dc:creator>
    </item>
    <item>
      <title>Nosferatu, 2024</title>
      <link>https://letterboxd.com/acme/film/nosferatu/</link>
      <guid isPermaLink="false">letterboxd-watch-1623228000</guid>
      <pubDate>Wed, 09 Dec 2026 20:00:00 +1300</pubDate>
      <letterboxd:watchedDate>2026-12-08</letterboxd:watchedDate>
      <letterboxd:filmTitle>Nosferatu</letterboxd:filmTitle>
      <letterboxd:filmYear>2024</letterboxd:filmYear>
      <letterboxd:movieId>778292</letterboxd:movieId>
      <description><![CDATA[<p><img src="https://a.ltrbxd.com/resized/film-poster/nosferatu.jpg"/></p>]]></description>
      <dc:creator>acme</dc:creator>
    </item>
    <item>
      <title>Best of 2026</title>
      <link>https://letterboxd.com/acme/list/best-of-2026/</link>
      <guid isPermaLink="false">letterboxd-list-1623227000</guid>
      <pubDate>Tue, 08 Dec 2026 09:00:00 +1300</pubDate>
      <description><![CDATA[<p>Twelve films worth your evening.</p>]]></description>
      <dc:creator>acme</dc:creator>
    </item>
  </channel>
</rss>`

func newLetterboxdServer(t *testing.T) http.Handler {
	return letterboxdServerWithHits(t, new(atomic.Int32))
}

func letterboxdServerWithHits(t *testing.T, hits *atomic.Int32) http.Handler {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/film/") {
			hits.Add(1)
		}
		switch r.URL.Path {
		case "/film/dune-part-three/":
			_, _ = w.Write([]byte(`<html><head><script type="application/ld+json">{"@context":"https://schema.org","@type":"Movie","name":"Dune: Part Three","url":"https://letterboxd.com/film/dune-part-three/","datePublished":"2026-12-18","aggregateRating":{"@type":"AggregateRating","bestRating":5,"ratingValue":4.12,"ratingCount":12345,"reviewCount":234}}</script></head></html>`))
		case "/acme/rss/":
			_, _ = w.Write([]byte(letterboxdFeed))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(upstream.Close)

	c, err := cache.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := feed.NewService(feed.Clients{
		Letterboxd: letterboxd.New(letterboxd.Config{BaseURL: upstream.URL, Timeout: 2 * time.Second}),
	}, c, logx.Discard(), feed.DefaultTTLs())
	api := httpapi.New(httpapi.Config{
		Version: "test",
		Service: svc,
		Cache:   c,
		Log:     logx.Discard(),
	})
	return api.Handler()
}

func TestLetterboxdEnrichmentBudget(t *testing.T) {
	var hits atomic.Int32
	h := letterboxdServerWithHits(t, &hits)
	for _, tc := range []struct {
		query string
		want  int32
	}{
		{"filter=list", 0}, {"limit=1", 1}, {"filter=review&refresh=1", 1}, {"filter=watch", 2},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/letterboxd?user=acme&"+tc.query, nil))
		if w.Code != 200 || hits.Load() != tc.want {
			t.Fatalf("%s: status %d, film reads %d, want %d", tc.query, w.Code, hits.Load(), tc.want)
		}
		if tc.query == "filter=watch" && (!strings.Contains(w.Body.String(), "Nosferatu") || strings.Contains(w.Body.String(), `"community_rating"`)) {
			t.Fatal("unavailable film should retain the original watch without a score")
		}
	}
}

func TestLetterboxdCommunity(t *testing.T) {
	h := newLetterboxdServer(t)
	for _, tc := range []struct {
		path string
		code int
		want []string
	}{
		{"/api/v1/letterboxd?user=acme&filter=review", 200, []string{`"rating":2.5`, `"community_rating":4.12`, `"rating_count":12345`, `"review_count":234`}},
		{"/api/v1/letterboxd?film=dune-part-three", 200, []string{`"cached":true`, `"community_rating":4.12`, `"film":"dune-part-three"`}},
		{"/rss/letterboxd/film/dune-part-three.xml", 200, []string{"4.12", "<item>"}},
		{"/rss/letterboxd/acme", 200, []string{"Community: 4.12/5", "★★½", "Nosferatu"}},
		{"/api/v1/letterboxd?film=..%2Fx", 400, nil},
		{"/api/v1/letterboxd?film=x&user=acme", 400, nil},
	} {
		t.Run(tc.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if w.Code != tc.code {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
			for _, part := range tc.want {
				if !strings.Contains(w.Body.String(), part) {
					t.Errorf("missing %s", part)
				}
			}
		})
	}
}

func TestLetterboxdRSSRoutes(t *testing.T) {
	h := newLetterboxdServer(t)
	cases := []struct {
		path string
		want []string
		deny []string
	}{
		{"/rss/letterboxd/acme", []string{
			"<title>acme on Letterboxd</title>",
			"Dune: Part Three (2026) — ★★½",
			"Nosferatu (2024)",
			"Best of 2026",
			"<ttl>10</ttl>",
		}, nil},
		{"/rss/letterboxd/acme.xml", []string{"<title>acme on Letterboxd</title>"}, nil},
		{"/rss/letterboxd/acme?filter=review", []string{"Dune: Part Three"}, []string{"Nosferatu", "Best of 2026"}},
		{"/rss/letterboxd/acme?filter=watch", []string{"Nosferatu"}, []string{"Dune: Part Three", "Best of 2026"}},
		{"/rss/letterboxd/acme?filter=list", []string{"Best of 2026"}, []string{"Dune: Part Three", "Nosferatu"}},
	}
	for _, tc := range cases {
		rec := get(t, h, tc.path)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d body=%s", tc.path, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/rss+xml") {
			t.Fatalf("%s content-type = %q", tc.path, ct)
		}
		if got := rec.Header().Get("Cache-Control"); got != "public, max-age=600" {
			t.Fatalf("%s cache-control = %q", tc.path, got)
		}
		for _, want := range tc.want {
			if !strings.Contains(rec.Body.String(), want) {
				t.Fatalf("%s missing %q", tc.path, want)
			}
		}
		for _, deny := range tc.deny {
			if strings.Contains(rec.Body.String(), deny) {
				t.Fatalf("%s unexpectedly contains %q", tc.path, deny)
			}
		}
	}
}

func TestLetterboxdJSONFilter(t *testing.T) {
	h := newLetterboxdServer(t)
	rec := get(t, h, "/api/v1/letterboxd?user=acme&filter=list")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Provider string `json:"provider"`
		Title    string `json:"title"`
		Meta     struct {
			User   string `json:"user"`
			Filter string `json:"filter"`
		} `json:"meta"`
		Items []struct {
			Title string   `json:"title"`
			URL   string   `json:"url"`
			Image []string `json:"images"`
			Extra struct {
				Kind        string  `json:"kind"`
				FilmTitle   string  `json:"film_title"`
				FilmYear    int     `json:"film_year"`
				Rating      float64 `json:"rating"`
				Liked       bool    `json:"liked"`
				Rewatch     bool    `json:"rewatch"`
				WatchedDate string  `json:"watched_date"`
				MovieID     string  `json:"movie_id"`
			} `json:"extra"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Provider != "letterboxd" || body.Meta.User != "acme" || body.Meta.Filter != "list" {
		t.Fatalf("body = %+v", body)
	}
	if len(body.Items) != 1 || body.Items[0].Extra.Kind != "list" || body.Items[0].Title != "Best of 2026" {
		t.Fatalf("items = %+v", body.Items)
	}
}

func TestLetterboxdJSONReviewExtras(t *testing.T) {
	h := newLetterboxdServer(t)
	rec := get(t, h, "/api/v1/letterboxd?user=acme&filter=review")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Items []struct {
			Extra struct {
				Kind        string  `json:"kind"`
				FilmTitle   string  `json:"film_title"`
				FilmYear    int     `json:"film_year"`
				Rating      float64 `json:"rating"`
				Liked       bool    `json:"liked"`
				Rewatch     bool    `json:"rewatch"`
				WatchedDate string  `json:"watched_date"`
				MovieID     string  `json:"movie_id"`
			} `json:"extra"`
			Images []string `json:"images"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Items) != 1 {
		t.Fatalf("items = %+v", body.Items)
	}
	it := body.Items[0]
	if it.Extra.Kind != "review" || it.Extra.FilmTitle != "Dune: Part Three" || it.Extra.FilmYear != 2026 {
		t.Fatalf("extra = %+v", it.Extra)
	}
	if it.Extra.Rating != 2.5 || !it.Extra.Liked || !it.Extra.Rewatch {
		t.Fatalf("flags = %+v", it.Extra)
	}
	if it.Extra.WatchedDate != "2026-12-09" || it.Extra.MovieID != "1170608" {
		t.Fatalf("diary = %+v", it.Extra)
	}
	if len(it.Images) != 1 || !strings.Contains(it.Images[0], "dune.jpg") {
		t.Fatalf("images = %v", it.Images)
	}
}

func TestLetterboxdErrors(t *testing.T) {
	h := newLetterboxdServer(t)

	rec := get(t, h, "/rss/letterboxd/ghost")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("ghost status = %d body=%s", rec.Code, rec.Body.String())
	}

	rec = get(t, h, "/rss/letterboxd/acme?filter=bad")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad filter status = %d body=%s", rec.Code, rec.Body.String())
	}
}
