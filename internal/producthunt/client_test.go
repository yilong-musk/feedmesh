package producthunt

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAtom(t *testing.T) {
	const atom = `<feed xmlns="http://www.w3.org/2005/Atom"><id>tag:www.producthunt.com,2005:/feed?category=open-source</id><entry><id>tag:www.producthunt.com,2005:Post/123</id><title>Thing</title><link rel="alternate" href="https://www.producthunt.com/products/thing"/><published>2026-12-15T19:22:52-08:00</published><content type="html">&lt;p&gt; A &amp;amp; B &lt;/p&gt;&lt;p&gt;Discussion &lt;a href="https://www.producthunt.com/r/p/123?app_id=567"&gt;Link&lt;/a&gt;&lt;/p&gt;</content><author><name>Bob</name></author></entry></feed>`
	posts, err := parseAtom([]byte(atom), "open-source")
	if err != nil || len(posts) != 1 || posts[0].ID != "123" || posts[0].Tagline != "A & B" || posts[0].Author != "Bob" || posts[0].Website != "https://www.producthunt.com/r/p/123?app_id=567" {
		t.Fatal(posts, err)
	}
	q, err := Resolve("new", "", time.Now())
	if err != nil || q.Path != "/feed?category=" {
		t.Fatal(q, err)
	}
	if _, err := parseAtom([]byte(strings.Replace(atom, "open-source", "", 1)), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := parseAtom([]byte(atom), ""); err == nil {
		t.Fatal("accepted a category as the global feed")
	}
	for _, bad := range []string{strings.Replace(atom, "open-source", "other", 1), strings.Replace(atom, "https://www.producthunt.com/products/thing", "javascript:foo", 1), `<html/>`} {
		if _, e := parseAtom([]byte(bad), "open-source"); e == nil {
			t.Fatal("accepted wrong feed")
		}
	}
}

func TestPeriods(t *testing.T) {
	for _, tc := range []struct{ when, kind, period string }{
		{"2026-03-09T07:10:00Z", "yesterday", "2026-03-08"}, {"2026-11-01T06:59:59Z", "yesterday", "2026-10-30"}, {"2027-01-04T09:00:00Z", "weekly", "2026/53"}, {"2026-03-31T12:00:00Z", "monthly", "2026/2"}, {"2026-01-01T08:00:00Z", "yearly", "2025"}} {
		now, _ := time.Parse(time.RFC3339, tc.when)
		q, err := Resolve(tc.kind, "", now)
		if err != nil || q.Period != tc.period {
			t.Fatal(q, err)
		}
	}
}

func TestBoardIsolation(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/leaderboard/weekly/2026/50.md":
			w.WriteHeader(http.StatusForbidden)
		case "/leaderboard/monthly/2026/11.md":
			fmt.Fprint(w, `# Product Hunt
- Canonical URL: https://www.producthunt.com/leaderboard/monthly/2026/11
## Top launches
1. Example - Tagline Description: Short Score: 300 Comments: 10 Product Hunt page: https://www.producthunt.com/products/example
`)
		default:
			t.Errorf("unexpected request: %s", r.URL)
		}
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL, HistoryURL: srv.URL})
	week, _ := Resolve("weekly", "", now)
	month, _ := Resolve("monthly", "", now)
	if _, err := c.Posts(context.Background(), week); err == nil {
		t.Fatal("accepted blocked week")
	}
	if p, err := c.Posts(context.Background(), month); err != nil || len(p) != 1 || p[0].Votes != nil || *p[0].Score != 300 {
		t.Fatal(p, err)
	}
}
