package github

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// releaseFeed is a trimmed copy of github.com/yilong-musk/feedmesh/releases.atom
// captured on 2026-12-08. The body keeps the real content shape (HTML with
// changelog headings) and the RFC 3339 timestamp.
const releaseFeed = `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom" xmlns:media="http://search.yahoo.com/mrss/" xml:lang="en-US">
  <id>tag:github.com,2008:https://github.com/yilong-musk/feedmesh/releases</id>
  <link type="text/html" rel="alternate" href="https://github.com/yilong-musk/feedmesh/releases"/>
  <title>Release notes from feedmesh</title>
  <updated>2026-12-07T03:37:58Z</updated>
  <entry>
    <id>tag:github.com,2008:Repository/1430998270/v0.1.4</id>
    <updated>2026-12-07T03:37:58Z</updated>
    <link rel="alternate" type="text/html" href="https://github.com/yilong-musk/feedmesh/releases/tag/v0.1.4"/>
    <title>v0.1.4</title>
    <content type="html">&lt;h2&gt;Changelog&lt;/h2&gt;
&lt;ul&gt;
&lt;li&gt;&lt;a class="commit-link" href="https://github.com/yilong-musk/feedmesh/commit/abc123"&gt;abc123&lt;/a&gt; fix(docs): reserve room for the icon&lt;/li&gt;
&lt;/ul&gt;</content>
    <author><name>github-actions[bot]</name></author>
    <media:thumbnail height="30" width="30" url="https://avatars.githubusercontent.com/u/41898282?v=4"/>
  </entry>
  <entry>
    <id>tag:github.com,2008:Repository/1430998270/v0.1.3</id>
    <updated>2026-11-26T05:15:19Z</updated>
    <link rel="alternate" type="text/html" href="https://github.com/yilong-musk/feedmesh/releases/tag/v0.1.3"/>
    <title>v0.1.3</title>
    <content type="html">&lt;h2&gt;Changelog&lt;/h2&gt;&lt;p&gt;JSON envelope.&lt;/p&gt;</content>
    <author><name>github-actions[bot]</name></author>
  </entry>
</feed>`

// commitFeed keeps the indented title and the short <pre> body GitHub serves.
const commitFeed = `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom" xml:lang="en-US">
  <id>tag:github.com,2008:/yilong-musk/feedmesh/commits/master</id>
  <title>Recent Commits to feedmesh:master</title>
  <entry>
    <id>tag:github.com,2008:Grit::Commit/12be02b04ee22035b793494ca8e14417eb3715f5</id>
    <link rel="alternate" type="text/html" href="https://github.com/yilong-musk/feedmesh/commit/12be02b04ee22035b793494ca8e14417eb3715f5"/>
    <title>
        Merge pull request #59 from yilong-musk/fix/platform-column-width
    </title>
    <updated>2026-12-07T05:52:20Z</updated>
    <content type="html">
      &lt;pre style='white-space:pre-wrap;width:81ex'&gt;Merge pull request #59&lt;/pre&gt;
    </content>
    <author><name>yi long</name></author>
  </entry>
  <entry>
    <id>tag:github.com,2008:Grit::Commit/82aeb652f08f16572271e54de31cbc91b3f25011</id>
    <link rel="alternate" type="text/html" href="https://github.com/yilong-musk/feedmesh/commit/82aeb652f08f16572271e54de31cbc91b3f25011"/>
    <title>fix(docs): reserve room for the icon</title>
    <updated>2026-12-07T05:49:48Z</updated>
    <content type="html">&lt;pre&gt;fix(docs): reserve room&lt;/pre&gt;</content>
    <author><name>yi long</name></author>
  </entry>
</feed>`

// activityFeed keeps the non-RFC3339 timestamp GitHub uses on profile feeds
// and a mix of verbs.
const activityFeed = `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom" xml:lang="en-US">
  <id>tag:github.com,2008:/yilong-musk</id>
  <title>yilong-musk's Activity</title>
  <entry>
    <id>tag:github.com,2008:pr_created/22690462953</id>
    <published>2026-12-08 06:07:00 -0800</published>
    <updated>2026-12-08 06:07:00 -0800</updated>
    <link rel="alternate" type="text/html" href="https://github.com/yilong-musk/ice-box/pull/33"/>
    <title>yilong-musk opened a pull request in ice-box</title>
    <content type="html">&lt;div class="git-pull-request"&gt;opened&lt;/div&gt;</content>
    <author><name>yilong-musk</name></author>
  </entry>
  <entry>
    <id>tag:github.com,2008:push/1</id>
    <published>2026-12-07 22:45:42 -0800</published>
    <updated>2026-12-07 22:45:42 -0800</updated>
    <link rel="alternate" type="text/html" href="https://github.com/yilong-musk/feedmesh/compare/abc...def"/>
    <title>yilong-musk pushed to feedmesh</title>
    <content type="html">&lt;div&gt;pushed&lt;/div&gt;</content>
    <author><name>yilong-musk</name></author>
  </entry>
  <entry>
    <id>tag:github.com,2008:watch/1</id>
    <published>2026-12-06 01:02:03 -0800</published>
    <updated>2026-12-06 01:02:03 -0800</updated>
    <link rel="alternate" type="text/html" href="https://github.com/yilong-musk/feedmesh"/>
    <title>yilong-musk starred yilong-musk/feedmesh</title>
    <content type="html">&lt;div&gt;starred&lt;/div&gt;</content>
    <author><name>yilong-musk</name></author>
  </entry>
</feed>`

func newTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c := New(Config{BaseURL: srv.URL, Timeout: 5 * time.Second})
	return c
}

func TestReleasesParsesAtom(t *testing.T) {
	var gotPath string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		if ua := r.Header.Get("User-Agent"); ua == "" {
			t.Error("request carried no User-Agent")
		}
		_, _ = w.Write([]byte(releaseFeed))
	})

	res, err := c.Releases(context.Background(), "yilong-musk", "feedmesh", 5)
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/yilong-musk/feedmesh/releases.atom" {
		t.Fatalf("path = %q", gotPath)
	}
	if res.Kind != KindReleases || res.Title != "yilong-musk/feedmesh releases" {
		t.Fatalf("result = %+v", res)
	}
	if len(res.Entries) != 2 {
		t.Fatalf("entries = %d", len(res.Entries))
	}
	e := res.Entries[0]
	if e.Tag != "v0.1.4" {
		t.Fatalf("tag = %q", e.Tag)
	}
	if e.Updated != time.Date(2026, 12, 7, 3, 37, 58, 0, time.UTC) {
		t.Fatalf("updated = %v", e.Updated)
	}
	if e.Author != "github-actions[bot]" {
		t.Fatalf("author = %q", e.Author)
	}
	if !strings.Contains(e.Content, "<h2>Changelog</h2>") {
		t.Fatalf("content = %q", e.Content)
	}
}

func TestCommitsParsesRefAndSHA(t *testing.T) {
	var gotPath string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(commitFeed))
	})

	res, err := c.Commits(context.Background(), "yilong-musk", "feedmesh", "release/v0.4", 1)
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/yilong-musk/feedmesh/commits/release/v0.4.atom" {
		t.Fatalf("path = %q", gotPath)
	}
	if len(res.Entries) != 1 {
		t.Fatalf("limit not applied: %d entries", len(res.Entries))
	}
	e := res.Entries[0]
	if e.SHA != "12be02b04ee22035b793494ca8e14417eb3715f5" {
		t.Fatalf("sha = %q", e.SHA)
	}
	if e.Title != "Merge pull request #59 from yilong-musk/fix/platform-column-width" {
		t.Fatalf("title = %q", e.Title)
	}
	if res.Title != "yilong-musk/feedmesh commits (release/v0.4)" {
		t.Fatalf("feed title = %q", res.Title)
	}
}

func TestActivityParsesNonRFC3339Time(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(activityFeed))
	})
	res, err := c.Activity(context.Background(), "@yilong-musk", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Entries) != 3 {
		t.Fatalf("entries = %d", len(res.Entries))
	}
	e := res.Entries[0]
	if e.Verb != "opened" {
		t.Fatalf("verb = %q", e.Verb)
	}
	// 2026-12-08 06:07:00 -0800 is 14:07 UTC.
	if e.Updated != time.Date(2026, 12, 8, 14, 7, 0, 0, time.UTC) {
		t.Fatalf("updated = %v", e.Updated)
	}
	if res.Entries[2].Verb != "starred" {
		t.Fatalf("third verb = %q", res.Entries[2].Verb)
	}
}

func TestStatusMapping(t *testing.T) {
	cases := []struct {
		name   string
		status int
		want   error
	}{
		{"missing repository", http.StatusNotFound, ErrNotFound},
		{"no atom feed", http.StatusNotAcceptable, ErrNotAtom},
		{"rate limited", http.StatusTooManyRequests, ErrRateLimited},
		{"blocked", http.StatusForbidden, ErrBlocked},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
			})
			_, err := c.Releases(context.Background(), "owner", "repo", 5)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestHTMLShellIsNotCached(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<!DOCTYPE html><html><body>not a feed</body></html>"))
	})
	_, err := c.Releases(context.Background(), "owner", "repo", 5)
	if !errors.Is(err, ErrBadFeed) {
		t.Fatalf("err = %v", err)
	}
}

func TestEmptyFeedIsValid(t *testing.T) {
	const empty = `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom"><title>Empty</title></feed>`
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(empty))
	})
	res, err := c.Releases(context.Background(), "owner", "repo", 5)
	if err != nil {
		t.Fatalf("empty feed must not fail: %v", err)
	}
	if len(res.Entries) != 0 {
		t.Fatalf("entries = %d", len(res.Entries))
	}
}

func TestInputValidation(t *testing.T) {
	if _, err := NormalizeOwner("../etc"); !errors.Is(err, ErrInvalidOwner) {
		t.Fatalf("owner traversal accepted: %v", err)
	}
	if _, err := NormalizeRepo("repo/extra"); !errors.Is(err, ErrInvalidRepo) {
		t.Fatalf("repo path accepted: %v", err)
	}
	if _, err := NormalizeUser("@"); !errors.Is(err, ErrInvalidUser) {
		t.Fatalf("empty user accepted: %v", err)
	}
	if got, err := NormalizeUser("https://github.com/yilong-musk/"); err != nil || got != "yilong-musk" {
		t.Fatalf("profile URL = %q, %v", got, err)
	}
	if _, err := NormalizeRef("release/../main"); !errors.Is(err, ErrInvalidRef) {
		t.Fatalf("ref traversal accepted: %v", err)
	}
	if got, err := NormalizeRef("refs/heads/release/v0.4"); err != nil || got != "release/v0.4" {
		t.Fatalf("normalized ref = %q, %v", got, err)
	}
}

func TestLimitClamp(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(activityFeed))
	})
	res, err := c.Activity(context.Background(), "yilong-musk", 999)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Entries) > ActivityLimit {
		t.Fatalf("entries = %d", len(res.Entries))
	}
}
