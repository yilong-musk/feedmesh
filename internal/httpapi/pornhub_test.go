package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yilong-musk/feedmesh/internal/pornhub"
)

type fakePornhub struct{}

func (fakePornhub) Model(context.Context, string, int) (*pornhub.Result, error) {
	when := time.Unix(1795500007, 0).UTC()
	return &pornhub.Result{
		Slug: "demo", Model: "Demo Model", FetchedAt: when,
		Videos: []pornhub.Video{{
			ID:        "6aaa61a028700",
			Title:     "First Video",
			Author:    "Demo Model",
			URL:       "https://www.pornhub.com/view_video.php?viewkey=6aaa61a028700",
			Thumbnail: "https://pix.example/a.jpg",
			Duration:  31*time.Minute + 20*time.Second,
			Views:     232000,
		}},
	}, nil
}

func TestPornhubRoutes(t *testing.T) {
	h := newTestServer(t)
	for _, path := range []string{"/rss/pornhub/demo", "/rss/pornhub/demo.xml"} {
		rec := get(t, h, path)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d body=%s", path, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Cache-Control"); got != "public, max-age=1800" {
			t.Fatalf("%s cache-control = %q", path, got)
		}
		body := rec.Body.String()
		for _, want := range []string{"Demo Model on Pornhub", "https://www.pornhub.com/view_video.php?viewkey=6aaa61a028700", "https://pix.example/a.jpg", "31:20"} {
			if !strings.Contains(body, want) {
				t.Fatalf("%s missing %s\n%s", path, want, body)
			}
		}
	}
	rec := get(t, h, "/api/v1/pornhub?model=demo")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"provider":"pornhub"`) || !strings.Contains(rec.Body.String(), `"model":"Demo Model"`) {
		t.Fatalf("json = %d %s", rec.Code, rec.Body.String())
	}
	rec = get(t, h, "/api/v1/pornhub?model=bad%20slug")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad model = %d %s", rec.Code, rec.Body.String())
	}
}
