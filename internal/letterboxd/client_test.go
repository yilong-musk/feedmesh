package letterboxd

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// sampleFeed mirrors the document Letterboxd serves: a review, a watch and a
// list, with the vendor fields in the letterboxd: namespace.
const sampleFeed = `<?xml version='1.0' encoding='utf-8'?>
<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:letterboxd="https://letterboxd.com">
  <channel>
    <title>Letterboxd - acme</title>
    <link>https://letterboxd.com/acme/</link>
    <description>Letterboxd - acme</description>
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
      <letterboxd:rewatch>No</letterboxd:rewatch>
      <letterboxd:filmTitle>Nosferatu</letterboxd:filmTitle>
      <letterboxd:filmYear>2024</letterboxd:filmYear>
      <letterboxd:memberLike>No</letterboxd:memberLike>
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

func newTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return New(Config{BaseURL: srv.URL, Timeout: 2 * time.Second})
}

func TestFeedParsesEntries(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/acme/rss/" {
			t.Errorf("path = %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(sampleFeed))
	})

	res, err := c.Feed(context.Background(), "acme", MaxLimit)
	if err != nil {
		t.Fatalf("Feed: %v", err)
	}
	if res.User != "acme" || res.Title != "Letterboxd - acme" {
		t.Fatalf("header = %q / %q", res.User, res.Title)
	}
	if len(res.Entries) != 3 {
		t.Fatalf("entries = %d, want 3", len(res.Entries))
	}

	review := res.Entries[0]
	if review.Kind != "review" {
		t.Errorf("kind = %q", review.Kind)
	}
	if review.FilmTitle != "Dune: Part Three" || review.FilmYear != 2026 {
		t.Errorf("film = %q / %d", review.FilmTitle, review.FilmYear)
	}
	if review.Rating != 2.5 || !review.Liked || !review.Rewatch {
		t.Errorf("rating/liked/rewatch = %v / %v / %v", review.Rating, review.Liked, review.Rewatch)
	}
	if got := review.WatchedDate.Format("2006-01-02"); got != "2026-12-09" {
		t.Errorf("watched = %q", got)
	}
	if got := review.Published.UTC().Format(time.RFC3339); got != "2026-12-09T22:04:20Z" {
		t.Errorf("published = %q", got)
	}
	if review.MovieID != "1170608" || review.Author != "acme" {
		t.Errorf("movie/author = %q / %q", review.MovieID, review.Author)
	}
	if review.DescriptionHTML == "" {
		t.Error("description dropped")
	}

	watch := res.Entries[1]
	if watch.Kind != "watch" || watch.Rating != 0 || watch.Liked || watch.Rewatch {
		t.Errorf("watch = %+v", watch)
	}
	list := res.Entries[2]
	if list.Kind != "list" || list.Title != "Best of 2026" || !list.WatchedDate.IsZero() {
		t.Errorf("list = %+v", list)
	}
}

func TestFeedLimit(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(sampleFeed))
	})
	res, err := c.Feed(context.Background(), "acme", 2)
	if err != nil {
		t.Fatalf("Feed: %v", err)
	}
	if len(res.Entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(res.Entries))
	}
}

func TestFeedEmptyIsValid(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<?xml version="1.0"?><rss version="2.0"><channel><title>Letterboxd - newbie</title></channel></rss>`))
	})
	res, err := c.Feed(context.Background(), "newbie", DefaultLimit)
	if err != nil {
		t.Fatalf("Feed: %v", err)
	}
	if len(res.Entries) != 0 {
		t.Fatalf("entries = %d", len(res.Entries))
	}
}

func TestFeedStatusMapping(t *testing.T) {
	cases := []struct {
		status int
		body   string
		want   error
	}{
		{http.StatusNotFound, "not found", ErrUserNotFound},
		{http.StatusForbidden, "Just a moment...", ErrBlocked},
		{http.StatusTooManyRequests, "slow down", ErrRateLimited},
		{http.StatusBadGateway, "bad gateway", ErrUpstream},
		{http.StatusOK, "<html><body>not a feed</body></html>", ErrBadFeed},
	}
	for _, tc := range cases {
		c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(tc.body))
		})
		_, err := c.Feed(context.Background(), "acme", DefaultLimit)
		if !errors.Is(err, tc.want) {
			t.Errorf("status %d: err = %v, want %v", tc.status, err, tc.want)
		}
	}
}

func TestNormalizeUser(t *testing.T) {
	for _, ok := range []string{"acme", "dave_chen", "dave-chen", "User42"} {
		if _, err := NormalizeUser(ok); err != nil {
			t.Errorf("%q rejected: %v", ok, err)
		}
	}
	for _, bad := range []string{"", " ", "../etc", "a/b", "dave chen", string(make([]byte, 31))} {
		if _, err := NormalizeUser(bad); !errors.Is(err, ErrInvalidUser) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestKindOf(t *testing.T) {
	cases := map[string]string{
		"letterboxd-review-1": "review",
		"letterboxd-watch-2":  "watch",
		"letterboxd-list-3":   "list",
		"other-4":             "entry",
		"":                    "entry",
	}
	for guid, want := range cases {
		if got := kindOf(guid); got != want {
			t.Errorf("%q = %q, want %q", guid, got, want)
		}
	}
}
