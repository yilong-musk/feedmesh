// Package f1 reads Formula 1 data from two anonymous sources: the Jolpica F1
// API (the Ergast successor) for calendars, race results and standings, and
// Motorsport.com's official RSS for news.
//
// Jolpica's terms require a descriptive custom User-Agent (app name plus
// version); browser-like agents are answered with a Cloudflare challenge from
// datacenter IPs, while a descriptive agent passes. One UA serves both
// upstreams. The data is CC BY-NC-SA 4.0 (non-commercial); this bridge is a
// personal reader, not a resale.
package f1

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Default endpoints and bounds.
const (
	// DefaultAPIBase is the Jolpica origin (Ergast-compatible paths).
	DefaultAPIBase = "https://api.jolpi.ca"
	// DefaultNewsBase is the Motorsport.com origin.
	DefaultNewsBase = "https://www.motorsport.com"
	// DefaultUserAgent identifies the bridge when the caller sets none.
	DefaultUserAgent = "feedmesh/0.1 (+https://github.com/yilong-musk/feedmesh)"
	// DefaultLimit is the page width used when the caller is silent.
	DefaultLimit = 30
	// MaxLimit is Jolpica's widest page (its limit parameter ceiling).
	MaxLimit = 100
	// NewsPageSize is the fixed width of the Motorsport.com F1 feed; the
	// upstream has no width parameter.
	NewsPageSize = 50
)

// Provider errors.
var (
	// ErrUpstream reports a transport failure or an unexpected status.
	ErrUpstream = errors.New("f1: upstream error")
	// ErrBadResponse reports a document that does not match the expected
	// shape (including an HTML challenge served with status 200).
	ErrBadResponse = errors.New("f1: unexpected response")
	// ErrRateLimited reports a 429; Jolpica answers with Retry-After.
	ErrRateLimited = errors.New("f1: rate limited")
	// ErrBlocked reports a 403 (Cloudflare challenge or block).
	ErrBlocked = errors.New("f1: upstream blocked")
)

// Config carries the endpoints, the identifying User-Agent and the deadline.
type Config struct {
	// APIBase overrides the Jolpica origin; tests point it at a local server.
	APIBase string
	// NewsBase overrides the Motorsport.com origin.
	NewsBase string
	// UserAgent identifies the bridge (app name + version). Jolpica rejects
	// browser-like agents from datacenter IPs, so never send one here.
	UserAgent string
	// Timeout bounds one request.
	Timeout time.Duration
}

// Client reads the two F1 upstreams.
type Client struct {
	apiBase  string
	newsBase string
	ua       string
	http     *http.Client
}

// New builds a client.
func New(cfg Config) *Client {
	apiBase := strings.TrimRight(strings.TrimSpace(cfg.APIBase), "/")
	if apiBase == "" {
		apiBase = DefaultAPIBase
	}
	newsBase := strings.TrimRight(strings.TrimSpace(cfg.NewsBase), "/")
	if newsBase == "" {
		newsBase = DefaultNewsBase
	}
	ua := strings.TrimSpace(cfg.UserAgent)
	if ua == "" {
		ua = DefaultUserAgent
	}
	return &Client{apiBase: apiBase, newsBase: newsBase, ua: ua, http: &http.Client{Timeout: cfg.Timeout}}
}

// Session is one timed session of a race weekend (date plus UTC time).
type Session struct {
	Date string `json:"date"`
	Time string `json:"time"`
}

// Location is the circuit's locality.
type Location struct {
	Lat      string `json:"lat"`
	Long     string `json:"long"`
	Locality string `json:"locality"`
	Country  string `json:"country"`
}

// Circuit is one racing circuit.
type Circuit struct {
	CircuitID   string   `json:"circuitId"`
	URL         string   `json:"url"`
	CircuitName string   `json:"circuitName"`
	Location    Location `json:"Location"`
}

// Driver is one driver's identity.
type Driver struct {
	DriverID        string `json:"driverId"`
	PermanentNumber string `json:"permanentNumber"`
	Code            string `json:"code"`
	URL             string `json:"url"`
	GivenName       string `json:"givenName"`
	FamilyName      string `json:"familyName"`
	DateOfBirth     string `json:"dateOfBirth"`
	Nationality     string `json:"nationality"`
}

// Name joins the given and family names.
func (d Driver) Name() string {
	return strings.TrimSpace(d.GivenName + " " + d.FamilyName)
}

// Constructor is one team's identity.
type Constructor struct {
	ConstructorID string `json:"constructorId"`
	URL           string `json:"url"`
	Name          string `json:"name"`
	Nationality   string `json:"nationality"`
}

// Race is one round of a season, with its weekend sessions. Session pointers
// are nil when the weekend does not include that session.
type Race struct {
	Season           string   `json:"season"`
	Round            string   `json:"round"`
	URL              string   `json:"url"`
	RaceName         string   `json:"raceName"`
	Circuit          Circuit  `json:"Circuit"`
	Date             string   `json:"date"`
	Time             string   `json:"time"`
	FirstPractice    *Session `json:"FirstPractice"`
	SecondPractice   *Session `json:"SecondPractice"`
	ThirdPractice    *Session `json:"ThirdPractice"`
	Qualifying       *Session `json:"Qualifying"`
	SprintQualifying *Session `json:"SprintQualifying"`
	Sprint           *Session `json:"Sprint"`
}

// RaceTime is a finishing time (milliseconds plus the formatted string).
type RaceTime struct {
	Millis string `json:"millis"`
	Time   string `json:"time"`
}

// LapTime is a formatted lap time.
type LapTime struct {
	Time string `json:"time"`
}

// FastestLap is one driver's fastest lap of the race.
type FastestLap struct {
	Rank string  `json:"rank"`
	Lap  string  `json:"lap"`
	Time LapTime `json:"Time"`
}

// Result is one driver's classification in a race. Numeric fields arrive as
// strings from the Ergast-compatible API.
type Result struct {
	Number       string      `json:"number"`
	Position     string      `json:"position"`
	PositionText string      `json:"positionText"`
	Points       string      `json:"points"`
	Driver       Driver      `json:"Driver"`
	Constructor  Constructor `json:"Constructor"`
	Grid         string      `json:"grid"`
	Laps         string      `json:"laps"`
	Status       string      `json:"status"`
	Time         *RaceTime   `json:"Time"`
	FastestLap   *FastestLap `json:"FastestLap"`
}

// RaceResults is the latest race's classification.
type RaceResults struct {
	Race    Race
	Results []Result
}

// Standing is one championship row, unified across drivers and constructors.
type Standing struct {
	Position     string
	PositionText string
	Points       string
	Wins         string
	// ID is the driverId or constructorId.
	ID string
	// Name is the driver's full name or the constructor's name.
	Name        string
	Code        string
	URL         string
	Nationality string
	// Constructors lists the teams a driver scored for (driver standings).
	Constructors []string
}

// Standings is one championship table.
type Standings struct {
	Season string
	Round  string
	Rows   []Standing
}

// Calendar is one season's race schedule.
type Calendar struct {
	Season string
	Races  []Race
}

// NewsItem is one Motorsport.com F1 story.
type NewsItem struct {
	ID              string
	Title           string
	URL             string
	DescriptionHTML string
	Categories      []string
	PubDate         time.Time
	ImageURL        string
}

// clampLimit bounds a page width.
func clampLimit(limit int) int {
	if limit <= 0 {
		return DefaultLimit
	}
	if limit > MaxLimit {
		return MaxLimit
	}
	return limit
}

// Calendar reads the current season's schedule.
func (c *Client) Calendar(ctx context.Context, limit int) (*Calendar, error) {
	var doc struct {
		MRData struct {
			RaceTable struct {
				Season string `json:"season"`
				Races  []Race `json:"Races"`
			} `json:"RaceTable"`
		} `json:"MRData"`
	}
	if err := c.getJSON(ctx, "current", clampLimit(limit), &doc); err != nil {
		return nil, err
	}
	rt := doc.MRData.RaceTable
	if len(rt.Races) == 0 {
		return nil, fmt.Errorf("%w: empty race table", ErrBadResponse)
	}
	return &Calendar{Season: rt.Season, Races: rt.Races}, nil
}

// LastResults reads the latest race's classification.
func (c *Client) LastResults(ctx context.Context, limit int) (*RaceResults, error) {
	var doc struct {
		MRData struct {
			RaceTable struct {
				Season string `json:"season"`
				Round  string `json:"round"`
				Races  []struct {
					Race
					Results []Result `json:"Results"`
				} `json:"Races"`
			} `json:"RaceTable"`
		} `json:"MRData"`
	}
	if err := c.getJSON(ctx, "current/last/results", clampLimit(limit), &doc); err != nil {
		return nil, err
	}
	rt := doc.MRData.RaceTable
	if len(rt.Races) == 0 || len(rt.Races[0].Results) == 0 {
		return nil, fmt.Errorf("%w: empty race results", ErrBadResponse)
	}
	r := rt.Races[0]
	if r.Season == "" {
		r.Season = rt.Season
	}
	if r.Round == "" {
		r.Round = rt.Round
	}
	return &RaceResults{Race: r.Race, Results: r.Results}, nil
}

// driverStandingRow is the upstream shape of one driver standings row.
type driverStandingRow struct {
	Position     string        `json:"position"`
	PositionText string        `json:"positionText"`
	Points       string        `json:"points"`
	Wins         string        `json:"wins"`
	Driver       Driver        `json:"Driver"`
	Constructors []Constructor `json:"Constructors"`
}

// constructorStandingRow is the upstream shape of one constructor row.
type constructorStandingRow struct {
	Position     string      `json:"position"`
	PositionText string      `json:"positionText"`
	Points       string      `json:"points"`
	Wins         string      `json:"wins"`
	Constructor  Constructor `json:"Constructor"`
}

// DriverStandings reads the current drivers' championship.
func (c *Client) DriverStandings(ctx context.Context, limit int) (*Standings, error) {
	var doc struct {
		MRData struct {
			StandingsTable struct {
				Season         string `json:"season"`
				Round          string `json:"round"`
				StandingsLists []struct {
					DriverStandings []driverStandingRow `json:"DriverStandings"`
				} `json:"StandingsLists"`
			} `json:"StandingsTable"`
		} `json:"MRData"`
	}
	if err := c.getJSON(ctx, "current/driverStandings", clampLimit(limit), &doc); err != nil {
		return nil, err
	}
	st := doc.MRData.StandingsTable
	if len(st.StandingsLists) == 0 || len(st.StandingsLists[0].DriverStandings) == 0 {
		return nil, fmt.Errorf("%w: empty driver standings", ErrBadResponse)
	}
	rows := make([]Standing, 0, len(st.StandingsLists[0].DriverStandings))
	for _, r := range st.StandingsLists[0].DriverStandings {
		teams := make([]string, 0, len(r.Constructors))
		for _, con := range r.Constructors {
			if name := strings.TrimSpace(con.Name); name != "" {
				teams = append(teams, name)
			}
		}
		rows = append(rows, Standing{
			Position:     r.Position,
			PositionText: r.PositionText,
			Points:       r.Points,
			Wins:         r.Wins,
			ID:           r.Driver.DriverID,
			Name:         r.Driver.Name(),
			Code:         r.Driver.Code,
			URL:          r.Driver.URL,
			Nationality:  r.Driver.Nationality,
			Constructors: teams,
		})
	}
	return &Standings{Season: st.Season, Round: st.Round, Rows: rows}, nil
}

// ConstructorStandings reads the current constructors' championship.
func (c *Client) ConstructorStandings(ctx context.Context, limit int) (*Standings, error) {
	var doc struct {
		MRData struct {
			StandingsTable struct {
				Season         string `json:"season"`
				Round          string `json:"round"`
				StandingsLists []struct {
					ConstructorStandings []constructorStandingRow `json:"ConstructorStandings"`
				} `json:"StandingsLists"`
			} `json:"StandingsTable"`
		} `json:"MRData"`
	}
	if err := c.getJSON(ctx, "current/constructorStandings", clampLimit(limit), &doc); err != nil {
		return nil, err
	}
	st := doc.MRData.StandingsTable
	if len(st.StandingsLists) == 0 || len(st.StandingsLists[0].ConstructorStandings) == 0 {
		return nil, fmt.Errorf("%w: empty constructor standings", ErrBadResponse)
	}
	rows := make([]Standing, 0, len(st.StandingsLists[0].ConstructorStandings))
	for _, r := range st.StandingsLists[0].ConstructorStandings {
		rows = append(rows, Standing{
			Position:     r.Position,
			PositionText: r.PositionText,
			Points:       r.Points,
			Wins:         r.Wins,
			ID:           r.Constructor.ConstructorID,
			Name:         strings.TrimSpace(r.Constructor.Name),
			URL:          r.Constructor.URL,
			Nationality:  r.Constructor.Nationality,
		})
	}
	return &Standings{Season: st.Season, Round: st.Round, Rows: rows}, nil
}

// newsDoc is the Motorsport.com RSS shape. CDATA sections decode into the
// chardata fields automatically.
type newsDoc struct {
	XMLName xml.Name `xml:"rss"`
	Channel struct {
		Title string `xml:"title"`
		Items []struct {
			Title       string   `xml:"title"`
			Link        string   `xml:"link"`
			Description string   `xml:"description"`
			GUID        string   `xml:"guid"`
			PubDate     string   `xml:"pubDate"`
			Categories  []string `xml:"category"`
			Enclosure   struct {
				URL  string `xml:"url,attr"`
				Type string `xml:"type,attr"`
			} `xml:"enclosure"`
		} `xml:"item"`
	} `xml:"channel"`
}

// News reads the Motorsport.com F1 feed. The page is a fixed 50 items; the
// upstream takes no width parameter.
func (c *Client) News(ctx context.Context) ([]NewsItem, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.newsBase+"/rss/f1/news/", nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUpstream, err)
	}
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Accept", "*/*")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUpstream, err)
	}
	defer resp.Body.Close()
	if err := statusError(resp.StatusCode); err != nil {
		return nil, err
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "xml") {
		return nil, badContentType("news", ct)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUpstream, err)
	}
	var doc newsDoc
	if err := xml.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadResponse, err)
	}
	out := make([]NewsItem, 0, len(doc.Channel.Items))
	for _, it := range doc.Channel.Items {
		link := strings.TrimSpace(it.Link)
		if link == "" {
			continue
		}
		out = append(out, NewsItem{
			ID:              strings.TrimSpace(it.GUID),
			Title:           strings.TrimSpace(it.Title),
			URL:             link,
			DescriptionHTML: it.Description,
			Categories:      it.Categories,
			PubDate:         parseNewsDate(it.PubDate),
			ImageURL:        strings.TrimSpace(it.Enclosure.URL),
		})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: empty news feed", ErrBadResponse)
	}
	return out, nil
}

// parseNewsDate accepts the RFC1123 numeric-zone form Motorsport.com sends
// and the GMT form as a fallback; an unparsable date stays zero.
func parseNewsDate(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	for _, layout := range []string{time.RFC1123Z, time.RFC1123} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

// statusError maps a non-200 status onto the provider errors.
func statusError(code int) error {
	switch {
	case code == http.StatusOK:
		return nil
	case code == http.StatusTooManyRequests:
		return ErrRateLimited
	case code == http.StatusForbidden:
		return ErrBlocked
	default:
		return fmt.Errorf("%w: status %d", ErrUpstream, code)
	}
}

// getJSON performs one Jolpica request and decodes its body.
func (c *Client) getJSON(ctx context.Context, path string, limit int, out any) error {
	q := url.Values{}
	q.Set("limit", strconv.Itoa(limit))
	rawURL := c.apiBase + "/ergast/f1/" + path + ".json?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUpstream, err)
	}
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUpstream, err)
	}
	defer resp.Body.Close()
	if err := statusError(resp.StatusCode); err != nil {
		return err
	}
	// A challenge page served with 200 is not data.
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "json") {
		return badContentType("api", ct)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUpstream, err)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("%w: %v", ErrBadResponse, err)
	}
	return nil
}

// badContentType reports a document whose content type is not the expected
// one (an HTML challenge served with status 200).
func badContentType(kind, ct string) error {
	return fmt.Errorf("%w: %s content type %q", ErrBadResponse, kind, ct)
}
