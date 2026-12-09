package feed

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yilong-musk/feedmesh/internal/cache"
	"github.com/yilong-musk/feedmesh/internal/github"
	"github.com/yilong-musk/feedmesh/internal/logx"
)

// githubDiscoveryJSON is a two-item Search API response.
const githubDiscoveryJSON = `{"total_count":2,"items":[
{"full_name":"alpha/one","description":"First project","language":"Go","stargazers_count":1000,"forks_count":50,"created_at":"2026-11-01T00:00:00Z","pushed_at":"2099-01-01T00:00:00Z","html_url":"https://github.com/alpha/one"},
{"full_name":"beta/two","description":"Second project","language":"Rust","stargazers_count":800,"forks_count":40,"created_at":"2026-11-02T00:00:00Z","pushed_at":"2099-01-01T00:00:00Z","html_url":"https://github.com/beta/two"}
]}`

func newGitHubDiscoveryService(t *testing.T, handler http.HandlerFunc) *Service {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c, err := cache.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return NewService(Clients{
		GitHub: github.New(github.Config{BaseURL: srv.URL, APIBaseURL: srv.URL, Timeout: 2 * time.Second}),
	}, c, logx.Discard(), DefaultTTLs())
}

func TestGetGitHubDiscoveryMapsAndCaches(t *testing.T) {
	calls := 0
	s := newGitHubDiscoveryService(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = w.Write([]byte(githubDiscoveryJSON))
	})

	first, err := s.GetGitHubNew(context.Background(), 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Items) != 2 || first.Title() != "GitHub new repositories (7 days)" {
		t.Fatalf("first = %+v", first)
	}
	extra, ok := first.Items[0].Extra.(githubExtra)
	if !ok || extra.Kind != "new" || extra.StarsTotal != 1000 || extra.Forks != 50 {
		t.Fatalf("extra = %#v", first.Items[0].Extra)
	}
	if first.TTL != 30 {
		t.Fatalf("ttl = %d", first.TTL)
	}

	second, err := s.GetGitHubNew(context.Background(), 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("cache miss: upstream calls = %d", calls)
	}
	if !second.Cached {
		t.Fatal("second read must report cached")
	}
}

func TestGetGitHubRisingKeepsPerDay(t *testing.T) {
	s := newGitHubDiscoveryService(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(githubDiscoveryJSON))
	})
	f, err := s.GetGitHubRising(context.Background(), 1, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Items) != 1 || f.Title() != "GitHub rising repositories" {
		t.Fatalf("feed = %+v", f)
	}
	extra, ok := f.Items[0].Extra.(githubExtra)
	if !ok || extra.Kind != "rising" || extra.PerDay <= 0 || extra.AgeDays <= 0 {
		t.Fatalf("extra = %#v", f.Items[0].Extra)
	}
}
