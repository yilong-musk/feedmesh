package douban

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

const subjectJSON = `{"id":"35593344","title":"奥本海默","year":"2023","genres":["剧情","传记","历史"],"countries":["美国","英国"],"durations":["180分钟"],"intro":"当我们为权力金钱焦虑、兴奋与愤怒时……","card_subtitle":"美国 英国 / 剧情 传记 历史 / 克里斯托弗·诺兰 / 基里安·墨菲","rating":{"count":855637,"max":10,"star_count":4.5,"value":8.8},"review_count":4874,"comment_count":266932,"pic":{"large":"https://img2.doubanio.com/p2876555451.jpg","normal":"https://img3.doubanio.com/s2876555451.jpg"}}`

const interestsJSON = `{"start":0,"count":20,"total":266932,"interests":[
{"id":"3820474636","comment":"看之前以为奥本海默是著名的科学家，看完才意识到他其实是一位情绪稳定的项目经理！","create_time":"2023-08-05 10:14:44","ip_location":"美国","status":"done","vote_count":1085,"rating":{"count":1,"max":5,"star_count":5,"value":5},"user":{"id":"45446265","name":"绿豆"}},
{"id":"3820474637","comment":"诺兰的音响确实震耳。","create_time":"2023-08-06 09:00:00","ip_location":"上海","status":"done","rating":{"value":4},"user":{"id":"1","name":"影迷"}}
]}`

const reviewsJSON = `{"start":0,"count":20,"total":4874,"reviews":[
{"id":"15344422","title":"全方位解读《奥本海默》","abstract":"YO，请大家务必要看到最后。","comments_count":645,"useful_count":1200,"create_time":"2023-07-30 22:37:41","rating":{"value":5},"url":"https://movie.douban.com/review/15344422/","photos":[{"image":{"large":{"url":"https://img.doubanio.com/a.jpg"}}}],"user":{"id":"1000","name":"陀螺"}}
]}`

const searchJSON = `{"subjects":{"total":175,"items":[
{"target":{"id":"35593344","title":"奥本海默","year":"2023","cover_url":"https://qnmob3-sign.doubanio.com/p2876555451.jpg","rating":{"count":855638,"value":8.8},"card_subtitle":"美国 英国 / 剧情 传记 历史"},"target_type":"movie"},
{"target":{"id":"4254757","title":"奥本海默传","year":"2009","rating":{"count":2095,"value":8.2}},"target_type":"book"}
]}}`

func newTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return New(Config{BaseURL: srv.URL, Timeout: 2 * time.Second})
}

func TestSubjectParses(t *testing.T) {
	var referer string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		referer = r.Header.Get("Referer")
		if r.URL.Path != "/rexxar/api/v2/movie/35593344" {
			t.Errorf("path = %q", r.URL.Path)
		}
		_, _ = w.Write([]byte(subjectJSON))
	})
	s, err := c.Subject(context.Background(), KindMovie, "35593344")
	if err != nil {
		t.Fatalf("Subject: %v", err)
	}
	if referer != DefaultReferer {
		t.Fatalf("referer = %q", referer)
	}
	if s.Title != "奥本海默" || s.Year != "2023" || s.Rating != 8.8 || s.Votes != 855637 {
		t.Fatalf("subject = %+v", s)
	}
	if s.ReviewCount != 4874 || s.CommentCount != 266932 {
		t.Fatalf("counts = %d / %d", s.ReviewCount, s.CommentCount)
	}
	if len(s.Genres) != 3 || s.Countries[0] != "美国" || s.Cover == "" {
		t.Fatalf("meta = %+v", s)
	}
}

func TestCommentsShort(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rexxar/api/v2/movie/35593344/interests" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if r.URL.Query().Get("type") != "collect" {
			t.Errorf("type = %q", r.URL.Query().Get("type"))
		}
		_, _ = w.Write([]byte(interestsJSON))
	})
	items, total, err := c.Comments(context.Background(), KindMovie, "35593344", ReviewsShort, 0, 20)
	if err != nil {
		t.Fatalf("Comments: %v", err)
	}
	if total != 266932 || len(items) != 2 {
		t.Fatalf("total/items = %d/%d", total, len(items))
	}
	first := items[0]
	if first.Author != "绿豆" || first.Rating != 5 || first.Status != "done" {
		t.Fatalf("first = %+v", first)
	}
	if first.IPLocation != "美国" || first.UsefulCount != 1085 {
		t.Fatalf("first = %+v", first)
	}
	if got := first.CreatedAt.UTC().Format(time.RFC3339); got != "2023-08-05T02:14:44Z" {
		t.Fatalf("created = %q", got)
	}
}

func TestCommentsLong(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rexxar/api/v2/movie/35593344/reviews" {
			t.Errorf("path = %q", r.URL.Path)
		}
		_, _ = w.Write([]byte(reviewsJSON))
	})
	items, total, err := c.Comments(context.Background(), KindMovie, "35593344", ReviewsLong, 0, 20)
	if err != nil {
		t.Fatalf("Comments: %v", err)
	}
	if total != 4874 || len(items) != 1 {
		t.Fatalf("total/items = %d/%d", total, len(items))
	}
	it := items[0]
	if it.Title != "全方位解读《奥本海默》" || it.Author != "陀螺" || it.CommentsCount != 645 {
		t.Fatalf("item = %+v", it)
	}
	if it.URL == "" || len(it.Photos) != 1 {
		t.Fatalf("item = %+v", it)
	}
}

func TestSearchFiltersKind(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rexxar/api/v2/search/subjects" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if r.URL.Query().Get("type") != "movie" {
			t.Errorf("type = %q", r.URL.Query().Get("type"))
		}
		_, _ = w.Write([]byte(searchJSON))
	})
	items, err := c.Search(context.Background(), "奥本海默", KindMovie)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(items) != 1 || items[0].ID != "35593344" || items[0].Rating != 8.8 {
		t.Fatalf("items = %+v", items)
	}
}

func TestErrors(t *testing.T) {
	cases := []struct {
		status int
		want   error
	}{
		{http.StatusBadRequest, ErrBadRequest},
		{http.StatusNotFound, ErrNotFound},
		{http.StatusForbidden, ErrBlocked},
		{http.StatusTooManyRequests, ErrRateLimited},
		{http.StatusBadGateway, ErrUpstream},
	}
	for _, tc := range cases {
		c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
		})
		_, err := c.Subject(context.Background(), KindMovie, "1")
		if !errors.Is(err, tc.want) {
			t.Errorf("status %d: err = %v, want %v", tc.status, err, tc.want)
		}
	}
}

// TestTimeoutWrapsDeadline makes sure the client timeout stays reachable
// through errors.Is: the feed layer classifies TIMEOUT from that chain.
func TestTimeoutWrapsDeadline(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(50 * time.Millisecond)
		_, _ = w.Write([]byte(subjectJSON))
	}))
	t.Cleanup(srv.Close)
	c := New(Config{BaseURL: srv.URL, Timeout: 10 * time.Millisecond})
	_, err := c.Subject(context.Background(), KindMovie, "35593344")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded in the chain", err)
	}
	if !errors.Is(err, ErrUpstream) {
		t.Fatalf("err = %v, want ErrUpstream in the chain", err)
	}
}

func TestNormalize(t *testing.T) {
	for _, raw := range []string{"movie", "BOOK", " music "} {
		if _, err := NormalizeKind(raw); err != nil {
			t.Errorf("kind %q rejected", raw)
		}
	}
	if _, err := NormalizeKind("tv"); !errors.Is(err, ErrInvalidKind) {
		t.Error("kind tv accepted")
	}
	for _, bad := range []string{"", "a1", "../1", "1234567890123"} {
		if _, err := NormalizeID(bad); !errors.Is(err, ErrInvalidID) {
			t.Errorf("id %q accepted", bad)
		}
	}
	for _, raw := range []string{"", "comment", "review", "reviews"} {
		if _, err := NormalizeReviews(raw); err != nil {
			t.Errorf("reviews %q rejected", raw)
		}
	}
}
