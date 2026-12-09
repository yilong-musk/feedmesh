package github

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

// trendingPage is a two-card slice of github.com/trending?since=daily captured
// on 2026-12-09, trimmed to the elements the parser reads.
const trendingPage = `<!DOCTYPE html>
<html><body>
<article class="Box-row">
  <h2 class="h3 lh-condensed">
    <a href="/ChromeDevTools/chrome-devtools-mcp" class="Link"><svg aria-hidden="true"><path d="M2 2.5A2.5 2.5 0 0 1 4.5 0h8.75"></path></svg>
      <span class="text-normal">ChromeDevTools /</span>
      chrome-devtools-mcp</a>
  </h2>
  <p class="col-9 color-fg-muted my-1 tmp-pr-4">
    Chrome DevTools for coding agents
  </p>
  <div class="f6 color-fg-muted mt-2">
    <span class="d-inline-block ml-0 mr-3">
      <span class="repo-language-color" style="background-color: #3178c6"></span>
      <span itemprop="programmingLanguage">TypeScript</span>
    </span>
    <a href="/ChromeDevTools/chrome-devtools-mcp/stargazers" class="Link--muted d-inline-block mr-3">
      <svg><path d="M8 .25a.75.75 0 0 1 .673.418"></path></svg> 62,236
    </a>
    <a href="/ChromeDevTools/chrome-devtools-mcp/forks" class="Link--muted d-inline-block mr-3">
      <svg><path d="M5 5.372v.878c0 .414"></path></svg> 5,251
    </a>
    <span class="d-inline-block mr-3">
      Built by
          <a href="/OrKoN" data-hovercard-url="/users/OrKoN/hovercard"><img src="https://avatars.githubusercontent.com/u/399150?s=40&amp;v=4" alt="@OrKoN"></a>
          <a href="/apps/dependabot"><img src="https://avatars.githubusercontent.com/in/29110?s=40&amp;v=4" alt="@dependabot"></a>
    </span>
    <span class="d-inline-block float-sm-right">398 stars today</span>
  </div>
</article>
<article class="Box-row">
  <h2 class="h3 lh-condensed">
    <a href="/acme/no-language" class="Link">
      <span class="text-normal">acme /</span>
      no-language</a>
  </h2>
  <p class="col-9 color-fg-muted my-1 tmp-pr-4">A repo without a language</p>
  <div class="f6 color-fg-muted mt-2">
    <a href="/acme/no-language/stargazers"><svg></svg> 1,204 </a>
    <a href="/acme/no-language/forks"><svg></svg> 12 </a>
    <span>77 stars today</span>
  </div>
</article>
</body></html>`

func newTrendingClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	return newTestClient(t, handler)
}

func TestTrendingParsesCards(t *testing.T) {
	var gotPath, gotAccept string
	c := newTrendingClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.RequestURI()
		gotAccept = r.Header.Get("Accept")
		_, _ = w.Write([]byte(trendingPage))
	})

	res, err := c.Trending(context.Background(), "", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/trending?since=daily" {
		t.Fatalf("path = %q", gotPath)
	}
	if !strings.Contains(gotAccept, "text/html") {
		t.Fatalf("accept = %q", gotAccept)
	}
	if len(res.Repos) != 2 {
		t.Fatalf("repos = %d", len(res.Repos))
	}
	first := res.Repos[0]
	if first.Owner != "ChromeDevTools" || first.Repo != "chrome-devtools-mcp" {
		t.Fatalf("repo = %q/%q", first.Owner, first.Repo)
	}
	if first.FullName() != "ChromeDevTools/chrome-devtools-mcp" {
		t.Fatalf("full name = %q", first.FullName())
	}
	if first.Description != "Chrome DevTools for coding agents" {
		t.Fatalf("description = %q", first.Description)
	}
	if first.Language != "TypeScript" {
		t.Fatalf("language = %q", first.Language)
	}
	if first.Stars != 62236 || first.Forks != 5251 || first.StarsToday != 398 {
		t.Fatalf("counts = %d/%d/%d", first.Stars, first.Forks, first.StarsToday)
	}
	if len(first.Contributors) != 2 || first.Contributors[0] != "OrKoN" || first.Contributors[1] != "dependabot" {
		t.Fatalf("contributors = %v", first.Contributors)
	}
	if first.URL != "https://github.com/ChromeDevTools/chrome-devtools-mcp" {
		t.Fatalf("url = %q", first.URL)
	}
	second := res.Repos[1]
	if second.Language != "" || second.Stars != 1204 || second.StarsToday != 77 {
		t.Fatalf("second = %+v", second)
	}
}

func TestTrendingLanguagePath(t *testing.T) {
	var gotPath, gotSince string
	c := newTrendingClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotSince = r.URL.Query().Get("since")
		_, _ = w.Write([]byte(trendingPage))
	})
	if _, err := c.Trending(context.Background(), "weekly", "c++", 5); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/trending/c++" || gotSince != "weekly" {
		t.Fatalf("path = %q since = %q", gotPath, gotSince)
	}
}

func TestTrendingRejectsBadInput(t *testing.T) {
	c := New(Config{BaseURL: "http://127.0.0.1:1", Timeout: time.Second})
	if _, err := c.Trending(context.Background(), "yearly", "", 5); !errors.Is(err, ErrInvalidPeriod) {
		t.Fatalf("period err = %v", err)
	}
	if _, err := c.Trending(context.Background(), "", "go/../x", 5); !errors.Is(err, ErrInvalidLanguage) {
		t.Fatalf("language err = %v", err)
	}
}

func TestTrendingEmptyPageFails(t *testing.T) {
	c := newTrendingClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html><body><p>layout changed</p></body></html>"))
	})
	if _, err := c.Trending(context.Background(), "", "", 5); !errors.Is(err, ErrBadTrendingPage) {
		t.Fatalf("err = %v", err)
	}
}

func TestTrendingLimitClamp(t *testing.T) {
	c := newTrendingClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(trendingPage))
	})
	res, err := c.Trending(context.Background(), "", "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Repos) != 1 {
		t.Fatalf("repos = %d", len(res.Repos))
	}
}
