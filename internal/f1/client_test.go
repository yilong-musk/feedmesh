package f1

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Fixtures trimmed from live payloads (2026-12-16): Jolpica current season
// calendar (standard + sprint weekend), Abu Dhabi classification (finished,
// lapped, retired), standings (one driver with two constructors) and the
// Motorsport.com F1 RSS head.

const calendarFixture = `{"MRData":{"xmlns":"","series":"f1","url":"https://api.jolpi.ca/ergast/f1/current.json","limit":"30","offset":"0","total":"3","RaceTable":{"season":"2026","Races":[{"season":"2026","round":"1","url":"https://en.wikipedia.org/wiki/2026_Australian_Grand_Prix","raceName":"Australian Grand Prix","Circuit":{"circuitId":"albert_park","url":"https://en.wikipedia.org/wiki/Albert_Park_Circuit","circuitName":"Albert Park Grand Prix Circuit","Location":{"lat":"-37.8497","long":"144.968","locality":"Melbourne","country":"Australia"}},"date":"2026-03-08","time":"04:00:00Z","FirstPractice":{"date":"2026-03-06","time":"01:30:00Z"},"SecondPractice":{"date":"2026-03-06","time":"05:00:00Z"},"ThirdPractice":{"date":"2026-03-07","time":"01:30:00Z"},"Qualifying":{"date":"2026-03-07","time":"05:00:00Z"}},{"season":"2026","round":"2","url":"https://en.wikipedia.org/wiki/2026_Chinese_Grand_Prix","raceName":"Chinese Grand Prix","Circuit":{"circuitId":"shanghai","url":"https://en.wikipedia.org/wiki/Shanghai_International_Circuit","circuitName":"Shanghai International Circuit","Location":{"lat":"31.3389","long":"121.22","locality":"Shanghai","country":"China"}},"date":"2026-03-15","time":"07:00:00Z","FirstPractice":{"date":"2026-03-13","time":"03:30:00Z"},"Qualifying":{"date":"2026-03-14","time":"07:00:00Z"},"Sprint":{"date":"2026-03-14","time":"03:00:00Z"},"SprintQualifying":{"date":"2026-03-13","time":"07:30:00Z"}},{"season":"2026","round":"23","url":"https://en.wikipedia.org/wiki/2026_Abu_Dhabi_Grand_Prix","raceName":"Abu Dhabi Grand Prix","Circuit":{"circuitId":"yas_marina","url":"https://en.wikipedia.org/wiki/Yas_Marina_Circuit","circuitName":"Yas Marina Circuit","Location":{"lat":"24.4672","long":"54.6031","locality":"Abu Dhabi","country":"UAE"}},"date":"2026-12-06","time":"13:00:00Z","FirstPractice":{"date":"2026-12-04","time":"09:30:00Z"},"SecondPractice":{"date":"2026-12-04","time":"13:00:00Z"},"ThirdPractice":{"date":"2026-12-05","time":"10:30:00Z"},"Qualifying":{"date":"2026-12-05","time":"14:00:00Z"}}]}}}`

const resultsFixture = `{"MRData":{"xmlns":"","series":"f1","url":"https://api.jolpi.ca/ergast/f1/current/last/results.json","limit":"30","offset":"0","total":"3","RaceTable":{"season":"2026","round":"23","Races":[{"season":"2026","round":"23","url":"https://en.wikipedia.org/wiki/2026_Abu_Dhabi_Grand_Prix","raceName":"Abu Dhabi Grand Prix","Circuit":{"circuitId":"yas_marina","url":"https://en.wikipedia.org/wiki/Yas_Marina_Circuit","circuitName":"Yas Marina Circuit","Location":{"lat":"24.4672","long":"54.6031","locality":"Abu Dhabi","country":"UAE"}},"date":"2026-12-06","time":"13:00:00Z","Results":[{"number":"3","position":"1","positionText":"1","points":"25","Driver":{"driverId":"max_verstappen","permanentNumber":"3","code":"VER","url":"http://en.wikipedia.org/wiki/Max_Verstappen","givenName":"Max","familyName":"Verstappen","dateOfBirth":"1997-09-30","nationality":"Dutch"},"Constructor":{"constructorId":"red_bull","url":"https://en.wikipedia.org/wiki/Red_Bull_Racing","name":"Red Bull","nationality":"Austrian"},"grid":"4","laps":"58","status":"Finished","Time":{"millis":"5256635","time":"1:27:36.635"},"FastestLap":{"rank":"1","lap":"36","Time":{"time":"1:27.335"}}},{"number":"55","position":"14","positionText":"14","points":"0","Driver":{"driverId":"sainz","permanentNumber":"55","code":"SAI","url":"http://en.wikipedia.org/wiki/Carlos_Sainz_Jr.","givenName":"Carlos","familyName":"Sainz","dateOfBirth":"1994-09-01","nationality":"Spanish"},"Constructor":{"constructorId":"williams","url":"https://en.wikipedia.org/wiki/Williams_Racing","name":"Williams","nationality":"British"},"grid":"15","laps":"57","status":"Lapped","Time":{"millis":"5282147","time":"+25.512"},"FastestLap":{"rank":"15","lap":"48","Time":{"time":"1:29.357"}}},{"number":"41","position":"22","positionText":"R","points":"0","Driver":{"driverId":"arvid_lindblad","permanentNumber":"41","code":"LIN","url":"https://en.wikipedia.org/wiki/Arvid_Lindblad","givenName":"Arvid","familyName":"Lindblad","dateOfBirth":"2007-08-08","nationality":"British"},"Constructor":{"constructorId":"rb","url":"https://en.wikipedia.org/wiki/Racing_Bulls","name":"RB F1 Team","nationality":"Italian"},"grid":"9","laps":"0","status":"Retired"}]}]}}}`

const driversFixture = `{"MRData":{"xmlns":"","series":"f1","url":"https://api.jolpi.ca/ergast/f1/current/driverstandings.json","limit":"30","offset":"0","total":"3","StandingsTable":{"season":"2026","round":"23","StandingsLists":[{"season":"2026","round":"23","DriverStandings":[{"position":"1","positionText":"1","points":"442","wins":"10","Driver":{"driverId":"antonelli","permanentNumber":"12","code":"ANT","url":"https://en.wikipedia.org/wiki/Andrea_Kimi_Antonelli","givenName":"Andrea Kimi","familyName":"Antonelli","dateOfBirth":"2006-08-25","nationality":"Italian"},"Constructors":[{"constructorId":"mercedes","url":"https://en.wikipedia.org/wiki/Mercedes-Benz_in_Formula_One","name":"Mercedes","nationality":"German"}]},{"position":"2","positionText":"2","points":"341","wins":"5","Driver":{"driverId":"max_verstappen","permanentNumber":"3","code":"VER","url":"http://en.wikipedia.org/wiki/Max_Verstappen","givenName":"Max","familyName":"Verstappen","dateOfBirth":"1997-09-30","nationality":"Dutch"},"Constructors":[{"constructorId":"red_bull","url":"https://en.wikipedia.org/wiki/Red_Bull_Racing","name":"Red Bull","nationality":"Austrian"}]},{"position":"9","positionText":"9","points":"91","wins":"0","Driver":{"driverId":"lawson","permanentNumber":"30","code":"LAW","url":"http://en.wikipedia.org/wiki/Liam_Lawson","givenName":"Liam","familyName":"Lawson","dateOfBirth":"2002-02-11","nationality":"New Zealander"},"Constructors":[{"constructorId":"rb","url":"https://en.wikipedia.org/wiki/Racing_Bulls","name":"RB F1 Team","nationality":"Italian"},{"constructorId":"red_bull","url":"https://en.wikipedia.org/wiki/Red_Bull_Racing","name":"Red Bull","nationality":"Austrian"}]}]}]}}}`

const constructorsFixture = `{"MRData":{"xmlns":"","series":"f1","url":"https://api.jolpi.ca/ergast/f1/current/constructorstandings.json","limit":"30","offset":"0","total":"2","StandingsTable":{"season":"2026","round":"23","StandingsLists":[{"season":"2026","round":"23","ConstructorStandings":[{"position":"1","positionText":"1","points":"736","wins":"13","Constructor":{"constructorId":"mercedes","url":"https://en.wikipedia.org/wiki/Mercedes-Benz_in_Formula_One","name":"Mercedes","nationality":"German"}},{"position":"2","positionText":"2","points":"545","wins":"2","Constructor":{"constructorId":"ferrari","url":"https://en.wikipedia.org/wiki/Scuderia_Ferrari","name":"Ferrari","nationality":"Italian"}}]}]}}}`

const newsFixture = `<?xml version="1.0" encoding="UTF-8"?>
<rss xmlns:content="http://purl.org/rss/1.0/modules/content/" xmlns:atom="http://www.w3.org/2005/Atom" version="2.0">
  <channel>
    <title>Motorsport.com - Formula 1 - Stories</title>
    <link>https://www.motorsport.com/f1/news/</link>
    <pubDate>Wed, 16 Dec 2026 07:31:03 +0000</pubDate>
    <ttl>100</ttl>
    <item>
      <title><![CDATA[Jacques Villeneuve: Fred Vasseur was powerless in Lewis Hamilton and Charles Leclerc clashes]]></title>
      <link>https://www.motorsport.com/f1/news/jacques-villeneuve-blasts-hamilton-and-leclerc-as-children-throwing-their-toys-out-of-the-pram/10882942/?utm_source=RSS&amp;utm_medium=referral&amp;utm_campaign=RSS-F1&amp;utm_term=News&amp;utm_content=www</link>
      <description><![CDATA[Jacques Villeneuve is not pinning Ferrari’s leadership collapse solely on Fred Vasseur.<br>Speaking on Sky Sports News after Vasseur resigned.<a class='more' href='https://www.motorsport.com/f1/news/x/10882942/'>Keep reading</a>]]></description>
      <category>Yas Marina Circuit-Abu Dhabi</category>
      <category>Formula 1</category>
      <guid isPermaLink="false">10882942</guid>
      <pubDate>Wed, 16 Dec 2026 00:40:18 +0000</pubDate>
      <enclosure url="https://cdn-1.motorsport.com/images/amp/0mXylA46/s6/charles-leclerc-ferrari-lewis-a10882942-b704-2.jpg" type="image/jpeg" length="206949"/>
    </item>
    <item>
      <title><![CDATA[Martin Brundle: Lewis Hamilton holds a unilateral 2028 Ferrari option despite Fred Vasseur exit]]></title>
      <link>https://www.motorsport.com/f1/news/martin-brundle-reveals-lewis-hamilton-holds-a-unilateral-2028-ferrari-option-after-fred-vasseurs-ex/10882944/?utm_source=RSS&amp;utm_medium=referral</link>
      <description><![CDATA[Fred Vasseur’s sudden resignation on 14 December shook Maranello.<br>]]></description>
      <category>Formula 1</category>
      <guid isPermaLink="false">10882944</guid>
      <pubDate>Wed, 16 Dec 2026 00:30:16 +0000</pubDate>
      <enclosure url="https://cdn-1.motorsport.com/images/amp/2jEAe5g0/s6/lewis-hamilton-ferrari-a10882944-b704-2.jpg" type="image/jpeg" length="230301"/>
    </item>
    <item>
      <title><![CDATA[Cadillac F1 overhaul continues as  Marc Hynes and Pat Symonds leave]]></title>
      <link>https://www.motorsport.com/f1/news/cadillac-f1-overhaul-continues-as-hynes-and-symonds-leave/10883049/</link>
      <description><![CDATA[Cadillac F1 executives Marc Hynes and Pat Symonds have both left the US outfit.<br>]]></description>
      <category>Formula 1</category>
      <guid isPermaLink="false">10883049</guid>
      <pubDate>Tue, 15 Dec 2026 19:46:11 +0000</pubDate>
      <enclosure url="https://cdn-1.motorsport.com/images/amp/6n7ApNl0/s6/marc-hynes-cadillac-f1-team-ch.jpg" type="image/jpeg" length="217838"/>
    </item>
  </channel>
</rss>`

// f1Upstream routes the four Jolpica paths and the news RSS to fixtures and
// records the User-Agent, path and limit of every request.
type f1Upstream struct {
	ua     string
	paths  []string
	limits []string
	status int
	body   string
	ct     string
}

func (u *f1Upstream) handler(w http.ResponseWriter, r *http.Request) {
	u.ua = r.Header.Get("User-Agent")
	u.paths = append(u.paths, r.URL.Path)
	u.limits = append(u.limits, r.URL.Query().Get("limit"))
	if u.status != 0 {
		w.WriteHeader(u.status)
		_, _ = w.Write([]byte(u.body))
		return
	}
	switch r.URL.Path {
	case "/ergast/f1/current.json":
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(calendarFixture))
	case "/ergast/f1/current/last/results.json":
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(resultsFixture))
	case "/ergast/f1/current/driverStandings.json":
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(driversFixture))
	case "/ergast/f1/current/constructorStandings.json":
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(constructorsFixture))
	case "/rss/f1/news/":
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		_, _ = w.Write([]byte(newsFixture))
	default:
		http.NotFound(w, r)
	}
}

func newTestClient(t *testing.T, u *f1Upstream) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(u.handler))
	t.Cleanup(srv.Close)
	return New(Config{APIBase: srv.URL, NewsBase: srv.URL, UserAgent: "feedmesh-test/1.0", Timeout: 3 * time.Second})
}

func TestClientSendsDescriptiveUAAndLimit(t *testing.T) {
	u := &f1Upstream{}
	c := newTestClient(t, u)
	ctx := context.Background()
	if _, err := c.Calendar(ctx, 5); err != nil {
		t.Fatal(err)
	}
	if _, err := c.LastResults(ctx, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := c.DriverStandings(ctx, 7); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ConstructorStandings(ctx, 9); err != nil {
		t.Fatal(err)
	}
	if _, err := c.News(ctx); err != nil {
		t.Fatal(err)
	}
	if u.ua != "feedmesh-test/1.0" {
		t.Fatalf("UA = %q, want the descriptive custom agent", u.ua)
	}
	wantPaths := []string{
		"/ergast/f1/current.json",
		"/ergast/f1/current/last/results.json",
		"/ergast/f1/current/driverStandings.json",
		"/ergast/f1/current/constructorStandings.json",
		"/rss/f1/news/",
	}
	for i, p := range wantPaths {
		if u.paths[i] != p {
			t.Fatalf("path[%d] = %q, want %q", i, u.paths[i], p)
		}
	}
	wantLimits := []string{"5", "3", "7", "9", ""}
	for i, l := range wantLimits {
		if u.limits[i] != l {
			t.Fatalf("limit[%d] = %q, want %q", i, u.limits[i], l)
		}
	}
}

func TestClientClampsLimit(t *testing.T) {
	u := &f1Upstream{}
	c := newTestClient(t, u)
	if _, err := c.Calendar(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Calendar(context.Background(), 500); err != nil {
		t.Fatal(err)
	}
	if u.limits[0] != "30" || u.limits[1] != "100" {
		t.Fatalf("limits = %v, want [30 100]", u.limits)
	}
}

func TestCalendarParsesSessions(t *testing.T) {
	c := newTestClient(t, &f1Upstream{})
	cal, err := c.Calendar(context.Background(), 30)
	if err != nil {
		t.Fatal(err)
	}
	if cal.Season != "2026" || len(cal.Races) != 3 {
		t.Fatalf("calendar = %+v", cal)
	}
	r1, r2 := cal.Races[0], cal.Races[1]
	if r1.RaceName != "Australian Grand Prix" || r1.Circuit.Location.Country != "Australia" {
		t.Fatalf("race 1 = %+v", r1)
	}
	if r1.Sprint != nil || r1.SprintQualifying != nil {
		t.Fatal("standard weekend must not carry sprint sessions")
	}
	if r2.Sprint == nil || r2.SprintQualifying == nil {
		t.Fatal("sprint weekend lost its sprint sessions")
	}
	if r2.Sprint.Date != "2026-03-14" || r2.Sprint.Time != "03:00:00Z" {
		t.Fatalf("sprint = %+v", r2.Sprint)
	}
	if r1.FirstPractice == nil || r1.Qualifying == nil {
		t.Fatal("practice/qualifying sessions missing")
	}
}

func TestLastResultsParsesStringNumbers(t *testing.T) {
	c := newTestClient(t, &f1Upstream{})
	rr, err := c.LastResults(context.Background(), 30)
	if err != nil {
		t.Fatal(err)
	}
	if rr.Race.Season != "2026" || rr.Race.Round != "23" || rr.Race.RaceName != "Abu Dhabi Grand Prix" {
		t.Fatalf("race = %+v", rr.Race)
	}
	if len(rr.Results) != 3 {
		t.Fatalf("rows = %d", len(rr.Results))
	}
	win := rr.Results[0]
	if win.Position != "1" || win.Points != "25" || win.Driver.Name() != "Max Verstappen" || win.Constructor.Name != "Red Bull" {
		t.Fatalf("winner = %+v", win)
	}
	if win.Time == nil || win.Time.Millis != "5256635" || win.Time.Time != "1:27:36.635" {
		t.Fatalf("winner time = %+v", win.Time)
	}
	if win.FastestLap == nil || win.FastestLap.Rank != "1" || win.FastestLap.Time.Time != "1:27.335" {
		t.Fatalf("fastest lap = %+v", win.FastestLap)
	}
	ret := rr.Results[2]
	if ret.PositionText != "R" || ret.Status != "Retired" || ret.Time != nil || ret.FastestLap != nil {
		t.Fatalf("retired row = %+v", ret)
	}
}

func TestStandingsBothKinds(t *testing.T) {
	c := newTestClient(t, &f1Upstream{})
	drv, err := c.DriverStandings(context.Background(), 30)
	if err != nil {
		t.Fatal(err)
	}
	if drv.Season != "2026" || drv.Round != "23" || len(drv.Rows) != 3 {
		t.Fatalf("drivers = %+v", drv)
	}
	if drv.Rows[0].Name != "Andrea Kimi Antonelli" || drv.Rows[0].Points != "442" || drv.Rows[0].Code != "ANT" {
		t.Fatalf("leader = %+v", drv.Rows[0])
	}
	lawson := drv.Rows[2]
	if len(lawson.Constructors) != 2 || lawson.Constructors[0] != "RB F1 Team" || lawson.Constructors[1] != "Red Bull" {
		t.Fatalf("multi-constructor row = %+v", lawson)
	}
	con, err := c.ConstructorStandings(context.Background(), 30)
	if err != nil {
		t.Fatal(err)
	}
	if len(con.Rows) != 2 || con.Rows[0].Name != "Mercedes" || con.Rows[0].Points != "736" || con.Rows[0].ID != "mercedes" {
		t.Fatalf("constructors = %+v", con)
	}
}

func TestNewsParsesRSS(t *testing.T) {
	c := newTestClient(t, &f1Upstream{})
	items, err := c.News(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 {
		t.Fatalf("items = %d", len(items))
	}
	it := items[0]
	if it.ID != "10882942" {
		t.Fatalf("guid = %q", it.ID)
	}
	if !strings.Contains(it.Title, "Jacques Villeneuve") {
		t.Fatalf("title = %q", it.Title)
	}
	want := time.Date(2026, 12, 16, 0, 40, 18, 0, time.UTC)
	if !it.PubDate.Equal(want) {
		t.Fatalf("pubDate = %v, want %v", it.PubDate, want)
	}
	if !strings.HasPrefix(it.ImageURL, "https://cdn-1.motorsport.com/") {
		t.Fatalf("image = %q", it.ImageURL)
	}
	if len(it.Categories) != 2 || it.Categories[1] != "Formula 1" {
		t.Fatalf("categories = %v", it.Categories)
	}
	if !strings.Contains(it.DescriptionHTML, "Keep reading") {
		t.Fatalf("description = %q", it.DescriptionHTML)
	}
}

func TestErrorMapping(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		ct     string
		want   error
	}{
		{"rate limited", 429, `{"detail":"throttled"}`, "application/json", ErrRateLimited},
		{"blocked", 403, "<html>Just a moment...</html>", "text/html", ErrBlocked},
		{"server error", 500, "boom", "text/plain", ErrUpstream},
		{"not found", 404, "gone", "text/plain", ErrUpstream},
		{"html with 200", 200, "<html>challenge</html>", "text/html", ErrBadResponse},
		{"bad json", 200, `{oops`, "application/json", ErrBadResponse},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u := &f1Upstream{status: tc.status, body: tc.body, ct: tc.ct}
			c := newTestClient(t, u)
			_, err := c.Calendar(context.Background(), 10)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestEmptyDocumentsAreErrors(t *testing.T) {
	empty := []struct {
		name string
		body string
		call func(c *Client) error
	}{
		{"calendar", `{"MRData":{"RaceTable":{"season":"2027","Races":[]}}}`, func(c *Client) error { _, e := c.Calendar(context.Background(), 10); return e }},
		{"results", `{"MRData":{"RaceTable":{"Races":[]}}}`, func(c *Client) error { _, e := c.LastResults(context.Background(), 10); return e }},
		{"drivers", `{"MRData":{"StandingsTable":{"StandingsLists":[]}}}`, func(c *Client) error { _, e := c.DriverStandings(context.Background(), 10); return e }},
		{"constructors", `{"MRData":{"StandingsTable":{"StandingsLists":[{"ConstructorStandings":[]}]}}}`, func(c *Client) error { _, e := c.ConstructorStandings(context.Background(), 10); return e }},
	}
	for _, tc := range empty {
		t.Run(tc.name, func(t *testing.T) {
			u := &f1Upstream{status: 200, body: tc.body, ct: "application/json"}
			c := newTestClient(t, u)
			if err := tc.call(c); !errors.Is(err, ErrBadResponse) {
				t.Fatalf("err = %v, want ErrBadResponse", err)
			}
		})
	}
	t.Run("news", func(t *testing.T) {
		u := &f1Upstream{status: 200, body: `<?xml version="1.0"?><rss version="2.0"><channel><title>x</title></channel></rss>`, ct: "application/xml"}
		c := newTestClient(t, u)
		if _, err := c.News(context.Background()); !errors.Is(err, ErrBadResponse) {
			t.Fatalf("err = %v, want ErrBadResponse", err)
		}
	})
}

func TestTimeoutKeepsDeadline(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		_, _ = w.Write([]byte(calendarFixture))
	}))
	t.Cleanup(srv.Close)
	c := New(Config{APIBase: srv.URL, Timeout: 30 * time.Millisecond})
	_, err := c.Calendar(context.Background(), 10)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded reachable via errors.Is", err)
	}
	if !errors.Is(err, ErrUpstream) {
		t.Fatalf("err = %v, want ErrUpstream wrap preserved", err)
	}
}
