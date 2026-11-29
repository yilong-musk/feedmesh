package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yilong-musk/feedmesh/internal/threads"
)

type fakeThreads struct{}

func (fakeThreads) Profile(context.Context, string, int) (*threads.Result, error) {
	when := time.Unix(1795500007, 0).UTC()
	return &threads.Result{
		Username: "zuck", FullName: "Mark Zuckerberg", Biography: "Notes",
		Link: "https://www.threads.com/@zuck", FetchedAt: when,
		Posts: []threads.Post{{
			ID: "ABC123", Author: "Mark Zuckerberg", Username: "zuck",
			Text: "Hello archive", URL: "https://www.threads.com/@zuck/post/ABC123",
			Images: []string{"https://cdn.example/a.jpg"}, Published: when, Likes: 9,
		}},
	}, nil
}

func TestThreadsRoutes(t *testing.T) {
	h := newTestServer(t)
	for _, path := range []string{"/rss/threads/zuck", "/rss/threads/zuck.xml"} {
		rec := get(t, h, path)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d body=%s", path, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Cache-Control"); got != "public, max-age=600" {
			t.Fatalf("%s cache-control = %q", path, got)
		}
		body := rec.Body.String()
		for _, want := range []string{"Mark Zuckerberg on Threads", "https://www.threads.com/@zuck/post/ABC123", "https://cdn.example/a.jpg"} {
			if !strings.Contains(body, want) {
				t.Fatalf("%s missing %s\n%s", path, want, body)
			}
		}
	}
	rec := get(t, h, "/api/v1/threads?user=@zuck")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"provider":"threads"`) || !strings.Contains(rec.Body.String(), `"likes":9`) {
		t.Fatalf("json = %d %s", rec.Code, rec.Body.String())
	}
	rec = get(t, h, "/api/v1/threads?user=bad%20handle")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad user = %d %s", rec.Code, rec.Body.String())
	}
}
