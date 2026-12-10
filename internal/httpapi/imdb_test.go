package httpapi_test

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yilong-musk/feedmesh/internal/cache"
	"github.com/yilong-musk/feedmesh/internal/feed"
	"github.com/yilong-musk/feedmesh/internal/httpapi"
	"github.com/yilong-musk/feedmesh/internal/imdb"
	"github.com/yilong-musk/feedmesh/internal/logx"
)

const imdbSuggestion = `{"d":[
{"i":{"height":3454,"imageUrl":"https://m.media-amazon.com/images/poster.jpg","width":2331},"id":"tt15398776","l":"Oppenheimer","q":"feature","qid":"movie","rank":316,"s":"Cillian Murphy, Emily Blunt","tl":"2023","y":2023}
],"q":"oppenheimer","v":1}`

func imdbRatings(t *testing.T, rows string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write([]byte("tconst\taverageRating\tnumVotes\n" + rows)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type imdbUpstream struct {
	mu   sync.Mutex
	data []byte
}

func (u *imdbUpstream) set(data []byte) {
	u.mu.Lock()
	u.data = data
	u.mu.Unlock()
}

func newIMDbServer(t *testing.T) (http.Handler, *imdbUpstream) {
	t.Helper()
	up := &imdbUpstream{data: imdbRatings(t, "tt15398776\t8.2\t1117475\n")}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/oppenheimer.json"), strings.HasSuffix(r.URL.Path, "/tt15398776.json"):
			_, _ = w.Write([]byte(imdbSuggestion))
		case r.URL.Path == "/title.ratings.tsv.gz":
			up.mu.Lock()
			data := up.data
			up.mu.Unlock()
			_, _ = w.Write(data)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	c, err := cache.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := feed.NewService(feed.Clients{
		IMDb: imdb.New(imdb.Config{
			SuggestionURL: srv.URL,
			RatingsURL:    srv.URL + "/title.ratings.tsv.gz",
			Dir:           t.TempDir(),
			Timeout:       2 * time.Second,
			// Re-download on every check so a test can move the dataset.
			DatasetMaxAge: time.Millisecond,
		}),
	}, c, logx.Discard(), feed.DefaultTTLs())
	api := httpapi.New(httpapi.Config{
		Version: "test",
		Service: svc,
		Cache:   c,
		Log:     logx.Discard(),
	})
	return api.Handler(), up
}

func TestIMDbRatingChanges(t *testing.T) {
	h, up := newIMDbServer(t)

	rec := get(t, h, "/rss/imdb/tt15398776")
	if rec.Code != http.StatusOK {
		t.Fatalf("baseline status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=21600" {
		t.Fatalf("cache-control = %q", got)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Oppenheimer (2023) — IMDb 8.2/10") {
		t.Fatalf("baseline title missing: %s", body[:500])
	}
	if strings.Count(body, "<item>") != 1 {
		t.Fatalf("baseline items = %d", strings.Count(body, "<item>"))
	}
	if !strings.Contains(body, "1,117,475 votes") {
		t.Fatalf("vote count missing")
	}

	// Unchanged dataset: nothing new.
	rec = get(t, h, "/rss/imdb/tt15398776?refresh=1")
	if strings.Count(rec.Body.String(), "<item>") != 1 {
		t.Fatalf("unchanged items = %d", strings.Count(rec.Body.String(), "<item>"))
	}

	// The dataset moves: one event.
	up.set(imdbRatings(t, "tt15398776\t8.3\t1120000\n"))
	rec = get(t, h, "/rss/imdb/tt15398776?refresh=1")
	body = rec.Body.String()
	if strings.Count(body, "<item>") != 2 {
		t.Fatalf("changed items = %d", strings.Count(body, "<item>"))
	}
	if !strings.Contains(body, "IMDb 8.2 → 8.3") || !strings.Contains(body, "Votes 1,117,475 → 1,120,000") {
		t.Fatalf("change missing: %s", body[:700])
	}

	// Served from history afterwards.
	rec = get(t, h, "/rss/imdb/tt15398776")
	if strings.Count(rec.Body.String(), "<item>") != 2 {
		t.Fatalf("cached items = %d", strings.Count(rec.Body.String(), "<item>"))
	}
}

func TestIMDbSearch(t *testing.T) {
	h, _ := newIMDbServer(t)
	rec := get(t, h, "/rss/imdb/search/oppenheimer")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "Oppenheimer (2023) — IMDb 8.2/10") {
		t.Fatalf("search feed = %s", rec.Body.String()[:400])
	}
}

func TestIMDbJSON(t *testing.T) {
	h, _ := newIMDbServer(t)
	rec := get(t, h, "/api/v1/imdb?q=oppenheimer")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Provider string `json:"provider"`
		Meta     struct {
			Tconst string `json:"tconst"`
		} `json:"meta"`
		Items []struct {
			Title  string   `json:"title"`
			Images []string `json:"images"`
			Extra  struct {
				Tconst   string  `json:"tconst"`
				Rating   float64 `json:"rating"`
				Votes    int     `json:"votes"`
				Baseline bool    `json:"baseline"`
			} `json:"extra"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Provider != "imdb" || body.Meta.Tconst != "tt15398776" {
		t.Fatalf("body = %+v", body)
	}
	if len(body.Items) != 1 {
		t.Fatalf("items = %d", len(body.Items))
	}
	it := body.Items[0]
	if it.Extra.Rating != 8.2 || it.Extra.Votes != 1117475 || !it.Extra.Baseline {
		t.Fatalf("extra = %+v", it.Extra)
	}
	if len(it.Images) != 1 || !strings.Contains(it.Images[0], "poster.jpg") {
		t.Fatalf("images = %v", it.Images)
	}
}

func TestIMDbErrors(t *testing.T) {
	h, _ := newIMDbServer(t)
	rec := get(t, h, "/rss/imdb/not-an-id")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad id status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = get(t, h, "/rss/imdb/tt0000002")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing status = %d body=%s", rec.Code, rec.Body.String())
	}
}
