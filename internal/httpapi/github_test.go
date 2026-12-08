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
		GitHub: github.New(github.Config{BaseURL: upstream.URL, Timeout: 2 * time.Second}),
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
