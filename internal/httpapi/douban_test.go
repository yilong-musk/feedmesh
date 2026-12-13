package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yilong-musk/feedmesh/internal/cache"
	"github.com/yilong-musk/feedmesh/internal/douban"
	"github.com/yilong-musk/feedmesh/internal/feed"
	"github.com/yilong-musk/feedmesh/internal/httpapi"
	"github.com/yilong-musk/feedmesh/internal/logx"
)

const doubanSubject = `{"id":"35593344","title":"奥本海默","year":"2023","genres":["剧情","传记","历史"],"countries":["美国","英国"],"durations":["180分钟"],"intro":"当我们为权力金钱焦虑时……","rating":{"count":855637,"max":10,"star_count":4.5,"value":8.8},"review_count":4874,"comment_count":266932,"pic":{"large":"https://img2.doubanio.com/p2876555451.jpg"}}`

const doubanInterests = `{"start":0,"count":20,"total":266932,"interests":[
{"id":"3820474636","comment":"看之前以为奥本海默是著名的科学家，看完才意识到他其实是一位情绪稳定的项目经理！","create_time":"2023-08-05 10:14:44","ip_location":"美国","status":"done","vote_count":1085,"rating":{"value":5},"user":{"id":"45446265","name":"绿豆"}},
{"id":"3820474637","comment":"诺兰的音响确实震耳。","create_time":"2023-08-06 09:00:00","ip_location":"上海","status":"done","rating":{"value":4},"user":{"id":"1","name":"影迷"}}
]}`

const doubanReviews = `{"start":0,"count":20,"total":4874,"reviews":[
{"id":"15344422","title":"全方位解读《奥本海默》","abstract":"YO，请大家务必要看到最后。","comments_count":645,"useful_count":1200,"create_time":"2023-07-30 22:37:41","rating":{"value":5},"url":"https://movie.douban.com/review/15344422/","photos":[{"image":{"large":{"url":"https://img.doubanio.com/a.jpg"}}}],"user":{"id":"1000","name":"陀螺"}}
]}`

const doubanSearch = `{"subjects":{"total":175,"items":[
{"target":{"id":"35593344","title":"奥本海默","year":"2023","cover_url":"https://qnmob3-sign.doubanio.com/p2876555451.jpg","rating":{"count":855638,"value":8.8},"card_subtitle":"美国 英国 / 剧情 传记 历史"},"target_type":"movie"}
]}}`

// doubanProbe records the upstream paths one test made and can make the
// comment or subject endpoint slow/fail on purpose.
type doubanProbe struct {
	mu           sync.Mutex
	calls        []string
	failComments bool
	delaySubject time.Duration
}

func (p *doubanProbe) record(r *http.Request) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.calls = append(p.calls, r.URL.RequestURI())
	p.mu.Unlock()
}

func (p *doubanProbe) snapshot() []string {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]string, len(p.calls))
	copy(out, p.calls)
	return out
}

func newDoubanServer(t *testing.T) http.Handler {
	return newDoubanServerWith(t, 2*time.Second, nil)
}

func newDoubanServerWith(t *testing.T, timeout time.Duration, probe *doubanProbe) http.Handler {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if probe != nil {
			probe.record(r)
			if probe.delaySubject > 0 && r.URL.Path == "/rexxar/api/v2/movie/35593344" {
				time.Sleep(probe.delaySubject)
			}
			if probe.failComments && strings.HasSuffix(r.URL.Path, "/interests") {
				http.Error(w, "upstream down", http.StatusInternalServerError)
				return
			}
		}
		switch {
		case r.URL.Path == "/rexxar/api/v2/movie/35593344":
			_, _ = w.Write([]byte(doubanSubject))
		case r.URL.Path == "/rexxar/api/v2/movie/35593344/interests":
			_, _ = w.Write([]byte(doubanInterests))
		case r.URL.Path == "/rexxar/api/v2/movie/35593344/reviews":
			_, _ = w.Write([]byte(doubanReviews))
		case r.URL.Path == "/rexxar/api/v2/search/subjects":
			_, _ = w.Write([]byte(doubanSearch))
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
		Douban: douban.New(douban.Config{BaseURL: upstream.URL, Timeout: timeout}),
	}, c, logx.Discard(), feed.DefaultTTLs())
	api := httpapi.New(httpapi.Config{
		Version: "test",
		Service: svc,
		Cache:   c,
		Log:     logx.Discard(),
	})
	return api.Handler()
}

func TestDoubanRSSRoutes(t *testing.T) {
	h := newDoubanServer(t)
	cases := []struct {
		path string
		want []string
	}{
		{"/rss/douban/movie/35593344", []string{
			"<title>奥本海默 (2023) — Douban comments</title>",
			"绿豆: 看之前以为奥本海默是著名的科学家",
			"<ttl>10</ttl>",
			"Douban rating 8.8/10",
		}},
		{"/rss/douban/movie/35593344?type=review", []string{
			"<title>奥本海默 (2023) — Douban reviews</title>",
			"<title>全方位解读《奥本海默》</title>",
		}},
		{"/rss/douban/movie/35593344.xml", []string{"Douban comments"}},
		{"/rss/douban/search/%E5%A5%A5%E6%9C%AC%E6%B5%B7%E9%BB%98", []string{"Douban comments", "奥本海默"}},
	}
	for _, tc := range cases {
		rec := get(t, h, tc.path)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d body=%s", tc.path, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/rss+xml") {
			t.Fatalf("%s content-type = %q", tc.path, ct)
		}
		if got := rec.Header().Get("Cache-Control"); got != "public, max-age=600" {
			t.Fatalf("%s cache-control = %q", tc.path, got)
		}
		for _, want := range tc.want {
			if !strings.Contains(rec.Body.String(), want) {
				t.Fatalf("%s missing %q", tc.path, want)
			}
		}
	}
}

func TestDoubanJSON(t *testing.T) {
	h := newDoubanServer(t)
	rec := get(t, h, "/api/v1/douban?kind=movie&id=35593344&type=review")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Provider string `json:"provider"`
		Title    string `json:"title"`
		Meta     struct {
			Kind string `json:"kind"`
			ID   string `json:"id"`
		} `json:"meta"`
		Items []struct {
			Title  string   `json:"title"`
			Author string   `json:"author"`
			Images []string `json:"images"`
			Extra  struct {
				Kind          string  `json:"kind"`
				SubjectID     string  `json:"subject_id"`
				Reviews       string  `json:"reviews"`
				Rating        float64 `json:"rating"`
				RatingScale   int     `json:"rating_scale"`
				SubjectRating float64 `json:"subject_rating"`
				Author        string  `json:"author"`
				CommentsCount int     `json:"comments_count"`
			} `json:"extra"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Provider != "douban" || body.Meta.Kind != "movie" || body.Meta.ID != "35593344" {
		t.Fatalf("body = %+v", body)
	}
	if len(body.Items) != 1 {
		t.Fatalf("items = %d", len(body.Items))
	}
	it := body.Items[0]
	if it.Title != "全方位解读《奥本海默》" || it.Author != "陀螺" {
		t.Fatalf("item = %+v", it)
	}
	if it.Extra.Kind != "movie" || it.Extra.SubjectID != "35593344" || it.Extra.Reviews != "review" {
		t.Fatalf("extra = %+v", it.Extra)
	}
	if it.Extra.Rating != 5 || it.Extra.RatingScale != 5 || it.Extra.SubjectRating != 8.8 {
		t.Fatalf("extra = %+v", it.Extra)
	}
	if it.Extra.CommentsCount != 645 || len(it.Images) != 1 {
		t.Fatalf("extra/images = %+v / %v", it.Extra, it.Images)
	}
}

func TestDoubanRatingOnlySkipsComments(t *testing.T) {
	probe := &doubanProbe{}
	h := newDoubanServerWith(t, 2*time.Second, probe)
	rec := get(t, h, "/api/v1/douban?kind=movie&id=35593344&rating_only=1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Description string `json:"description"`
		Meta        struct {
			RatingOnly bool `json:"rating_only"`
		} `json:"meta"`
		Items []any `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Items) != 0 {
		t.Fatalf("items = %d, want 0", len(body.Items))
	}
	if !strings.Contains(body.Description, "Douban rating 8.8/10") {
		t.Fatalf("description = %q", body.Description)
	}
	if !body.Meta.RatingOnly {
		t.Fatalf("meta = %+v", body.Meta)
	}
	for _, call := range probe.snapshot() {
		if strings.Contains(call, "/interests") || strings.Contains(call, "/reviews") {
			t.Fatalf("rating-only read the comment page: %q", call)
		}
	}
}

func TestDoubanLimitControlsUpstreamPage(t *testing.T) {
	probe := &doubanProbe{}
	h := newDoubanServerWith(t, 2*time.Second, probe)
	for _, path := range []string{
		"/rss/douban/movie/35593344?limit=1&refresh=1",
		"/rss/douban/movie/35593344?limit=20&refresh=1",
	} {
		if rec := get(t, h, path); rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d body=%s", path, rec.Code, rec.Body.String())
		}
	}
	var counts []string
	for _, call := range probe.snapshot() {
		if strings.Contains(call, "/interests") {
			counts = append(counts, call)
		}
	}
	if len(counts) != 2 {
		t.Fatalf("comment calls = %v", counts)
	}
	if !strings.Contains(counts[0], "count=1") || !strings.Contains(counts[1], "count=20") {
		t.Fatalf("comment page widths = %v", counts)
	}
}

func TestDoubanCommentsFailureServesRating(t *testing.T) {
	probe := &doubanProbe{failComments: true}
	h := newDoubanServerWith(t, 2*time.Second, probe)
	rec := get(t, h, "/api/v1/douban?kind=movie&id=35593344&limit=1&refresh=1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Description string `json:"description"`
		Degraded    bool   `json:"degraded"`
		Source      string `json:"source"`
		Items       []any  `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.Degraded || body.Source != "subject" {
		t.Fatalf("degraded/source = %v/%q", body.Degraded, body.Source)
	}
	if len(body.Items) != 0 {
		t.Fatalf("items = %d, want 0", len(body.Items))
	}
	if !strings.Contains(body.Description, "Douban rating 8.8/10") ||
		!strings.Contains(body.Description, "comments unavailable") {
		t.Fatalf("description = %q", body.Description)
	}
	if got := rec.Header().Get("X-Feedmesh-Degraded"); got != "1" {
		t.Fatalf("degraded header = %q", got)
	}
	if got := rec.Header().Get("X-Feedmesh-Source"); got != "subject" {
		t.Fatalf("source header = %q", got)
	}
}

func TestDoubanTimeoutIsClassified(t *testing.T) {
	probe := &doubanProbe{delaySubject: 50 * time.Millisecond}
	h := newDoubanServerWith(t, 10*time.Millisecond, probe)
	rec := get(t, h, "/api/v1/douban?kind=movie&id=35593344&rating_only=1&refresh=1")
	if rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code != "TIMEOUT" {
		t.Fatalf("code = %q body=%s", body.Error.Code, rec.Body.String())
	}
	if got := rec.Header().Get("X-Feedmesh-Code"); got != "TIMEOUT" {
		t.Fatalf("error code header = %q", got)
	}
}

func TestDoubanErrors(t *testing.T) {
	h := newDoubanServer(t)
	rec := get(t, h, "/rss/douban/tv/35593344")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad kind status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = get(t, h, "/rss/douban/movie/999")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = get(t, h, "/rss/douban/movie/35593344?type=bad")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad type status = %d body=%s", rec.Code, rec.Body.String())
	}
}
