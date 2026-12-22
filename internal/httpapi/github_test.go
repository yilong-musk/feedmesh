package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yilong-musk/feedmesh/internal/cache"
	"github.com/yilong-musk/feedmesh/internal/feed"
	"github.com/yilong-musk/feedmesh/internal/github"
	"github.com/yilong-musk/feedmesh/internal/httpapi"
	"github.com/yilong-musk/feedmesh/internal/logx"
)

const githubReleaseXML = `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom" xml:lang="en-US">
  <title>Release notes from demo</title>
  <entry>
    <id>tag:github.com,2008:Repository/1/v1.2.0</id>
    <updated>2026-12-07T03:37:58Z</updated>
    <link rel="alternate" type="text/html" href="https://github.com/acme/demo/releases/tag/v1.2.0"/>
    <title>v1.2.0</title>
    <content type="html">&lt;h2&gt;Changelog&lt;/h2&gt;&lt;p&gt;Faster sync.&lt;/p&gt;</content>
    <author><name>github-actions[bot]</name></author>
  </entry>
</feed>`

const githubCommitXML = `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom" xml:lang="en-US">
  <title>Recent Commits to demo:main</title>
  <entry>
    <id>tag:github.com,2008:Grit::Commit/abc123</id>
    <link rel="alternate" type="text/html" href="https://github.com/acme/demo/commit/abc123"/>
    <title>feat: add sync</title>
    <updated>2026-12-07T05:52:20Z</updated>
    <content type="html">&lt;pre&gt;feat: add sync&lt;/pre&gt;</content>
    <author><name>octocat</name></author>
  </entry>
</feed>`

const githubActivityXML = `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom" xml:lang="en-US">
  <title>octocat's Activity</title>
  <entry>
    <id>tag:github.com,2008:pr_created/1</id>
    <published>2026-12-08 06:07:00 -0800</published>
    <updated>2026-12-08 06:07:00 -0800</updated>
    <link rel="alternate" type="text/html" href="https://github.com/acme/demo/pull/7"/>
    <title>octocat opened a pull request in demo</title>
    <content type="html">&lt;div&gt;opened&lt;/div&gt;</content>
    <author><name>octocat</name></author>
  </entry>
</feed>`

// githubTrendingHTML is a two-card slice of the trending listing.
const githubTrendingHTML = `<!DOCTYPE html><html><body>
<article class="Box-row">
  <h2 class="h3 lh-condensed"><a href="/acme/alpha" class="Link"><span class="text-normal">acme /</span> alpha</a></h2>
  <p class="col-9 color-fg-muted my-1 tmp-pr-4">Alpha does things</p>
  <div class="f6 color-fg-muted mt-2">
    <span itemprop="programmingLanguage">Go</span>
    <a href="/acme/alpha/stargazers"><svg></svg> 12,345 </a>
    <a href="/acme/alpha/forks"><svg></svg> 678 </a>
    <span>321 stars today</span>
  </div>
</article>
</body></html>`

const githubSearchJSON = `{"total_count":2,"incomplete_results":false,"items":[
{"full_name":"alpha/one","description":"First project","language":"Go","stargazers_count":1000,"forks_count":50,"archived":false,"disabled":false,"created_at":"{created}","pushed_at":"{pushed}","html_url":"https://github.com/alpha/one"},
{"full_name":"gamma/three","description":"Steady project","language":"Rust","stargazers_count":900,"forks_count":30,"archived":false,"disabled":false,"created_at":"{created}","pushed_at":"{pushed}","html_url":"https://github.com/gamma/three"}
]}`

// newGitHubServer builds a handler whose GitHub client reads a local fake.
func newGitHubServer(t *testing.T) http.Handler {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/acme/demo/releases.atom":
			_, _ = w.Write([]byte(githubReleaseXML))
		case "/acme/demo/commits.atom", "/acme/demo/commits/release/v1.2.atom":
			_, _ = w.Write([]byte(githubCommitXML))
		case "/octocat.atom":
			_, _ = w.Write([]byte(githubActivityXML))
		case "/trending", "/trending/go":
			_, _ = w.Write([]byte(githubTrendingHTML))
		case "/search/repositories":
			now := time.Now().UTC()
			data := strings.NewReplacer("{created}", now.AddDate(0, 0, -30).Format(time.RFC3339), "{pushed}", now.AddDate(0, 0, -1).Format(time.RFC3339)).Replace(githubSearchJSON)
			_, _ = w.Write([]byte(data))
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
		GitHub: github.New(github.Config{BaseURL: upstream.URL, APIBaseURL: upstream.URL, Timeout: 2 * time.Second}),
	}, c, logx.Discard(), feed.DefaultTTLs())
	api := httpapi.New(httpapi.Config{
		Version: "test",
		Service: svc,
		Cache:   c,
		Log:     logx.Discard(),
	})
	return api.Handler()
}

func TestGitHubRSSRoutes(t *testing.T) {
	h := newGitHubServer(t)
	cases := []struct {
		path string
		want []string
	}{
		{"/rss/github/acme/demo/releases", []string{"<title>acme/demo releases</title>", "<title>v1.2.0</title>", "<ttl>10</ttl>"}},
		{"/rss/github/acme/demo/commits", []string{"<title>acme/demo commits</title>", "<title>feat: add sync</title>"}},
		{"/rss/github/acme/demo/commits/release/v1.2", []string{"<title>acme/demo commits (release/v1.2)</title>", "<title>feat: add sync</title>"}},
		{"/rss/github/octocat", []string{"<title>octocat on GitHub</title>", "<title>octocat opened a pull request in demo</title>"}},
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
	}
}

func TestGitHubJSONFeeds(t *testing.T) {
	h := newGitHubServer(t)

	rec := get(t, h, "/api/v1/github?feed=releases&owner=acme&repo=demo")
	if rec.Code != http.StatusOK {
		t.Fatalf("releases status = %d body=%s", rec.Code, rec.Body.String())
	}
	var releases struct {
		Provider string `json:"provider"`
		Title    string `json:"title"`
		Items    []struct {
			Title string `json:"title"`
			URL   string `json:"url"`
			Extra struct {
				Kind string `json:"kind"`
				Tag  string `json:"tag"`
			} `json:"extra"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &releases); err != nil {
		t.Fatal(err)
	}
	if releases.Provider != "github" || releases.Title != "acme/demo releases" || len(releases.Items) != 1 {
		t.Fatalf("releases = %+v", releases)
	}
	if releases.Items[0].Extra.Kind != "releases" || releases.Items[0].Extra.Tag != "v1.2.0" {
		t.Fatalf("extra = %+v", releases.Items[0].Extra)
	}

	rec = get(t, h, "/api/v1/github?feed=commits&owner=acme&repo=demo&ref=release/v1.2")
	if rec.Code != http.StatusOK {
		t.Fatalf("commits status = %d body=%s", rec.Code, rec.Body.String())
	}
	var commits struct {
		Items []struct {
			Extra struct {
				SHA string `json:"sha"`
				Ref string `json:"ref"`
			} `json:"extra"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &commits); err != nil {
		t.Fatal(err)
	}
	if len(commits.Items) != 1 || commits.Items[0].Extra.SHA != "abc123" || commits.Items[0].Extra.Ref != "release/v1.2" {
		t.Fatalf("commits = %+v", commits)
	}

	rec = get(t, h, "/api/v1/github?feed=activity&user=octocat")
	if rec.Code != http.StatusOK {
		t.Fatalf("activity status = %d body=%s", rec.Code, rec.Body.String())
	}
	var activity struct {
		Items []struct {
			Extra struct {
				Verb string `json:"verb"`
			} `json:"extra"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &activity); err != nil {
		t.Fatal(err)
	}
	if len(activity.Items) != 1 || activity.Items[0].Extra.Verb != "opened" {
		t.Fatalf("activity = %+v", activity)
	}
}

func TestGitHubUnknownFeed(t *testing.T) {
	h := newGitHubServer(t)
	rec := get(t, h, "/api/v1/github?feed=stars&owner=acme&repo=demo")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "BAD_REQUEST") {
		t.Fatalf("body = %s", rec.Body.String())
	}
}

func TestGitHubMissingTarget(t *testing.T) {
	h := newGitHubServer(t)
	rec := get(t, h, "/rss/github/acme/missing/releases")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "USER_NOT_FOUND") {
		t.Fatalf("body = %s", rec.Body.String())
	}
}

func TestGitHubTrendingRoutes(t *testing.T) {
	h := newGitHubServer(t)
	cases := []struct {
		path string
		want []string
	}{
		{"/rss/github/trending", []string{"<title>GitHub trending (daily)</title>", "<title>acme/alpha</title>", "<ttl>30</ttl>", "+321 stars today", "12,345 stars"}},
		{"/rss/github/trending/weekly", []string{"<title>GitHub trending (weekly)</title>"}},
		{"/rss/github/trending/daily.xml?language=go", []string{"<title>GitHub trending (daily, go)</title>"}},
	}
	for _, tc := range cases {
		rec := get(t, h, tc.path)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d body=%s", tc.path, rec.Code, rec.Body.String())
		}
		for _, want := range tc.want {
			if !strings.Contains(rec.Body.String(), want) {
				t.Fatalf("%s missing %q", tc.path, want)
			}
		}
	}
}

func TestGitHubTrendingJSON(t *testing.T) {
	h := newGitHubServer(t)
	rec := get(t, h, "/api/v1/github?feed=trending&period=weekly&language=go")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Provider string `json:"provider"`
		Title    string `json:"title"`
		Meta     struct {
			Kind     string `json:"kind"`
			Period   string `json:"period"`
			Language string `json:"language"`
		} `json:"meta"`
		Items []struct {
			Title string `json:"title"`
			Extra struct {
				Kind       string `json:"kind"`
				Period     string `json:"period"`
				StarsToday int64  `json:"stars_today"`
				StarsTotal int64  `json:"stars_total"`
				Forks      int64  `json:"forks"`
			} `json:"extra"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Provider != "github" || resp.Title != "GitHub trending (weekly, go)" {
		t.Fatalf("resp = %+v", resp)
	}
	if resp.Meta.Kind != "trending" || resp.Meta.Period != "weekly" || resp.Meta.Language != "go" {
		t.Fatalf("meta = %+v", resp.Meta)
	}
	if len(resp.Items) != 1 || resp.Items[0].Title != "acme/alpha" {
		t.Fatalf("items = %+v", resp.Items)
	}
	extra := resp.Items[0].Extra
	if extra.Kind != "trending" || extra.StarsToday != 321 || extra.StarsTotal != 12345 || extra.Forks != 678 {
		t.Fatalf("extra = %+v", extra)
	}
}

func TestGitHubDiscoveryRoutes(t *testing.T) {
	h := newGitHubServer(t)
	cases := []struct {
		path string
		want []string
	}{
		{"/rss/github/new", []string{"<title>GitHub new repositories (7 days)</title>", "<title>alpha/one</title>", "<ttl>30</ttl>"}},
		{"/rss/github/rising", []string{"<title>GitHub rising repositories</title>", "<title>alpha/one</title>", "/day"}},
	}
	for _, tc := range cases {
		rec := get(t, h, tc.path)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d body=%s", tc.path, rec.Code, rec.Body.String())
		}
		for _, want := range tc.want {
			if !strings.Contains(rec.Body.String(), want) {
				t.Fatalf("%s missing %q", tc.path, want)
			}
		}
	}
}

func TestGitHubDiscoveryJSON(t *testing.T) {
	h := newGitHubServer(t)
	for _, kind := range []string{"new", "rising"} {
		rec := get(t, h, "/api/v1/github?feed="+kind+"&limit=1")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d body=%s", kind, rec.Code, rec.Body.String())
		}
		var resp struct {
			Provider string `json:"provider"`
			Meta     struct {
				Kind string `json:"kind"`
			} `json:"meta"`
			Items []struct {
				Title string `json:"title"`
				Extra struct {
					Kind       string  `json:"kind"`
					StarsTotal int64   `json:"stars_total"`
					PerDay     float64 `json:"per_day"`
				} `json:"extra"`
			} `json:"items"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.Provider != "github" || resp.Meta.Kind != kind {
			t.Fatalf("%s resp = %+v", kind, resp)
		}
		if len(resp.Items) != 1 || resp.Items[0].Title != "alpha/one" {
			t.Fatalf("%s items = %+v", kind, resp.Items)
		}
		if resp.Items[0].Extra.Kind != kind || resp.Items[0].Extra.StarsTotal != 1000 {
			t.Fatalf("%s extra = %+v", kind, resp.Items[0].Extra)
		}
		if kind == "rising" && resp.Items[0].Extra.PerDay <= 0 {
			t.Fatalf("rising per_day = %v", resp.Items[0].Extra.PerDay)
		}
	}
}
