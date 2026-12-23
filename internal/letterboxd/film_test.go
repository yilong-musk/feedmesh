package letterboxd

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestFilmSlug(t *testing.T) {
	maxSlug := strings.Repeat("a", 220)
	if !ValidSlug(maxSlug) || ValidSlug(maxSlug+"a") {
		t.Error("expected a 220-byte slug limit")
	}
	for _, path := range []string{"/film/parasite-2019/", "/a_b/film/parasite-2019", "/user/film/parasite-2019/12/?a=b#x"} {
		if got := FilmSlug(DefaultBaseURL + path); got != "parasite-2019" || !ValidSlug(got) {
			t.Errorf("%q: %q", path, got)
		}
	}
	for _, raw := range []string{
		"https://letterboxd.com.evil/film/a/",
		"https://x@letterboxd.com/film/a/",
		"https://letterboxd.com:81/film/a/",
		"/film/a/",
		DefaultBaseURL + "/film/a/2/",
		DefaultBaseURL + "/u/film/a/reviews/",
		DefaultBaseURL + "/u%2Ffilm/a/",
		DefaultBaseURL + "/../film/a/",
	} {
		if FilmSlug(raw) != "" {
			t.Errorf("accepted %q", raw)
		}
	}
	for _, slug := range []string{"", "..", "../a", "-", "a/b", "a?b", "a#b", "a%2fb", "a b", strings.Repeat("a", 256)} {
		if ValidSlug(slug) {
			t.Errorf("accepted %q", slug)
		}
	}
}

func TestClientRejectsRedirect(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("followed redirect") }))
	defer target.Close()
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, http.StatusFound) })
	if _, err := c.Feed(t.Context(), "member", 1); !errors.Is(err, ErrUpstream) {
		t.Errorf("redirect: %v", err)
	}
}

func TestFilmBlockDoesNotBlockRSS(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/member/rss/" {
			w.WriteHeader(404)
			return
		}
		w.WriteHeader(403)
	})
	if _, err := c.Film(t.Context(), "test"); !errors.Is(err, ErrBlocked) {
		t.Fatal(err)
	}
	if _, err := c.Feed(t.Context(), "member", 1); !errors.Is(err, ErrUserNotFound) {
		t.Fatal(err)
	}
}

func TestChallengeCooldown(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		header     bool
	}{
		{"title", "<html><title>Just a moment...</title></html>", false},
		{"script", "<script>window._cf_chl_opt = {};</script>", false},
		{"header", "<html></html>", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int32
			c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				if tc.header {
					w.Header().Set("Cf-Mitigated", "challenge")
				}
				_, _ = w.Write([]byte(tc.body))
			})
			for range 2 {
				if _, err := c.Film(t.Context(), "test"); !errors.Is(err, ErrBlocked) {
					t.Errorf("film: %v", err)
				}
			}
			if hits.Load() != 1 {
				t.Errorf("film requests: %d", hits.Load())
			}
			for range 2 {
				if _, err := c.Feed(t.Context(), "member", 1); !errors.Is(err, ErrBlocked) {
					t.Errorf("feed: %v", err)
				}
			}
			if hits.Load() != 2 {
				t.Errorf("total requests: %d", hits.Load())
			}
		})
	}
}

func TestClientCooldown(t *testing.T) {
	for status, want := range map[int]error{403: ErrBlocked, 429: ErrRateLimited} {
		var hits atomic.Int32
		c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { hits.Add(1); w.WriteHeader(status) })
		for _, user := range []string{"first", "second"} {
			if _, err := c.Feed(t.Context(), user, 1); !errors.Is(err, want) {
				t.Errorf("%d: %v", status, err)
			}
		}
		if hits.Load() != 1 {
			t.Errorf("%d: %d requests", status, hits.Load())
		}
	}
}

// Trimmed from /film/parasite-2019/.
const parasitePage = `<script type="application/ld+json">
/* <![CDATA[ */
{"@type":"Movie","url":"https://letterboxd.com/film/parasite-2019/","dateCreated":"2019-05-21","name":"Parasite","@id":"https://letterboxd.com/film/parasite-2019/","aggregateRating":{"bestRating":5,"reviewCount":831113,"@type":"AggregateRating","ratingValue":4.51,"ratingCount":6152906,"worstRating":0.5}}
/* ]]> */
</script>`

func TestFilm(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.RequestURI != "/film/parasite-2019/" || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected request: %s", r.RequestURI)
		}
		_, _ = w.Write([]byte(parasitePage))
	})
	if _, err := c.Film(t.Context(), "../a"); !errors.Is(err, ErrInvalidUser) {
		t.Errorf("invalid slug: %v", err)
	}
	got, err := c.Film(t.Context(), "parasite-2019")
	want := Film{Slug: "parasite-2019", Title: "Parasite", Year: 2019, Rating: 4.51, RatingCount: 6152906, ReviewCount: 831113}
	if err != nil || *got != want {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestFilmUnratedMainOnly(t *testing.T) {
	const main = `<script nonce="abc" type='application/ld+json'>{"@type":"Movie","name":"New","@id":"https://letterboxd.com/film/new/","dateCreated":"2027","related":{"aggregateRating":{"ratingValue":5,"ratingCount":20}}}</script>`
	got, err := parseFilm("new", []byte(parasitePage+main+parasitePage))
	if err != nil || *got != (Film{Slug: "new", Title: "New", Year: 2027}) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestFilmZeroReviews(t *testing.T) {
	page := strings.Replace(parasitePage, "831113", "0", 1)
	got, err := parseFilm("parasite-2019", []byte(page))
	if err != nil || got.Rating != 4.51 || got.RatingCount != 6152906 || got.ReviewCount != 0 {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestFilmRejectsUntrustedData(t *testing.T) {
	for name, page := range map[string]string{
		"foreign":          strings.ReplaceAll(parasitePage, "letterboxd.com", "example.org"),
		"conflicting":      strings.Replace(parasitePage, "parasite-2019", "other", 1),
		"anonymous":        `<script type="application/ld+json">{"@type":"Movie","name":"Related"}</script>`,
		"review":           strings.Replace(parasitePage, `"Movie"`, `"Review"`, 1),
		"data attribute":   strings.Replace(parasitePage, "type=", "data-type=", 1),
		"empty title":      strings.Replace(parasitePage, "Parasite", " ", 1),
		"invalid rating":   strings.Replace(parasitePage, "4.51", "8.6", 1),
		"negative count":   strings.Replace(parasitePage, "831113", "-1", 1),
		"missing ratings":  strings.Replace(parasitePage, `"ratingCount":6152906,`, "", 1),
		"missing reviews":  strings.Replace(parasitePage, `"reviewCount":831113,`, "", 1),
		"null reviews":     strings.Replace(parasitePage, "831113", "null", 1),
		"zero ratings":     strings.Replace(parasitePage, "6152906", "0", 1),
		"negative ratings": strings.Replace(parasitePage, "6152906", "-1", 1),
		"broken":           "<html>not a film</html>",
	} {
		if got, err := parseFilm("parasite-2019", []byte(page)); !errors.Is(err, ErrBadFeed) {
			t.Errorf("%s: got %+v, %v", name, got, err)
		}
	}
}

type filmTransport func(*http.Request) (*http.Response, error)

func (fn filmTransport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestFilmQueueAndCooldown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := New(Config{})
		release := make(chan struct{})
		hits := 0
		c.http.Transport = filmTransport(func(r *http.Request) (*http.Response, error) {
			hits++
			<-release
			return &http.Response{StatusCode: 429, Body: http.NoBody}, nil
		})
		done := make(chan error, 1)
		go func() { _, err := c.Film(t.Context(), "first"); done <- err }()
		synctest.Wait()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if _, err := c.Film(ctx, "other"); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("waiting: %v", err)
		}
		close(release)
		if err := <-done; !errors.Is(err, ErrRateLimited) {
			t.Fatal(err)
		}
		if _, err := c.Feed(t.Context(), "member", 1); !errors.Is(err, ErrRateLimited) || hits != 1 {
			t.Fatalf("cooldown: %v, hits=%d", err, hits)
		}
		time.Sleep(time.Minute)
		if _, err := c.Film(t.Context(), "other"); !errors.Is(err, ErrRateLimited) || hits != 2 {
			t.Fatalf("after cooldown: %v, hits=%d", err, hits)
		}
	})
}
