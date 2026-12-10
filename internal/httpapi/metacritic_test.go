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
	"github.com/yilong-musk/feedmesh/internal/httpapi"
	"github.com/yilong-musk/feedmesh/internal/logx"
	"github.com/yilong-musk/feedmesh/internal/metacritic"
)

const metacriticProduct = `{"data":{"item":{"title":"Oppenheimer","slug":"oppenheimer","type":"movie","releaseDate":"2023-07-21","rating":"R","genres":[{"name":"Biography"},{"name":"Drama"}],"criticScoreSummary":{"max":100,"score":90,"reviewCount":69,"positiveCount":60,"neutralCount":7,"negativeCount":2,"sentiment":"Universal acclaim"}}}}`

const metacriticCritics = `{"data":{"totalResults":69,"items":[
{"quote":"It's powerful, a technically dazzling achievement.","score":100,"url":"https://example.com/review","date":"2023-07-19","author":"Bill Goodykoontz","publicationName":"Arizona Republic","spoiler":false},
{"quote":"A triumph of craft.","score":90,"url":"https://example.com/two","date":"2023-07-20","author":"Jane Doe","publicationName":"The Paper","spoiler":true}
]}}`

const metacriticUsers = `{"data":{"totalResults":586,"items":[
{"id":"7517d6eb","quote":"Decent character study.","score":8,"date":"2023-07-21","author":"Kulkuri","spoiler":false,"thumbsUp":4,"thumbsDown":1},
{"id":"aa11bb22","quote":"Spoiler-heavy thoughts.","score":3,"date":"2023-07-22","author":"Critic42","spoiler":true}
]}}`

const metacriticStats = `{"data":{"item":{"max":10,"score":8.6,"reviewCount":586}}}`

func newMetacriticServer(t *testing.T) http.Handler {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/movies/metacritic/oppenheimer/web":
			_, _ = w.Write([]byte(metacriticProduct))
		case "/reviews/metacritic/critic/movies/oppenheimer/web":
			_, _ = w.Write([]byte(metacriticCritics))
		case "/reviews/metacritic/user/movies/oppenheimer/web":
			_, _ = w.Write([]byte(metacriticUsers))
		case "/reviews/metacritic/user/movies/oppenheimer/stats/web":
			_, _ = w.Write([]byte(metacriticStats))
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
		Metacritic: metacritic.New(metacritic.Config{BaseURL: upstream.URL, Timeout: 2 * time.Second}),
	}, c, logx.Discard(), feed.DefaultTTLs())
	api := httpapi.New(httpapi.Config{
		Version: "test",
		Service: svc,
		Cache:   c,
		Log:     logx.Discard(),
	})
	return api.Handler()
}

func TestMetacriticRSSRoutes(t *testing.T) {
	h := newMetacriticServer(t)
	cases := []struct {
		path string
		want []string
	}{
		{"/rss/metacritic/movie/oppenheimer", []string{
			"<title>Oppenheimer — Metacritic critic reviews</title>",
			"<title>Oppenheimer — 100/100 — Bill Goodykoontz (Arizona Republic)</title>",
			"<ttl>30</ttl>",
			"Metascore 90/100 (69 critic reviews)",
		}},
		{"/rss/metacritic/movie/oppenheimer.xml", []string{"Metacritic critic reviews"}},
		{"/rss/metacritic/movie/oppenheimer/user", []string{
			"<title>Oppenheimer — Metacritic user reviews</title>",
			"Oppenheimer — 8/10 — Kulkuri",
		}},
		{"/rss/metacritic/movie/oppenheimer?reviews=user", []string{"Metacritic user reviews"}},
	}
	for _, tc := range cases {
		rec := get(t, h, tc.path)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d body=%s", tc.path, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/rss+xml") {
			t.Fatalf("%s content-type = %q", tc.path, ct)
		}
		if got := rec.Header().Get("Cache-Control"); got != "public, max-age=1800" {
			t.Fatalf("%s cache-control = %q", tc.path, got)
		}
		for _, want := range tc.want {
			if !strings.Contains(rec.Body.String(), want) {
				t.Fatalf("%s missing %q", tc.path, want)
			}
		}
	}
}

func TestMetacriticJSON(t *testing.T) {
	h := newMetacriticServer(t)
	rec := get(t, h, "/api/v1/metacritic?type=movie&slug=oppenheimer&reviews=user")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Provider string `json:"provider"`
		Title    string `json:"title"`
		Meta     struct {
			Type    string `json:"type"`
			Slug    string `json:"slug"`
			Reviews string `json:"reviews"`
		} `json:"meta"`
		Items []struct {
			Title  string `json:"title"`
			Author string `json:"author"`
			Extra  struct {
				Type      string  `json:"type"`
				Reviews   string  `json:"reviews"`
				Score     float64 `json:"score"`
				ScoreMax  int     `json:"score_max"`
				Author    string  `json:"author"`
				Spoiler   bool    `json:"spoiler"`
				ThumbsUp  int     `json:"thumbs_up"`
				Metascore float64 `json:"metascore"`
				UserScore float64 `json:"user_score"`
			} `json:"extra"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Provider != "metacritic" || body.Title != "Oppenheimer — Metacritic user reviews" {
		t.Fatalf("body = %+v", body)
	}
	if body.Meta.Type != "movie" || body.Meta.Slug != "oppenheimer" || body.Meta.Reviews != "user" {
		t.Fatalf("meta = %+v", body.Meta)
	}
	if len(body.Items) != 2 {
		t.Fatalf("items = %d", len(body.Items))
	}
	it := body.Items[0]
	if it.Author != "Kulkuri" || it.Extra.Score != 8 || it.Extra.ScoreMax != 10 {
		t.Fatalf("item = %+v", it)
	}
	if it.Extra.Metascore != 90 || it.Extra.UserScore != 8.6 || it.Extra.ThumbsUp != 4 {
		t.Fatalf("extra = %+v", it.Extra)
	}
	if !body.Items[1].Extra.Spoiler {
		t.Fatal("spoiler flag dropped")
	}
}

func TestMetacriticErrors(t *testing.T) {
	h := newMetacriticServer(t)

	rec := get(t, h, "/rss/metacritic/movie/missing")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = get(t, h, "/rss/metacritic/film/oppenheimer")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad type status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = get(t, h, "/rss/metacritic/movie/oppenheimer/both")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad reviews status = %d body=%s", rec.Code, rec.Body.String())
	}
}
