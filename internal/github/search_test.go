package github

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// searchBody is a Search API response with repositories that exercise every
// rising filter.
const searchBody = `{
  "total_count": 6,
  "incomplete_results": false,
  "items": [
    {"full_name":"alpha/one","description":"First project","language":"Go","stargazers_count":1000,"forks_count":50,"archived":false,"disabled":false,"created_at":"2026-12-01T00:00:00Z","pushed_at":"2026-12-08T00:00:00Z","html_url":"https://github.com/alpha/one"},
    {"full_name":"beta/two","description":"Too few forks","language":"Go","stargazers_count":500,"forks_count":2,"archived":false,"disabled":false,"created_at":"2026-11-20T00:00:00Z","pushed_at":"2026-12-08T00:00:00Z","html_url":"https://github.com/beta/two"},
    {"full_name":"gamma/three","description":"Older but steady","language":"Rust","stargazers_count":900,"forks_count":30,"archived":false,"disabled":false,"created_at":"2026-11-01T00:00:00Z","pushed_at":"2026-12-08T00:00:00Z","html_url":"https://github.com/gamma/three"},
    {"full_name":"delta/four","description":"Archived","language":"C","stargazers_count":800,"forks_count":80,"archived":true,"disabled":false,"created_at":"2026-10-01T00:00:00Z","pushed_at":"2026-12-08T00:00:00Z","html_url":"https://github.com/delta/four"},
    {"full_name":"epsilon/five","description":"Too young","language":"Go","stargazers_count":300,"forks_count":20,"archived":false,"disabled":false,"created_at":"2026-12-05T00:00:00Z","pushed_at":"2026-12-08T00:00:00Z","html_url":"https://github.com/epsilon/five"},
    {"full_name":"zeta/six","description":"Stopped moving","language":"Go","stargazers_count":400,"forks_count":20,"archived":false,"disabled":false,"created_at":"2026-10-01T00:00:00Z","pushed_at":"2026-11-01T00:00:00Z","html_url":"https://github.com/zeta/six"}
  ]
}`

func newSearchClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c := New(Config{BaseURL: srv.URL, APIBaseURL: srv.URL, Timeout: 2 * time.Second})
	c.now = func() time.Time { return time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC) }
	return c
}

func TestNewRepos(t *testing.T) {
	var gotPath, gotQ, gotSort, gotPerPage string
	c := newSearchClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQ = r.URL.Query().Get("q")
		gotSort = r.URL.Query().Get("sort")
		gotPerPage = r.URL.Query().Get("per_page")
		_, _ = w.Write([]byte(searchBody))
	})

	res, err := c.NewRepos(context.Background(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/search/repositories" {
		t.Fatalf("path = %q", gotPath)
	}
	if gotQ != "created:>2026-12-02 stars:>150" {
		t.Fatalf("q = %q", gotQ)
	}
	if gotSort != "stars" || gotPerPage != "30" {
		t.Fatalf("sort = %q per_page = %q", gotSort, gotPerPage)
	}
	if len(res.Repos) != 2 {
		t.Fatalf("repos = %d", len(res.Repos))
	}
	first := res.Repos[0]
	if first.FullName != "alpha/one" || first.Stars != 1000 || first.Forks != 50 {
		t.Fatalf("first = %+v", first)
	}
	if first.URL != "https://github.com/alpha/one" {
		t.Fatalf("url = %q", first.URL)
	}
	if first.CreatedAt != time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC) {
		t.Fatalf("created = %v", first.CreatedAt)
	}
}

func TestRisingReposFiltersAndSorts(t *testing.T) {
	var gotQ string
	c := newSearchClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotQ = r.URL.Query().Get("q")
		_, _ = w.Write([]byte(searchBody))
	})
	res, err := c.RisingRepos(context.Background(), 10)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotQ, "created:>2026-09-10") || !strings.Contains(gotQ, "stars:200..25000") {
		t.Fatalf("q = %q", gotQ)
	}
	if len(res.Repos) != 2 {
		t.Fatalf("repos = %d: %+v", len(res.Repos), res.Repos)
	}
	if res.Repos[0].FullName != "alpha/one" || res.Repos[1].FullName != "gamma/three" {
		t.Fatalf("order = %q, %q", res.Repos[0].FullName, res.Repos[1].FullName)
	}
	if res.Repos[0].AgeDays != 8 {
		t.Fatalf("alpha age = %d", res.Repos[0].AgeDays)
	}
	if res.Repos[0].PerDay != 125 {
		t.Fatalf("alpha per day = %v", res.Repos[0].PerDay)
	}
}

func TestSearchRateLimit(t *testing.T) {
	c := newSearchClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.WriteHeader(http.StatusForbidden)
	})
	if _, err := c.NewRepos(context.Background(), 5); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("err = %v", err)
	}

	c = newSearchClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})
	if _, err := c.NewRepos(context.Background(), 5); !errors.Is(err, ErrBlocked) {
		t.Fatalf("err = %v", err)
	}
}

func TestSearchBadJSON(t *testing.T) {
	c := newSearchClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("not json"))
	})
	if _, err := c.NewRepos(context.Background(), 5); !errors.Is(err, ErrSearchUnavailable) {
		t.Fatalf("err = %v", err)
	}
}

func TestRisingEmptyAfterFilters(t *testing.T) {
	c := newSearchClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"total_count":0,"items":[]}`))
	})
	if _, err := c.RisingRepos(context.Background(), 5); !errors.Is(err, ErrSearchUnavailable) {
		t.Fatalf("err = %v", err)
	}
}

func TestSearchPageLink(t *testing.T) {
	link := searchPageLink("created:>2026-12-02 stars:>150")
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	if u.Host != "github.com" || u.Path != "/search" {
		t.Fatalf("link = %q", link)
	}
	if u.Query().Get("type") != "repositories" {
		t.Fatalf("link = %q", link)
	}
}

func TestSearchPrefersAnonymousAndNeverSendsTokenToHTML(t *testing.T) {
	var searchAuth, htmlAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search/repositories":
			searchAuth = r.Header.Get("Authorization")
			_, _ = w.Write([]byte(`{"total_count":0,"items":[]}`))
		case "/trending":
			htmlAuth = r.Header.Get("Authorization")
			_, _ = w.Write([]byte(`<html><body></body></html>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// A configured token must not be spent while the anonymous budget works.
	authed := New(Config{BaseURL: srv.URL, APIBaseURL: srv.URL, Token: "test-token"})
	if _, err := authed.search(context.Background(), "stars:>1", "stars", 1); err != nil {
		t.Fatalf("search: %v", err)
	}
	if searchAuth != "" {
		t.Fatalf("search sent Authorization = %q; the anonymous call goes first", searchAuth)
	}
	// The body does not parse, but the request has already been recorded.
	_, _ = authed.Trending(context.Background(), "daily", "", 1)
	if htmlAuth != "" {
		t.Fatalf("trending sent Authorization = %q; the HTML host must stay anonymous", htmlAuth)
	}
}

func TestSearchFallsBackToTokenWhenAnonymousIsRateLimited(t *testing.T) {
	var mu sync.Mutex
	var auths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auths = append(auths, r.Header.Get("Authorization"))
		attempt := len(auths)
		mu.Unlock()
		if attempt == 1 {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`{"total_count":0,"items":[]}`))
	}))
	defer srv.Close()

	c := New(Config{BaseURL: srv.URL, APIBaseURL: srv.URL, Token: "backup-token"})
	if _, err := c.search(context.Background(), "stars:>1", "stars", 1); err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(auths) != 2 {
		t.Fatalf("calls = %d, want 2 (anonymous then token)", len(auths))
	}
	if auths[0] != "" {
		t.Fatalf("first call sent Authorization = %q", auths[0])
	}
	if auths[1] != "Bearer backup-token" {
		t.Fatalf("fallback Authorization = %q", auths[1])
	}
}
