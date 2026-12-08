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

// githubReleaseAtom is a two-release slice shaped like GitHub's feed, with a
// script element in the body to prove the sanitizer strips it.
const githubReleaseAtom = `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom" xml:lang="en-US">
  <title>Release notes from demo</title>
  <entry>
    <id>tag:github.com,2008:Repository/1/v1.2.0</id>
    <updated>2026-12-07T03:37:58Z</updated>
    <link rel="alternate" type="text/html" href="https://github.com/acme/demo/releases/tag/v1.2.0"/>
    <title>v1.2.0</title>
    <content type="html">&lt;h2&gt;Changelog&lt;/h2&gt;&lt;p&gt;Faster sync.&lt;/p&gt;&lt;script&gt;alert(1)&lt;/script&gt;</content>
    <author><name>github-actions[bot]</name></author>
  </entry>
  <entry>
    <id>tag:github.com,2008:Repository/1/v1.1.0</id>
    <updated>2026-11-01T00:00:00Z</updated>
    <link rel="alternate" type="text/html" href="https://github.com/acme/demo/releases/tag/v1.1.0"/>
    <title>v1.1.0</title>
    <content type="html">&lt;p&gt;First release.&lt;/p&gt;</content>
    <author><name>github-actions[bot]</name></author>
  </entry>
</feed>`

// githubCommitAtom is a two-commit slice.
const githubCommitAtom = `<?xml version="1.0" encoding="UTF-8"?>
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
  <entry>
    <id>tag:github.com,2008:Grit::Commit/def456</id>
    <link rel="alternate" type="text/html" href="https://github.com/acme/demo/commit/def456"/>
    <title>fix: retry</title>
    <updated>2026-12-06T05:00:00Z</updated>
    <content type="html">&lt;pre&gt;fix: retry&lt;/pre&gt;</content>
    <author><name>octocat</name></author>
  </entry>
</feed>`

// githubActivityAtom is a two-entry activity slice with GitHub's non-RFC3339
// timestamp.
const githubActivityAtom = `<?xml version="1.0" encoding="UTF-8"?>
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
  <entry>
    <id>tag:github.com,2008:watch/2</id>
    <published>2026-12-07 01:00:00 -0800</published>
    <updated>2026-12-07 01:00:00 -0800</updated>
    <link rel="alternate" type="text/html" href="https://github.com/acme/demo"/>
    <title>octocat starred acme/demo</title>
    <content type="html">&lt;div&gt;starred&lt;/div&gt;</content>
    <author><name>octocat</name></author>
  </entry>
</feed>`

func newGitHubService(t *testing.T, handler http.HandlerFunc) *Service {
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

func TestGetGitHubWithoutProvider(t *testing.T) {
	s := NewService(Clients{}, nil, logx.Discard(), DefaultTTLs())
	for _, call := range []func() error{
		func() error {
			_, err := s.GetGitHubReleases(context.Background(), "acme", "demo", 5, false)
			return err
		},
		func() error {
			_, err := s.GetGitHubCommits(context.Background(), "acme", "demo", "", 5, false)
			return err
		},
		func() error { _, err := s.GetGitHubActivity(context.Background(), "octocat", 5, false); return err },
	} {
		if err := call(); err == nil {
			t.Fatal("calls must fail when the provider is not configured")
		}
	}
}

func TestGetGitHubReleases(t *testing.T) {
	s := newGitHubService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/acme/demo/releases.atom" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(githubReleaseAtom))
	})

	f, err := s.GetGitHubReleases(context.Background(), "acme", "demo", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if f.Title() != "acme/demo releases" {
		t.Fatalf("title = %q", f.Title())
	}
	if f.TTL != 10 {
		t.Fatalf("ttl = %d", f.TTL)
	}
	if len(f.Items) != 2 {
		t.Fatalf("items = %d", len(f.Items))
	}
	it := f.Items[0]
	if it.Title != "v1.2.0" {
		t.Fatalf("title = %q", it.Title)
	}
	if strings.Contains(it.HTML, "<script") {
		t.Fatalf("script survived sanitizing: %q", it.HTML)
	}
	if !strings.Contains(it.HTML, "<h2>Changelog</h2>") {
		t.Fatalf("html = %q", it.HTML)
	}
	if it.Text != "Changelog Faster sync." && !strings.Contains(it.Text, "Changelog") {
		t.Fatalf("text = %q", it.Text)
	}
	extra, ok := it.Extra.(githubExtra)
	if !ok || extra.Kind != "releases" || extra.Tag != "v1.2.0" {
		t.Fatalf("extra = %#v", it.Extra)
	}
	if f.Items[0].CreatedAt != time.Date(2026, 12, 7, 3, 37, 58, 0, time.UTC) {
		t.Fatalf("created = %v", f.Items[0].CreatedAt)
	}
}

func TestGetGitHubCommitsKeepsRefSlash(t *testing.T) {
	var gotPath string
	s := newGitHubService(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(githubCommitAtom))
	})

	f, err := s.GetGitHubCommits(context.Background(), "acme", "demo", "release/v1.2", 1, false)
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/acme/demo/commits/release/v1.2.atom" {
		t.Fatalf("path = %q", gotPath)
	}
	if len(f.Items) != 1 {
		t.Fatalf("limit not applied: %d", len(f.Items))
	}
	extra, ok := f.Items[0].Extra.(githubExtra)
	if !ok || extra.SHA != "abc123" || extra.Ref != "release/v1.2" {
		t.Fatalf("extra = %#v", f.Items[0].Extra)
	}
}

func TestGetGitHubActivity(t *testing.T) {
	s := newGitHubService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/octocat.atom" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(githubActivityAtom))
	})

	f, err := s.GetGitHubActivity(context.Background(), "@octocat", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Items) != 2 {
		t.Fatalf("items = %d", len(f.Items))
	}
	if f.Title() != "octocat on GitHub" {
		t.Fatalf("title = %q", f.Title())
	}
	extra, ok := f.Items[0].Extra.(githubExtra)
	if !ok || extra.Verb != "opened" {
		t.Fatalf("extra = %#v", f.Items[0].Extra)
	}
	// 2026-12-08 06:07:00 -0800 is 14:07 UTC.
	if f.Items[0].CreatedAt != time.Date(2026, 12, 8, 14, 7, 0, 0, time.UTC) {
		t.Fatalf("created = %v", f.Items[0].CreatedAt)
	}
}

func TestGetGitHubErrors(t *testing.T) {
	cases := []struct {
		name   string
		status int
		want   string
	}{
		{"missing", http.StatusNotFound, apperr.CodeUserNotFound},
		{"rate limited", http.StatusTooManyRequests, apperr.CodeRateLimited},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newGitHubService(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
			})
			_, err := s.GetGitHubReleases(context.Background(), "acme", "demo", 5, false)
			var ae *apperr.Error
			if !errors.As(err, &ae) {
				t.Fatalf("err = %v", err)
			}
			if ae.Code != tc.want {
				t.Fatalf("code = %q, want %q", ae.Code, tc.want)
			}
		})
	}

	s := newGitHubService(t, func(w http.ResponseWriter, r *http.Request) {})
	_, err := s.GetGitHubReleases(context.Background(), "../evil", "demo", 5, false)
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != apperr.CodeBadRequest {
		t.Fatalf("invalid owner: %v", err)
	}
}

func TestGetGitHubCacheWidens(t *testing.T) {
	requests := 0
	s := newGitHubService(t, func(w http.ResponseWriter, r *http.Request) {
		requests++
		_, _ = w.Write([]byte(githubCommitAtom))
	})

	narrow, err := s.GetGitHubCommits(context.Background(), "acme", "demo", "main", 1, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(narrow.Items) != 1 || requests != 1 {
		t.Fatalf("narrow: items=%d requests=%d", len(narrow.Items), requests)
	}
	wide, err := s.GetGitHubCommits(context.Background(), "acme", "demo", "main", 2, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(wide.Items) != 2 {
		t.Fatalf("wide items = %d", len(wide.Items))
	}
	if requests != 1 {
		t.Fatalf("a wider request must be served from the full page, requests = %d", requests)
	}
	if !wide.Cached {
		t.Fatal("wide read must report cached")
	}
}
