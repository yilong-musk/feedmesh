package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yilong-musk/feedmesh/internal/cache"
	"github.com/yilong-musk/feedmesh/internal/f1"
	"github.com/yilong-musk/feedmesh/internal/feed"
	"github.com/yilong-musk/feedmesh/internal/httpapi"
	"github.com/yilong-musk/feedmesh/internal/logx"
)

// Fixtures trimmed from the live Jolpica and Motorsport.com payloads.

const f1CalendarDoc = `{"MRData":{"RaceTable":{"season":"2026","Races":[
{"season":"2026","round":"23","url":"https://en.wikipedia.org/wiki/2026_Abu_Dhabi_Grand_Prix","raceName":"Abu Dhabi Grand Prix","Circuit":{"circuitId":"yas_marina","circuitName":"Yas Marina Circuit","Location":{"locality":"Abu Dhabi","country":"UAE"}},"date":"2026-12-06","time":"13:00:00Z","Qualifying":{"date":"2026-12-05","time":"14:00:00Z"}}
]}}}`

const f1ResultsDoc = `{"MRData":{"RaceTable":{"season":"2026","round":"23","Races":[{"season":"2026","round":"23","url":"https://en.wikipedia.org/wiki/2026_Abu_Dhabi_Grand_Prix","raceName":"Abu Dhabi Grand Prix","Circuit":{"circuitName":"Yas Marina Circuit","Location":{"locality":"Abu Dhabi","country":"UAE"}},"date":"2026-12-06","time":"13:00:00Z","Results":[
{"number":"3","position":"1","positionText":"1","points":"25","Driver":{"driverId":"max_verstappen","code":"VER","url":"http://en.wikipedia.org/wiki/Max_Verstappen","givenName":"Max","familyName":"Verstappen","nationality":"Dutch"},"Constructor":{"constructorId":"red_bull","name":"Red Bull"},"grid":"4","laps":"58","status":"Finished","Time":{"millis":"5256635","time":"1:27:36.635"},"FastestLap":{"rank":"1","lap":"36","Time":{"time":"1:27.335"}}}
]}]}}}`

const f1DriversDoc = `{"MRData":{"StandingsTable":{"season":"2026","round":"23","StandingsLists":[{"DriverStandings":[
{"position":"1","positionText":"1","points":"442","wins":"10","Driver":{"driverId":"antonelli","code":"ANT","url":"https://en.wikipedia.org/wiki/Andrea_Kimi_Antonelli","givenName":"Andrea Kimi","familyName":"Antonelli","nationality":"Italian"},"Constructors":[{"constructorId":"mercedes","name":"Mercedes"}]}
]}]}}}`

const f1ConstructorsDoc = `{"MRData":{"StandingsTable":{"season":"2026","round":"23","StandingsLists":[{"ConstructorStandings":[
{"position":"1","positionText":"1","points":"736","wins":"13","Constructor":{"constructorId":"mercedes","url":"https://en.wikipedia.org/wiki/Mercedes-Benz_in_Formula_One","name":"Mercedes","nationality":"German"}}
]}]}}}`

const f1NewsDoc = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>Motorsport.com - Formula 1 - Stories</title>
<item>
<title><![CDATA[Vasseur resigns as Ferrari team boss]]></title>
<link>https://www.motorsport.com/f1/news/vasseur-resigns/10883000/?utm_source=RSS&amp;utm_medium=referral</link>
<description><![CDATA[Fred Vasseur has resigned.<br>]]></description>
<guid isPermaLink="false">10883000</guid>
<pubDate>Mon, 14 Dec 2026 10:08:56 +0000</pubDate>
<enclosure url="https://cdn-1.motorsport.com/images/vasseur.jpg" type="image/jpeg" length="1"/>
</item>
</channel></rss>`

type f1UpstreamState struct {
	hits   map[string]int
	limits map[string]string
}

func newF1Server(t *testing.T) (http.Handler, *f1UpstreamState) {
	t.Helper()
	st := &f1UpstreamState{hits: map[string]int{}, limits: map[string]string{}}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		st.hits[r.URL.Path]++
		st.limits[r.URL.Path] = r.URL.Query().Get("limit")
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/ergast/f1/current.json":
			_, _ = w.Write([]byte(f1CalendarDoc))
		case "/ergast/f1/current/last/results.json":
			_, _ = w.Write([]byte(f1ResultsDoc))
		case "/ergast/f1/current/driverStandings.json":
			_, _ = w.Write([]byte(f1DriversDoc))
		case "/ergast/f1/current/constructorStandings.json":
			_, _ = w.Write([]byte(f1ConstructorsDoc))
		case "/rss/f1/news/":
			w.Header().Set("Content-Type", "application/xml")
			_, _ = w.Write([]byte(f1NewsDoc))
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
		F1: f1.New(f1.Config{APIBase: upstream.URL, NewsBase: upstream.URL, Timeout: 2 * time.Second}),
	}, c, logx.Discard(), feed.DefaultTTLs())
	api := httpapi.New(httpapi.Config{Version: "test", Service: svc, Cache: c, Log: logx.Discard()})
	return api.Handler(), st
}

func TestF1RSSRoutes(t *testing.T) {
	h, _ := newF1Server(t)
	cases := []struct {
		path  string
		want  []string
		cache string
	}{
		{"/rss/f1/news", []string{
			"<title>F1 News — Motorsport.com</title>",
			"<title>Vasseur resigns as Ferrari team boss</title>",
			"<ttl>10</ttl>",
		}, "public, max-age=600"},
		{"/rss/f1/news.xml", []string{"F1 News"}, "public, max-age=600"},
		{"/rss/f1/results", []string{
			"<title>F1 Results — Abu Dhabi Grand Prix (2026 R23)</title>",
			"<title>P1. Max Verstappen (Red Bull)</title>",
			"1:27:36.635",
			"<ttl>30</ttl>",
		}, "public, max-age=1800"},
		{"/rss/f1/results.xml", []string{"F1 Results"}, "public, max-age=1800"},
		{"/rss/f1/standings", []string{
			"<title>F1 Driver Standings (2026)</title>",
			"<title>P1. Andrea Kimi Antonelli — 442 pts</title>",
			"<ttl>30</ttl>",
		}, "public, max-age=1800"},
		{"/rss/f1/standings?type=constructor", []string{
			"<title>F1 Constructor Standings (2026)</title>",
			"<title>P1. Mercedes — 736 pts</title>",
		}, "public, max-age=1800"},
		{"/rss/f1/calendar", []string{
			"<title>F1 Calendar (2026)</title>",
			"<title>R23. Abu Dhabi Grand Prix</title>",
			"Yas Marina Circuit",
			"<ttl>60</ttl>",
		}, "public, max-age=3600"},
		{"/rss/f1/calendar.xml", []string{"F1 Calendar"}, "public, max-age=3600"},
	}
	for _, tc := range cases {
		rec := get(t, h, tc.path)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d body=%s", tc.path, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/rss+xml") {
			t.Fatalf("%s content-type = %q", tc.path, ct)
		}
		if got := rec.Header().Get("Cache-Control"); got != tc.cache {
			t.Fatalf("%s cache-control = %q, want %q", tc.path, got, tc.cache)
		}
		for _, want := range tc.want {
			if !strings.Contains(rec.Body.String(), want) {
				t.Fatalf("%s missing %q", tc.path, want)
			}
		}
	}
}

func TestF1JSONEnvelope(t *testing.T) {
	h, st := newF1Server(t)

	rec := get(t, h, "/api/v1/f1?feed=results")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Provider string `json:"provider"`
		Title    string `json:"title"`
		Cached   bool   `json:"cached"`
		Meta     struct {
			Feed     string `json:"feed"`
			Season   string `json:"season"`
			Round    string `json:"round"`
			RaceName string `json:"race_name"`
		} `json:"meta"`
		Items []struct {
			Title string `json:"title"`
			URL   string `json:"url"`
			Extra struct {
				Position    int     `json:"position"`
				Points      float64 `json:"points"`
				Grid        int     `json:"grid"`
				Laps        int     `json:"laps"`
				Status      string  `json:"status"`
				TimeMS      int64   `json:"time_ms"`
				DriverCode  string  `json:"driver_code"`
				Constructor string  `json:"constructor"`
				FastestLap  string  `json:"fastest_lap"`
			} `json:"extra"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Provider != "f1" || body.Meta.Feed != "results" || body.Meta.Season != "2026" || body.Meta.Round != "23" || body.Meta.RaceName != "Abu Dhabi Grand Prix" {
		t.Fatalf("envelope = %+v", body)
	}
	if len(body.Items) != 1 {
		t.Fatalf("items = %d", len(body.Items))
	}
	it := body.Items[0]
	if it.Extra.Position != 1 || it.Extra.Points != 25 || it.Extra.Grid != 4 || it.Extra.Laps != 58 ||
		it.Extra.TimeMS != 5256635 || it.Extra.DriverCode != "VER" || it.Extra.Constructor != "Red Bull" || it.Extra.FastestLap != "1:27.335" {
		t.Fatalf("extra = %+v", it.Extra)
	}
	if !strings.Contains(it.URL, "#max_verstappen") {
		t.Fatalf("url = %q", it.URL)
	}

	// Standings: the type alias normalises in meta.
	rec = get(t, h, "/api/v1/f1?feed=standings&type=teams")
	if rec.Code != http.StatusOK {
		t.Fatalf("standings status = %d body=%s", rec.Code, rec.Body.String())
	}
	var stBody struct {
		Meta struct {
			Type   string `json:"type"`
			Season string `json:"season"`
		} `json:"meta"`
		Items []struct {
			Extra struct {
				Points float64 `json:"points"`
				Wins   int     `json:"wins"`
			} `json:"extra"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &stBody); err != nil {
		t.Fatal(err)
	}
	if stBody.Meta.Type != "constructor" || stBody.Meta.Season != "2026" || len(stBody.Items) != 1 || stBody.Items[0].Extra.Points != 736 {
		t.Fatalf("standings body = %+v", stBody)
	}

	// Calendar meta carries the season.
	rec = get(t, h, "/api/v1/f1?feed=calendar")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"season":"2026"`) {
		t.Fatalf("calendar status = %d body=%s", rec.Code, rec.Body.String())
	}

	// Default feed is news; the second read is a cache hit.
	rec = get(t, h, "/api/v1/f1")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"feed":"news"`) {
		t.Fatalf("default status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = get(t, h, "/api/v1/f1")
	if !strings.Contains(rec.Body.String(), `"cached":true`) {
		t.Fatalf("second read must be cached: %s", rec.Body.String())
	}
	if st.hits["/rss/f1/news/"] != 1 {
		t.Fatalf("news upstream hits = %d, want 1", st.hits["/rss/f1/news/"])
	}
}

func TestF1LimitReachesUpstream(t *testing.T) {
	h, st := newF1Server(t)
	rec := get(t, h, "/api/v1/f1?feed=calendar&limit=500")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := st.limits["/ergast/f1/current.json"]; got != "100" {
		t.Fatalf("upstream limit = %q, want the clamped 100", got)
	}
	rec = get(t, h, "/api/v1/f1?feed=results&limit=1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := st.limits["/ergast/f1/current/last/results.json"]; got != "1" {
		t.Fatalf("upstream limit = %q, want 1", got)
	}
}

func TestF1Errors(t *testing.T) {
	h, _ := newF1Server(t)
	for _, path := range []string{
		"/api/v1/f1?feed=nope",
		"/rss/f1/standings?type=nope",
		"/api/v1/f1?feed=standings&type=nope",
		"/rss/f1/nope",
	} {
		rec := get(t, h, path)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s status = %d body=%s", path, rec.Code, rec.Body.String())
		}
	}
	rec := get(t, h, "/api/v1/f1?feed=news")
	if rec.Code != http.StatusOK {
		t.Fatalf("news status = %d", rec.Code)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/f1", nil)
	post := httptest.NewRecorder()
	h.ServeHTTP(post, req)
	if post.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d", post.Code)
	}
}
