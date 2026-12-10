package imdb

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

const suggestionJSON = `{"d":[
{"i":{"height":3454,"imageUrl":"https://m.media-amazon.com/images/poster.jpg","width":2331},"id":"tt15398776","l":"Oppenheimer","q":"feature","qid":"movie","rank":316,"s":"Cillian Murphy, Emily Blunt","tl":"2023","y":2023},
{"i":{"height":1000,"imageUrl":"https://m.media-amazon.com/images/other.jpg","width":700},"id":"tt1234567","l":"Oppenheimer: The Real Story","q":"feature","qid":"movie","rank":9001,"s":"Documentary","tl":"2023","y":2023}
],"q":"oppenheimer","v":1}`

func gzipTSV(t *testing.T, lines string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write([]byte(lines)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func newTestClient(t *testing.T, sugg, ratings http.HandlerFunc) *Client {
	t.Helper()
	sugSrv := httptest.NewServer(sugg)
	t.Cleanup(sugSrv.Close)
	ratingsSrv := httptest.NewServer(ratings)
	t.Cleanup(ratingsSrv.Close)
	return New(Config{
		SuggestionURL: sugSrv.URL,
		RatingsURL:    ratingsSrv.URL + "/title.ratings.tsv.gz",
		Dir:           t.TempDir(),
		Timeout:       2 * time.Second,
	})
}

func TestSuggestParses(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/oppenheimer.json" {
			t.Errorf("path = %q", r.URL.Path)
		}
		_, _ = w.Write([]byte(suggestionJSON))
	}, func(w http.ResponseWriter, r *http.Request) {
		t.Error("dataset must not be read for a suggestion")
	})

	items, err := c.Suggest(context.Background(), "oppenheimer")
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("items = %d", len(items))
	}
	first := items[0]
	if first.Tconst != "tt15398776" || first.Title != "Oppenheimer" || first.Year != 2023 {
		t.Fatalf("first = %+v", first)
	}
	if first.Kind != "movie" || first.Stars != "Cillian Murphy, Emily Blunt" {
		t.Fatalf("first = %+v", first)
	}
	if first.ImageURL != "https://m.media-amazon.com/images/poster.jpg" {
		t.Fatalf("image = %q", first.ImageURL)
	}
}

func TestSuggestErrors(t *testing.T) {
	cases := []struct {
		status int
		body   string
		want   error
	}{
		{http.StatusNotFound, "nope", ErrNotFound},
		{http.StatusForbidden, "blocked", ErrBlocked},
		{http.StatusTooManyRequests, "slow", ErrRateLimited},
		{http.StatusBadGateway, "bad", ErrUpstream},
		{http.StatusOK, "not json", ErrBadResponse},
	}
	for _, tc := range cases {
		c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(tc.body))
		}, func(w http.ResponseWriter, r *http.Request) {})
		_, err := c.Suggest(context.Background(), "x")
		if !errors.Is(err, tc.want) {
			t.Errorf("status %d: err = %v, want %v", tc.status, err, tc.want)
		}
	}
}

func TestRatingScansDataset(t *testing.T) {
	data := gzipTSV(t, "tconst\taverageRating\tnumVotes\n"+
		"tt0000001\t5.7\t2245\n"+
		"tt15398776\t8.2\t1117475\n"+
		"tt9999999\t7.0\t10\n")
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {}, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/title.ratings.tsv.gz" {
			t.Errorf("dataset path = %q", r.URL.Path)
		}
		_, _ = w.Write(data)
	})

	rating, err := c.Rating(context.Background(), "tt15398776")
	if err != nil {
		t.Fatalf("Rating: %v", err)
	}
	if rating.Average != 8.2 || rating.Votes != 1117475 {
		t.Fatalf("rating = %+v", rating)
	}
	if _, err := c.Rating(context.Background(), "tt0000002"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
}

func TestRatingReusesDataset(t *testing.T) {
	data := gzipTSV(t, "tconst\taverageRating\tnumVotes\ntt15398776\t8.2\t1117475\n")
	var hits int32
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {}, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		_, _ = w.Write(data)
	})
	for i := 0; i < 3; i++ {
		if _, err := c.Rating(context.Background(), "tt15398776"); err != nil {
			t.Fatalf("Rating: %v", err)
		}
	}
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("dataset downloads = %d, want 1", got)
	}
}

func TestNormalizeTconst(t *testing.T) {
	for _, raw := range []string{"tt15398776", "TT15398776", " tt0000001 "} {
		if _, err := NormalizeTconst(raw); err != nil {
			t.Errorf("%q rejected: %v", raw, err)
		}
	}
	for _, raw := range []string{"", "15398776", "tt", "ttabc123", "tt123", "nm0000001"} {
		if _, err := NormalizeTconst(raw); !errors.Is(err, ErrInvalidTconst) {
			t.Errorf("%q accepted", raw)
		}
	}
}
