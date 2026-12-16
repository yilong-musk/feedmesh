package feed

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yilong-musk/feedmesh/internal/apperr"
	"github.com/yilong-musk/feedmesh/internal/cache"
	"github.com/yilong-musk/feedmesh/internal/cachekey"
	"github.com/yilong-musk/feedmesh/internal/f1"
	"github.com/yilong-musk/feedmesh/internal/logx"
)

// Minimal fixtures trimmed from the live payloads in internal/f1's tests:
// the calendar arrives out of round order on purpose (the feed must keep the
// upstream order), and the news arrives oldest-first (the feed must sort).

const f1CalendarBody = `{"MRData":{"RaceTable":{"season":"2026","Races":[
{"season":"2026","round":"23","url":"https://en.wikipedia.org/wiki/2026_Abu_Dhabi_Grand_Prix","raceName":"Abu Dhabi Grand Prix","Circuit":{"circuitId":"yas_marina","url":"https://en.wikipedia.org/wiki/Yas_Marina_Circuit","circuitName":"Yas Marina Circuit","Location":{"lat":"24.4672","long":"54.6031","locality":"Abu Dhabi","country":"UAE"}},"date":"2026-12-06","time":"13:00:00Z","FirstPractice":{"date":"2026-12-04","time":"09:30:00Z"},"Qualifying":{"date":"2026-12-05","time":"14:00:00Z"}},
{"season":"2026","round":"1","url":"https://en.wikipedia.org/wiki/2026_Australian_Grand_Prix","raceName":"Australian Grand Prix","Circuit":{"circuitId":"albert_park","url":"https://en.wikipedia.org/wiki/Albert_Park_Circuit","circuitName":"Albert Park Grand Prix Circuit","Location":{"locality":"Melbourne","country":"Australia"}},"date":"2026-03-08","time":"04:00:00Z","Sprint":{"date":"2026-03-07","time":"03:00:00Z"},"SprintQualifying":{"date":"2026-03-06","time":"07:30:00Z"}}
]}}}`

const f1ResultsBody = `{"MRData":{"RaceTable":{"season":"2026","round":"23","Races":[{"season":"2026","round":"23","url":"https://en.wikipedia.org/wiki/2026_Abu_Dhabi_Grand_Prix","raceName":"Abu Dhabi Grand Prix","Circuit":{"circuitName":"Yas Marina Circuit","Location":{"locality":"Abu Dhabi","country":"UAE"}},"date":"2026-12-06","time":"13:00:00Z","Results":[
{"number":"3","position":"1","positionText":"1","points":"25","Driver":{"driverId":"max_verstappen","code":"VER","url":"http://en.wikipedia.org/wiki/Max_Verstappen","givenName":"Max","familyName":"Verstappen","nationality":"Dutch"},"Constructor":{"constructorId":"red_bull","name":"Red Bull"},"grid":"4","laps":"58","status":"Finished","Time":{"millis":"5256635","time":"1:27:36.635"},"FastestLap":{"rank":"1","lap":"36","Time":{"time":"1:27.335"}}},
{"number":"41","position":"22","positionText":"R","points":"0","Driver":{"driverId":"arvid_lindblad","code":"LIN","url":"https://en.wikipedia.org/wiki/Arvid_Lindblad","givenName":"Arvid","familyName":"Lindblad","nationality":"British"},"Constructor":{"constructorId":"rb","name":"RB F1 Team"},"grid":"9","laps":"0","status":"Retired"}
]}]}}}`

const f1DriversBody = `{"MRData":{"StandingsTable":{"season":"2026","round":"23","StandingsLists":[{"DriverStandings":[
{"position":"1","positionText":"1","points":"442","wins":"10","Driver":{"driverId":"antonelli","code":"ANT","url":"https://en.wikipedia.org/wiki/Andrea_Kimi_Antonelli","givenName":"Andrea Kimi","familyName":"Antonelli","nationality":"Italian"},"Constructors":[{"constructorId":"mercedes","name":"Mercedes"}]},
{"position":"9","positionText":"9","points":"91","wins":"0","Driver":{"driverId":"lawson","code":"LAW","url":"http://en.wikipedia.org/wiki/Liam_Lawson","givenName":"Liam","familyName":"Lawson","nationality":"New Zealander"},"Constructors":[{"constructorId":"rb","name":"RB F1 Team"},{"constructorId":"red_bull","name":"Red Bull"}]}
]}]}}}`

const f1ConstructorsBody = `{"MRData":{"StandingsTable":{"season":"2026","round":"23","StandingsLists":[{"ConstructorStandings":[
{"position":"1","positionText":"1","points":"736","wins":"13","Constructor":{"constructorId":"mercedes","url":"https://en.wikipedia.org/wiki/Mercedes-Benz_in_Formula_One","name":"Mercedes","nationality":"German"}}
]}]}}}`

const f1NewsBody = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>Motorsport.com - Formula 1 - Stories</title>
<item>
<title><![CDATA[Older story]]></title>
<link>https://www.motorsport.com/f1/news/older/100/?utm_source=RSS&amp;utm_medium=referral</link>
<description><![CDATA[Older body.<br>]]></description>
<guid isPermaLink="false">100</guid>
<pubDate>Tue, 15 Dec 2026 10:00:00 +0000</pubDate>
<enclosure url="https://cdn-1.motorsport.com/images/older.jpg" type="image/jpeg" length="1"/>
</item>
<item>
<title><![CDATA[Newer story]]></title>
<link>https://www.motorsport.com/f1/news/newer/200/?utm_source=RSS&amp;utm_campaign=x</link>
<description><![CDATA[Newer body.<br>]]></description>
<guid isPermaLink="false">200</guid>
<pubDate>Wed, 16 Dec 2026 01:00:00 +0000</pubDate>
<enclosure url="https://cdn-1.motorsport.com/images/newer.jpg" type="image/jpeg" length="1"/>
</item>
</channel></rss>`

// f1FakeUpstream serves the fixtures and counts hits per path.
type f1FakeUpstream struct {
	hits   map[string]int
	limits map[string]string
	status int
}

func (u *f1FakeUpstream) handler(w http.ResponseWriter, r *http.Request) {
	if u.hits == nil {
		u.hits = map[string]int{}
		u.limits = map[string]string{}
	}
	u.hits[r.URL.Path]++
	u.limits[r.URL.Path] = r.URL.Query().Get("limit")
	if u.status != 0 {
		w.WriteHeader(u.status)
		_, _ = w.Write([]byte(`{"error":"down"}`))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/ergast/f1/current.json":
		_, _ = w.Write([]byte(f1CalendarBody))
	case "/ergast/f1/current/last/results.json":
		_, _ = w.Write([]byte(f1ResultsBody))
	case "/ergast/f1/current/driverStandings.json":
		_, _ = w.Write([]byte(f1DriversBody))
	case "/ergast/f1/current/constructorStandings.json":
		_, _ = w.Write([]byte(f1ConstructorsBody))
	case "/rss/f1/news/":
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(f1NewsBody))
	default:
		http.NotFound(w, r)
	}
}

func newF1Service(t *testing.T, u *f1FakeUpstream) *Service {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(u.handler))
	t.Cleanup(srv.Close)
	c, err := cache.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return NewService(Clients{
		F1: f1.New(f1.Config{APIBase: srv.URL, NewsBase: srv.URL, Timeout: 2 * time.Second}),
	}, c, logx.Discard(), DefaultTTLs())
}

func TestGetF1ResultsCacheWidens(t *testing.T) {
	u := &f1FakeUpstream{}
	s := newF1Service(t, u)
	ctx := context.Background()
	path := "/ergast/f1/current/last/results.json"

	f, err := s.GetF1Results(ctx, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Items) != 1 || u.limits[path] != "1" {
		t.Fatalf("items=%d upstream limit=%q", len(f.Items), u.limits[path])
	}
	f, err = s.GetF1Results(ctx, 20, false)
	if err != nil {
		t.Fatal(err)
	}
	if u.hits[path] != 2 || u.limits[path] != "20" {
		t.Fatalf("hits=%d limit=%q, want a widening refetch at 20", u.hits[path], u.limits[path])
	}
	if len(f.Items) != 2 {
		t.Fatalf("items = %d, want the whole upstream classification", len(f.Items))
	}
	if _, err = s.GetF1Results(ctx, 5, false); err != nil {
		t.Fatal(err)
	}
	if u.hits[path] != 2 {
		t.Fatalf("hits = %d, a narrower read must hit the widened cache", u.hits[path])
	}
}

func TestGetF1NewsSortsAndCleansLinks(t *testing.T) {
	s := newF1Service(t, &f1FakeUpstream{})
	f, err := s.GetF1News(context.Background(), 10, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Items) != 2 {
		t.Fatalf("items = %d", len(f.Items))
	}
	if f.Items[0].Title != "Newer story" || f.Items[1].Title != "Older story" {
		t.Fatalf("order = %q, %q; want newest first", f.Items[0].Title, f.Items[1].Title)
	}
	for _, it := range f.Items {
		if strings.Contains(it.URL, "utm_") {
			t.Fatalf("tracking params survived: %q", it.URL)
		}
		if len(it.Images) != 1 {
			t.Fatalf("images = %v", it.Images)
		}
	}
	if !f.Items[0].CreatedAt.Equal(time.Date(2026, 12, 16, 1, 0, 0, 0, time.UTC)) {
		t.Fatalf("created = %v", f.Items[0].CreatedAt)
	}
}

func TestGetF1StandingsKinds(t *testing.T) {
	u := &f1FakeUpstream{}
	s := newF1Service(t, u)
	ctx := context.Background()

	if _, err := s.GetF1Standings(ctx, "nope", 10, false); err == nil {
		t.Fatal("unknown kind must fail")
	} else if apperr.CodeOf(err) != apperr.CodeBadRequest {
		t.Fatalf("code = %s, want BAD_REQUEST", apperr.CodeOf(err))
	}
	f, err := s.GetF1Standings(ctx, "", 10, false)
	if err != nil {
		t.Fatal(err)
	}
	if u.hits["/ergast/f1/current/driverStandings.json"] != 1 {
		t.Fatal("empty kind must read the driver standings")
	}
	lawson := f.Items[1]
	extra, ok := lawson.Extra.(f1StandingExtra)
	if !ok || len(extra.Constructors) != 2 {
		t.Fatalf("lawson extra = %+v", lawson.Extra)
	}
	if !strings.Contains(lawson.Title, "91 pts") {
		t.Fatalf("title = %q", lawson.Title)
	}
	if _, err := s.GetF1Standings(ctx, "teams", 10, false); err != nil {
		t.Fatal(err)
	}
	if u.hits["/ergast/f1/current/constructorStandings.json"] != 1 {
		t.Fatal("teams alias must read the constructor standings")
	}
}

func TestGetF1CalendarKeepsUpstreamOrder(t *testing.T) {
	s := newF1Service(t, &f1FakeUpstream{})
	f, err := s.GetF1Calendar(context.Background(), 30, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Items) != 2 || !strings.HasPrefix(f.Items[0].Title, "R23.") || !strings.HasPrefix(f.Items[1].Title, "R1.") {
		t.Fatalf("order = %q, %q; the upstream round order must survive", f.Items[0].Title, f.Items[1].Title)
	}
	extra, ok := f.Items[1].Extra.(f1CalendarExtra)
	if !ok {
		t.Fatalf("extra type = %T", f.Items[1].Extra)
	}
	if extra.Sessions["sprint"] == "" || extra.Sessions["sprint_qualifying"] == "" || extra.Sessions["race"] == "" {
		t.Fatalf("sessions = %v", extra.Sessions)
	}
	if extra.Round != 1 || extra.Country != "Australia" {
		t.Fatalf("extra = %+v", extra)
	}
}

func TestGetF1ResultsDegradedLastGood(t *testing.T) {
	u := &f1FakeUpstream{}
	s := newF1Service(t, u)
	ctx := context.Background()
	if _, err := s.GetF1Results(ctx, 20, false); err != nil {
		t.Fatal(err)
	}
	u.status = http.StatusInternalServerError
	f, err := s.GetF1Results(ctx, 20, true)
	if err != nil {
		t.Fatalf("a failed refresh must serve the last good list: %v", err)
	}
	if !f.Degraded || len(f.Items) != 2 {
		t.Fatalf("degraded=%v items=%d", f.Degraded, len(f.Items))
	}
}

func TestGetF1EmptyUpstreamNotCached(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"MRData":{"RaceTable":{"season":"2027","Races":[]}}}`))
	}))
	t.Cleanup(srv.Close)
	c, err := cache.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(Clients{F1: f1.New(f1.Config{APIBase: srv.URL, Timeout: 2 * time.Second})}, c, logx.Discard(), DefaultTTLs())
	_, err = s.GetF1Calendar(context.Background(), 30, false)
	if err == nil || apperr.CodeOf(err) != apperr.CodeUpstreamUnavailable {
		t.Fatalf("err = %v, want UPSTREAM_UNAVAILABLE", err)
	}
	var v any
	if hit, _, _ := c.Get(cachekey.F1.Key("calendar"), &v); hit {
		t.Fatal("an empty upstream document must not be cached")
	}
}

func TestF1ResultsHaveUniqueLinks(t *testing.T) {
	s := newF1Service(t, &f1FakeUpstream{})
	f, err := s.GetF1Results(context.Background(), 20, false)
	if err != nil {
		t.Fatal(err)
	}
	if f.Items[0].URL == f.Items[1].URL {
		t.Fatalf("guids collide: %q", f.Items[0].URL)
	}
	if !strings.Contains(f.Items[0].URL, "#max_verstappen") {
		t.Fatalf("link = %q", f.Items[0].URL)
	}
	extra, ok := f.Items[0].Extra.(f1ResultExtra)
	if !ok || extra.Position != 1 || extra.Points != 25 || extra.TimeMS != 5256635 || extra.FastestLap != "1:27.335" {
		t.Fatalf("extra = %+v", f.Items[0].Extra)
	}
	if !f.Items[0].CreatedAt.Equal(time.Date(2026, 12, 6, 13, 0, 0, 0, time.UTC)) {
		t.Fatalf("created = %v, want the race start", f.Items[0].CreatedAt)
	}
}

func TestF1StandingsSnapshotUsesFetchTime(t *testing.T) {
	s := newF1Service(t, &f1FakeUpstream{})
	f, err := s.GetF1Standings(context.Background(), "driver", 10, false)
	if err != nil {
		t.Fatal(err)
	}
	if f.Items[0].CreatedAt.IsZero() || !f.Items[0].CreatedAt.Equal(f.FetchedAt) {
		t.Fatalf("created = %v, fetched = %v; a snapshot stamps the read time", f.Items[0].CreatedAt, f.FetchedAt)
	}
	if f.UID != "2026/23" {
		t.Fatalf("UID = %q, want season/round for the JSON meta", f.UID)
	}
}
