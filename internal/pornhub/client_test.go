package pornhub

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const pageOne = `<!DOCTYPE html><html><body>
<h1 itemprop="name"> Demo Model </h1>
<ul>
<li class="pcVideoListItem js-pop" data-video-id="491270245" data-video-vkey="6aaa61a028700" data-video-segment="1">
  <div class="wrap">
    <a href="/view_video.php?viewkey=6aaa61a028700" title="First Video" class="linkVideoThumb">
      <img src="https://pix.example/a.jpg" data-image="https://pix.example/a.jpg?hash=x&amp;validto=1" />
      <div class="marker-overlays"><var class="duration">31:20</var></div>
    </a>
    <div class="thumbnail-info"><span class="views"><var>232K</var> views</span></div>
    <a rel="" href="/model/demo" title="Demo Model" class="gtm-event">Demo Model</a>
  </div>
</li>
<li class="pcVideoListItem" data-video-id="491270246" data-video-vkey="6afdb0e5b2b43">
  <div class="wrap">
    <a href="/view_video.php?viewkey=6afdb0e5b2b43" title="Second &amp; Video" class="linkVideoThumb">
      <img data-image="https://pix.example/b.jpg" />
      <var class="duration">1:02:03</var>
    </a>
    <span class="views"><var>1.2M</var> views</span>
  </div>
</li>
</ul></body></html>`

const pageTwo = `<html><body><ul>
<li class="pcVideoListItem" data-video-vkey="6afdb0e5b2b43">
  <a href="/view_video.php?viewkey=6afdb0e5b2b43" title="Second &amp; Video"></a>
  <var class="duration">1:02:03</var>
</li>
<li class="pcVideoListItem" data-video-vkey="6b01923e29f95">
  <a href="/view_video.php?viewkey=6b01923e29f95" title="Third Video"></a>
  <var class="duration">0:45</var>
  <span class="views"><var>1,234</var> views</span>
</li>
</ul></body></html>`

func TestParseModel(t *testing.T) {
	cases := map[string]string{
		"riley-reid":  "riley-reid",
		"@Riley-Reid": "riley-reid",
		"https://www.pornhub.com/model/riley-reid/videos":   "riley-reid",
		"https://www.pornhub.com/pornstar/riley-reid?p=2":   "riley-reid",
		"www.pornhub.com/pornstar/riley-reid":               "riley-reid",
		"  https://pornhub.com/model/riley-reid/videos?p=2": "riley-reid",
	}
	for in, want := range cases {
		got, err := ParseModel(in)
		if err != nil || got != want {
			t.Fatalf("%q -> %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "bad slug", "../etc/passwd", strings.Repeat("a", 65)} {
		if _, err := ParseModel(bad); !errors.Is(err, ErrInvalidModel) {
			t.Fatalf("%q should be invalid, got %v", bad, err)
		}
	}
}

func TestModelParsesCardsAndPages(t *testing.T) {
	var calls int
	mux := http.NewServeMux()
	mux.HandleFunc("/model/demo/videos", func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Query().Get("page") == "2" {
			fmt.Fprint(w, pageTwo)
			return
		}
		fmt.Fprint(w, pageOne)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL, Timeout: 2 * time.Second})

	// limit 2 fits one page: the client must not request page 2.
	res, err := c.Model(context.Background(), "demo", 2)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
	if res.Model != "Demo Model" || res.Slug != "demo" {
		t.Fatalf("model = %q slug = %q", res.Model, res.Slug)
	}
	if len(res.Videos) != 2 {
		t.Fatalf("videos = %d", len(res.Videos))
	}
	first := res.Videos[0]
	if first.ID != "6aaa61a028700" || first.Title != "First Video" {
		t.Fatalf("first = %+v", first)
	}
	if first.Duration != 31*time.Minute+20*time.Second || first.Views != 232000 {
		t.Fatalf("duration/views = %v/%d", first.Duration, first.Views)
	}
	if first.Thumbnail != "https://pix.example/a.jpg?hash=x&validto=1" {
		t.Fatalf("thumbnail = %q", first.Thumbnail)
	}
	if first.Author != "Demo Model" {
		t.Fatalf("author = %q", first.Author)
	}
	second := res.Videos[1]
	if second.Title != "Second & Video" || second.Duration != time.Hour+2*time.Minute+3*time.Second || second.Views != 1200000 {
		t.Fatalf("second = %+v", second)
	}

	// A wider limit reads page 2 and keeps the duplicate out.
	res, err = c.Model(context.Background(), "demo", 40)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Videos) != 3 {
		t.Fatalf("videos = %d, want 3 (duplicate dropped)", len(res.Videos))
	}
	if res.Videos[2].ID != "6b01923e29f95" || res.Videos[2].Views != 1234 {
		t.Fatalf("third = %+v", res.Videos[2])
	}
}

func TestModelErrors(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/model/missing/videos", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	mux.HandleFunc("/model/empty/videos", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<html><body><p>This model has no videos yet.</p></body></html>`)
	})
	mux.HandleFunc("/model/blocked/videos", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})
	// An unknown slug redirects to the trending page, which still renders
	// video cards; that must not become a feed for the requested name.
	mux.HandleFunc("/model/ghost/videos", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/pornstars", http.StatusFound)
	})
	mux.HandleFunc("/pornstars", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, pageOne)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL, Timeout: 2 * time.Second})

	if _, err := c.Model(context.Background(), "missing", 5); !errors.Is(err, ErrModelNotFound) {
		t.Fatalf("missing -> %v", err)
	}
	if _, err := c.Model(context.Background(), "blocked", 5); !errors.Is(err, ErrBlocked) {
		t.Fatalf("blocked -> %v", err)
	}
	if _, err := c.Model(context.Background(), "ghost", 5); !errors.Is(err, ErrModelNotFound) {
		t.Fatalf("redirected slug -> %v", err)
	}
	res, err := c.Model(context.Background(), "empty", 5)
	if err != nil || len(res.Videos) != 0 {
		t.Fatalf("empty -> %+v, %v", res, err)
	}
	if _, err := c.Model(context.Background(), "bad slug", 5); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("bad slug -> %v", err)
	}
}

func TestParseHelpers(t *testing.T) {
	if got := parseDuration("1:02:03"); got != time.Hour+2*time.Minute+3*time.Second {
		t.Fatalf("duration = %v", got)
	}
	if got := parseDuration("nope"); got != 0 {
		t.Fatalf("bad duration = %v", got)
	}
	for in, want := range map[string]int64{"232K": 232000, "1.2M": 1200000, "1,234": 1234, "9": 9, "2.5B": 2500000000} {
		if got := parseViews(in); got != want {
			t.Fatalf("views %q -> %d, want %d", in, got, want)
		}
	}
}
