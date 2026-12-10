package metacritic

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

const productJSON = `{"data":{"item":{"id":2000556373,"type":"movie","typeId":2,"title":"Oppenheimer","slug":"oppenheimer","premiereYear":2023,"releaseDate":"2023-07-21","rating":"R","description":"The story of J. Robert Oppenheimer.","genres":[{"id":1,"name":"Biography"},{"id":2,"name":"Drama"}],"criticScoreSummary":{"max":100,"score":90,"reviewCount":69,"positiveCount":60,"neutralCount":7,"negativeCount":2,"sentiment":"Universal acclaim"}}}}`

const criticJSON = `{"data":{"totalResults":69,"items":[
{"quote":"It's powerful, a technically dazzling achievement.","score":100,"url":"https://example.com/review","date":"2023-07-19","author":"Bill Goodykoontz","authorSlug":"bill-goodykoontz","publicationName":"Arizona Republic","publicationSlug":"arizona-republic","spoiler":false},
{"quote":"A triumph.","score":90,"url":"https://example.com/two","date":"2023-07-20","author":"Jane Doe","publicationName":"The Paper","spoiler":true}
]}}`

const userJSON = `{"data":{"totalResults":586,"items":[
{"id":"7517d6eb","quote":"Decent character study.","score":8,"date":"2023-07-21","author":"Kulkuri","spoiler":false,"thumbsUp":4,"thumbsDown":1},
{"id":"aa11bb22","quote":"Spoiler-heavy thoughts.","score":3,"date":"2023-07-22","author":"Critic42","spoiler":true}
]}}`

const statsJSON = `{"data":{"item":{"id":"1400627895","max":10,"score":8.6,"reviewCount":586,"positiveCount":500,"neutralCount":50,"negativeCount":36,"sentiment":"Generally favorable"}}}`

func newTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return New(Config{BaseURL: srv.URL, Timeout: 2 * time.Second})
}

func TestFeedParsesProductAndCritics(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/movies/metacritic/oppenheimer/web":
			_, _ = w.Write([]byte(productJSON))
		case r.URL.Path == "/reviews/metacritic/critic/movies/oppenheimer/web":
			if r.URL.Query().Get("componentName") != "critic-reviews" {
				t.Errorf("componentName = %q", r.URL.Query().Get("componentName"))
			}
			_, _ = w.Write([]byte(criticJSON))
		case r.URL.Path == "/reviews/metacritic/user/movies/oppenheimer/stats/web":
			_, _ = w.Write([]byte(statsJSON))
		default:
			http.NotFound(w, r)
		}
	})

	res, err := c.Feed(context.Background(), KindMovie, "Oppenheimer", ReviewsCritic)
	if err != nil {
		t.Fatalf("Feed: %v", err)
	}
	if res.Product.Title != "Oppenheimer" || res.Product.Slug != "oppenheimer" {
		t.Fatalf("product = %+v", res.Product)
	}
	if res.Product.Metascore != 90 || res.Product.CriticReviews != 69 {
		t.Fatalf("score = %v / %d", res.Product.Metascore, res.Product.CriticReviews)
	}
	if res.Product.Sentiment != "Universal acclaim" || len(res.Product.Genres) != 2 {
		t.Fatalf("meta = %+v", res.Product)
	}
	if res.Product.UserScore != 8.6 || res.Product.UserReviews != 586 {
		t.Fatalf("user stats = %v / %d", res.Product.UserScore, res.Product.UserReviews)
	}
	if len(res.Reviews) != 2 {
		t.Fatalf("reviews = %d", len(res.Reviews))
	}
	r0 := res.Reviews[0]
	if r0.Score != 100 || r0.Author != "Bill Goodykoontz" || r0.Publication != "Arizona Republic" {
		t.Fatalf("review = %+v", r0)
	}
	if got := r0.Date.Format("2006-01-02"); got != "2023-07-19" {
		t.Fatalf("date = %q", got)
	}
	if !res.Reviews[1].Spoiler {
		t.Fatal("spoiler flag dropped")
	}
	if res.Kind != ReviewsCritic {
		t.Fatalf("kind = %q", res.Kind)
	}
}

func TestFeedUserReviews(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/games/metacritic/elden-ring/web":
			_, _ = w.Write([]byte(`{"data":{"item":{"title":"Elden Ring","slug":"elden-ring","type":"game-title","criticScoreSummary":{"score":96,"reviewCount":93}}}}`))
		case r.URL.Path == "/reviews/metacritic/user/games/elden-ring/web":
			_, _ = w.Write([]byte(userJSON))
		case r.URL.Path == "/reviews/metacritic/user/games/elden-ring/stats/web":
			_, _ = w.Write([]byte(`{"data":{"item":{"max":10,"score":8.5,"reviewCount":27077}}}`))
		default:
			http.NotFound(w, r)
		}
	})

	res, err := c.Feed(context.Background(), KindGame, "elden-ring", ReviewsUser)
	if err != nil {
		t.Fatalf("Feed: %v", err)
	}
	if len(res.Reviews) != 2 {
		t.Fatalf("reviews = %d", len(res.Reviews))
	}
	if res.Reviews[0].Author != "Kulkuri" || res.Reviews[0].Score != 8 || res.Reviews[0].ThumbsUp != 4 {
		t.Fatalf("review = %+v", res.Reviews[0])
	}
	if !res.Reviews[1].Spoiler {
		t.Fatal("spoiler flag dropped")
	}
	if res.Product.UserScore != 8.5 || res.Product.UserReviews != 27077 {
		t.Fatalf("stats = %+v", res.Product)
	}
}

func TestFeedErrors(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/movies/metacritic/missing/web":
			http.NotFound(w, r)
		case "/movies/metacritic/badshape/web":
			_, _ = w.Write([]byte(`{"data":{"item":{"slug":"badshape"}}}`))
		case "/movies/metacritic/broken/web":
			_, _ = w.Write([]byte(`not json`))
		default:
			_, _ = w.Write([]byte(`{"data":{"item":{"title":"X"}}}`))
		}
	})

	if _, err := c.Feed(context.Background(), KindMovie, "missing", ReviewsCritic); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if _, err := c.Feed(context.Background(), KindMovie, "badshape", ReviewsCritic); !errors.Is(err, ErrBadResponse) {
		t.Fatalf("badshape: %v", err)
	}
	if _, err := c.Feed(context.Background(), KindMovie, "broken", ReviewsCritic); !errors.Is(err, ErrBadResponse) {
		t.Fatalf("broken: %v", err)
	}
}

func TestNormalize(t *testing.T) {
	for _, raw := range []string{"movie", "Game", " SHOW "} {
		if _, err := NormalizeKind(raw); err != nil {
			t.Errorf("kind %q rejected: %v", raw, err)
		}
	}
	for _, raw := range []string{"", "film", "tv"} {
		if _, err := NormalizeKind(raw); !errors.Is(err, ErrInvalidKind) {
			t.Errorf("kind %q accepted", raw)
		}
	}
	for _, raw := range []string{"", "a b", "../x", string(make([]byte, 121))} {
		if _, err := NormalizeSlug(raw); !errors.Is(err, ErrInvalidSlug) {
			t.Errorf("slug %q accepted", raw)
		}
	}
	if got, err := NormalizeSlug("Dune-Part-Three"); err != nil || got != "dune-part-three" {
		t.Fatalf("capitalised slug = %q, %v", got, err)
	}
	for _, raw := range []string{"", "critic", "USER"} {
		if _, err := NormalizeReviews(raw); err != nil {
			t.Errorf("reviews %q rejected: %v", raw, err)
		}
	}
	if _, err := NormalizeReviews("both"); !errors.Is(err, ErrInvalidReviews) {
		t.Error("reviews both accepted")
	}
}
