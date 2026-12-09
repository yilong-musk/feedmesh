package feed

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yilong-musk/feedmesh/internal/apperr"
	"github.com/yilong-musk/feedmesh/internal/cache"
	"github.com/yilong-musk/feedmesh/internal/github"
	"github.com/yilong-musk/feedmesh/internal/logx"
)

// githubTrendingPage is a two-card slice of the trending listing.
const githubTrendingPage = `<!DOCTYPE html><html><body>
<article class="Box-row">
  <h2 class="h3 lh-condensed"><a href="/acme/alpha" class="Link"><span class="text-normal">acme /</span> alpha</a></h2>
  <p class="col-9 color-fg-muted my-1 tmp-pr-4">Alpha does things</p>
  <div class="f6 color-fg-muted mt-2">
    <span itemprop="programmingLanguage">Go</span>
    <a href="/acme/alpha/stargazers"><svg><path d="M8 .25"></path></svg> 12,345 </a>
    <a href="/acme/alpha/forks"><svg></svg> 678 </a>
    <span>Built by <a href="/alice" data-hovercard-url="/users/alice/hovercard"><img></a></span>
    <span>321 stars today</span>
  </div>
</article>
<article class="Box-row">
  <h2 class="h3 lh-condensed"><a href="/acme/beta" class="Link"><span class="text-normal">acme /</span> beta</a></h2>
  <p class="col-9 color-fg-muted my-1 tmp-pr-4">Beta is smaller</p>
  <div class="f6 color-fg-muted mt-2">
    <a href="/acme/beta/stargazers"><svg></svg> 100 </a>
    <a href="/acme/beta/forks"><svg></svg> 5 </a>
    <span>9 stars today</span>
  </div>
</article>
</body></html>`

func newGitHubTrendingService(t *testing.T, handler http.HandlerFunc) *Service {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c, err := cache.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return NewService(Clients{
		GitHub: github.New(github.Config{BaseURL: srv.URL, Timeout: 2 * time.Second}),
	}, c, logx.Discard(), DefaultTTLs())
}

func TestGetGitHubTrending(t *testing.T) {
	var gotPath string
	s := newGitHubTrendingService(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(githubTrendingPage))
	})

	f, err := s.GetGitHubTrending(context.Background(), "", "", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/trending" {
		t.Fatalf("path = %q", gotPath)
	}
	if f.Title() != "GitHub trending (daily)" {
		t.Fatalf("title = %q", f.Title())
	}
	if f.TTL != 30 {
		t.Fatalf("ttl = %d", f.TTL)
	}
	if len(f.Items) != 2 {
		t.Fatalf("items = %d", len(f.Items))
	}
	it := f.Items[0]
	if it.Title != "acme/alpha" || it.URL != "https://github.com/acme/alpha" {
		t.Fatalf("item = %+v", it)
	}
	extra, ok := it.Extra.(githubExtra)
	if !ok || extra.Kind != "trending" || extra.StarsToday != 321 || extra.StarsTotal != 12345 || extra.Forks != 678 {
		t.Fatalf("extra = %#v", it.Extra)
	}
	if extra.Language != "Go" || extra.Period != "daily" {
		t.Fatalf("extra = %#v", extra)
	}
	if !strings.Contains(it.HTML, "+321 stars today") {
		t.Fatalf("html = %q", it.HTML)
	}
	if !strings.Contains(it.HTML, "+321 stars today") || !strings.Contains(it.HTML, "12,345 stars") {
		t.Fatalf("html = %q", it.HTML)
	}
}

func TestGetGitHubTrendingLanguageAndPeriod(t *testing.T) {
	var gotPath, gotSince string
	s := newGitHubTrendingService(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotSince = r.URL.Query().Get("since")
		_, _ = w.Write([]byte(githubTrendingPage))
	})
	f, err := s.GetGitHubTrending(context.Background(), "weekly", "go", 1, false)
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/trending/go" || gotSince != "weekly" {
		t.Fatalf("path = %q since = %q", gotPath, gotSince)
	}
	if f.Title() != "GitHub trending (weekly, go)" {
		t.Fatalf("title = %q", f.Title())
	}
	if len(f.Items) != 1 {
		t.Fatalf("limit not applied: %d", len(f.Items))
	}
}

func TestGetGitHubTrendingErrors(t *testing.T) {
	s := newGitHubTrendingService(t, func(w http.ResponseWriter, r *http.Request) {})
	_, err := s.GetGitHubTrending(context.Background(), "yearly", "", 5, false)
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != apperr.CodeBadRequest {
		t.Fatalf("bad period: %v", err)
	}
	_, err = s.GetGitHubTrending(context.Background(), "", "go/../../x", 5, false)
	if !errors.As(err, &ae) || ae.Code != apperr.CodeBadRequest {
		t.Fatalf("bad language: %v", err)
	}
}
