package feed

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yilong-musk/feedmesh/internal/apperr"
	"github.com/yilong-musk/feedmesh/internal/cachekey"
	"github.com/yilong-musk/feedmesh/internal/f1"
)

// F1 feeds cover Formula 1 news (Motorsport.com's official RSS) plus the
// calendar, latest race results and championship standings from Jolpica, the
// Ergast successor. Both upstreams are anonymous; Jolpica requires the
// descriptive User-Agent the client sends. Standings and results are
// snapshots: a reader is not re-notified when points change in place.
const (
	// DefaultF1Limit is the number of items returned when the caller is
	// silent.
	DefaultF1Limit = 20
	// MaxF1Limit is the widest page this provider serves (Jolpica's ceiling).
	MaxF1Limit = 100
	// DefaultF1CalendarLimit covers a full season (23-24 rounds) by default.
	DefaultF1CalendarLimit = 30

	f1NewsTTL      = 10 * time.Minute
	f1ResultsTTL   = 30 * time.Minute
	f1StandingsTTL = 30 * time.Minute
	f1CalendarTTL  = 60 * time.Minute
)

// F1NewsTTL is the cache lifetime of the news feed.
func F1NewsTTL() time.Duration { return f1NewsTTL }

// F1ResultsTTL is the cache lifetime of the latest race classification.
func F1ResultsTTL() time.Duration { return f1ResultsTTL }

// F1StandingsTTL is the cache lifetime of a championship table.
func F1StandingsTTL() time.Duration { return f1StandingsTTL }

// F1CalendarTTL is the cache lifetime of the season calendar.
func F1CalendarTTL() time.Duration { return f1CalendarTTL }

// NormalizeF1StandingsKind validates a standings type. An empty value means
// the drivers' championship.
func NormalizeF1StandingsKind(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "driver", "drivers":
		return "driver", nil
	case "constructor", "constructors", "team", "teams":
		return "constructor", nil
	default:
		return "", fmt.Errorf("f1: unknown standings type %q", raw)
	}
}

// f1NewsExtra is the provider-specific item metadata for news.
type f1NewsExtra struct {
	Categories []string `json:"categories,omitempty"`
}

// f1ResultExtra is the provider-specific item metadata for a race result.
type f1ResultExtra struct {
	Position       int     `json:"position"`
	PositionText   string  `json:"position_text,omitempty"`
	Points         float64 `json:"points"`
	Grid           int     `json:"grid"`
	Laps           int     `json:"laps"`
	Status         string  `json:"status"`
	Time           string  `json:"time,omitempty"`
	TimeMS         int64   `json:"time_ms,omitempty"`
	DriverCode     string  `json:"driver_code,omitempty"`
	Constructor    string  `json:"constructor"`
	FastestLap     string  `json:"fastest_lap,omitempty"`
	FastestLapRank int     `json:"fastest_lap_rank,omitempty"`
}

// f1StandingExtra is the provider-specific item metadata for a standings row.
type f1StandingExtra struct {
	Position     int      `json:"position"`
	Points       float64  `json:"points"`
	Wins         int      `json:"wins"`
	DriverCode   string   `json:"driver_code,omitempty"`
	Constructors []string `json:"constructors,omitempty"`
	Nationality  string   `json:"nationality,omitempty"`
}

// f1CalendarExtra is the provider-specific item metadata for a race weekend.
type f1CalendarExtra struct {
	Round    int               `json:"round"`
	Season   string            `json:"season"`
	Circuit  string            `json:"circuit"`
	Locality string            `json:"locality"`
	Country  string            `json:"country"`
	Sessions map[string]string `json:"sessions,omitempty"`
}

// f1NewsResult is one cached news read (the upstream page is a fixed width).
type f1NewsResult struct {
	Items     []f1.NewsItem
	FetchedAt time.Time
}

// f1ResultRow carries the race metadata on every cached row: the list cache
// stores only the item slice, so feed-level fields must ride on each element.
type f1ResultRow struct {
	Race f1.Race
	Row  f1.Result
}

// f1StandingRow carries the season and round on every cached row.
type f1StandingRow struct {
	Season string
	Round  string
	Row    f1.Standing
}

// GetF1News builds the Formula 1 news feed.
func (s *Service) GetF1News(ctx context.Context, limit int, refresh bool) (*Feed, error) {
	if s.clients.F1 == nil {
		return nil, &apperr.Error{Code: apperr.CodeInternal, Message: "f1 provider is not configured"}
	}
	if limit <= 0 {
		limit = DefaultF1Limit
	}
	if limit > MaxF1Limit {
		limit = MaxF1Limit
	}
	key := cachekey.F1.Key("news")
	res, cached, degraded, err := fetchCached(ctx, s, key, f1NewsTTL, refresh,
		func(ctx context.Context) (*f1NewsResult, error) {
			items, err := s.clients.F1.News(ctx)
			if err != nil {
				return nil, err
			}
			return &f1NewsResult{Items: items, FetchedAt: time.Now().UTC()}, nil
		})
	if err != nil {
		return nil, f1Error(err, "news")
	}
	return f1NewsFeed(res, limit, cached, degraded), nil
}

// GetF1Results builds the latest race classification feed.
func (s *Service) GetF1Results(ctx context.Context, limit int, refresh bool) (*Feed, error) {
	if s.clients.F1 == nil {
		return nil, &apperr.Error{Code: apperr.CodeInternal, Message: "f1 provider is not configured"}
	}
	if limit <= 0 {
		limit = DefaultF1Limit
	}
	if limit > MaxF1Limit {
		limit = MaxF1Limit
	}
	key := cachekey.F1.Key("results")
	e, cached, degraded, err := fetchCachedList(ctx, s, key, f1ResultsTTL, refresh, limit,
		func(ctx context.Context, n int) ([]f1ResultRow, error) {
			rr, err := s.clients.F1.LastResults(ctx, n)
			if err != nil {
				return nil, err
			}
			rows := make([]f1ResultRow, 0, len(rr.Results))
			for _, r := range rr.Results {
				rows = append(rows, f1ResultRow{Race: rr.Race, Row: r})
			}
			return rows, nil
		})
	if err != nil {
		return nil, f1Error(err, "results")
	}
	return f1ResultsFeed(e, limit, cached, degraded), nil
}

// GetF1Standings builds one championship table (driver or constructor).
func (s *Service) GetF1Standings(ctx context.Context, kindRaw string, limit int, refresh bool) (*Feed, error) {
	if s.clients.F1 == nil {
		return nil, &apperr.Error{Code: apperr.CodeInternal, Message: "f1 provider is not configured"}
	}
	kind, err := NormalizeF1StandingsKind(kindRaw)
	if err != nil {
		return nil, &apperr.Error{Code: apperr.CodeBadRequest, Message: err.Error(), Err: err}
	}
	if limit <= 0 {
		limit = DefaultF1Limit
	}
	if limit > MaxF1Limit {
		limit = MaxF1Limit
	}
	key := cachekey.F1.Key("standings", kind)
	e, cached, degraded, err := fetchCachedList(ctx, s, key, f1StandingsTTL, refresh, limit,
		func(ctx context.Context, n int) ([]f1StandingRow, error) {
			var st *f1.Standings
			var err error
			if kind == "constructor" {
				st, err = s.clients.F1.ConstructorStandings(ctx, n)
			} else {
				st, err = s.clients.F1.DriverStandings(ctx, n)
			}
			if err != nil {
				return nil, err
			}
			rows := make([]f1StandingRow, 0, len(st.Rows))
			for _, r := range st.Rows {
				rows = append(rows, f1StandingRow{Season: st.Season, Round: st.Round, Row: r})
			}
			return rows, nil
		})
	if err != nil {
		return nil, f1Error(err, "standings/"+kind)
	}
	return f1StandingsFeed(e, kind, limit, cached, degraded), nil
}

// GetF1Calendar builds the current season's race schedule.
func (s *Service) GetF1Calendar(ctx context.Context, limit int, refresh bool) (*Feed, error) {
	if s.clients.F1 == nil {
		return nil, &apperr.Error{Code: apperr.CodeInternal, Message: "f1 provider is not configured"}
	}
	if limit <= 0 {
		limit = DefaultF1CalendarLimit
	}
	if limit > MaxF1Limit {
		limit = MaxF1Limit
	}
	key := cachekey.F1.Key("calendar")
	e, cached, degraded, err := fetchCachedList(ctx, s, key, f1CalendarTTL, refresh, limit,
		func(ctx context.Context, n int) ([]f1.Race, error) {
			cal, err := s.clients.F1.Calendar(ctx, n)
			if err != nil {
				return nil, err
			}
			return cal.Races, nil
		})
	if err != nil {
		return nil, f1Error(err, "calendar")
	}
	return f1CalendarFeed(e, limit, cached, degraded), nil
}

// f1NewsFeed maps one news read onto the unified feed model.
func f1NewsFeed(res *f1NewsResult, limit int, cached, degraded bool) *Feed {
	if res == nil {
		return &Feed{Items: []Item{}, Cached: cached, Degraded: degraded}
	}
	// The cached result is shared with every single-flight waiter: sort a
	// copy, never the stored slice.
	rows := append([]f1.NewsItem(nil), res.Items...)
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].PubDate.After(rows[j].PubDate) })
	n := min(limit, len(rows))
	items := make([]Item, 0, n)
	for _, it := range rows[:n] {
		link := safeURLString(cleanF1NewsURL(it.URL))
		if link == "" {
			continue
		}
		created := it.PubDate
		if created.IsZero() {
			created = res.FetchedAt
		}
		html := NormalizeHTMLBase(it.DescriptionHTML, "https://www.motorsport.com")
		title := it.Title
		if title == "" {
			title = "(no content)"
		}
		var images []string
		if img := safeURLString(it.ImageURL); img != "" {
			images = []string{img}
		}
		item := Item{
			ID:        it.ID,
			Title:     title,
			Text:      Truncate(HTMLToText(html), 700),
			HTML:      html,
			URL:       link,
			Images:    images,
			CreatedAt: created.UTC(),
		}
		if len(it.Categories) > 0 {
			item.Extra = f1NewsExtra{Categories: it.Categories}
		}
		items = append(items, item)
	}
	return &Feed{
		UID:         "news",
		ScreenName:  "F1 News",
		Description: "Formula 1 news from Motorsport.com (official RSS).",
		FetchedAt:   res.FetchedAt.UTC(),
		Cached:      cached,
		Degraded:    degraded,
		TitleText:   "F1 News — Motorsport.com",
		LinkText:    "https://www.motorsport.com/f1/news/",
		TTL:         int(f1NewsTTL.Minutes()),
		Language:    "en",
		Items:       items,
	}
}

// f1ResultsFeed maps one race classification onto the unified feed model.
func f1ResultsFeed(e cachedList[f1ResultRow], limit int, cached, degraded bool) *Feed {
	if len(e.Items) == 0 {
		return &Feed{Items: []Item{}, Cached: cached, Degraded: degraded, TitleText: "F1 Results", TTL: int(f1ResultsTTL.Minutes())}
	}
	race := e.Items[0].Race
	raceAt := parseF1DateTime(race.Date, race.Time)
	if raceAt.IsZero() {
		raceAt = e.FetchedAt
	}
	raceURL := safeURLString(race.URL)
	n := min(limit, len(e.Items))
	items := make([]Item, 0, n)
	for _, row := range e.Items[:n] {
		r := row.Row
		if raceURL == "" {
			continue
		}
		pos := f1Int(r.Position)
		name := r.Driver.Name()
		// The race page is the permalink; the driver fragment keeps every
		// classification row's guid unique so a new race notifies readers.
		link := raceURL + "#" + r.Driver.DriverID
		points := f1Float(r.Points)
		grid := f1Int(r.Grid)
		laps := f1Int(r.Laps)

		textParts := []string{fmt.Sprintf("P%d %s (%s)", pos, name, r.Constructor.Name), f1PointsText(points) + " pts"}
		if grid > 0 {
			textParts = append(textParts, fmt.Sprintf("grid P%d", grid))
		}
		if laps > 0 {
			textParts = append(textParts, fmt.Sprintf("%d laps", laps))
		}
		if r.Time != nil && r.Time.Time != "" {
			textParts = append(textParts, r.Time.Time)
		}
		if r.Status != "" && r.Status != "Finished" {
			textParts = append(textParts, r.Status)
		}
		text := strings.Join(textParts, " · ")

		var b strings.Builder
		b.WriteString("<p><strong>P" + strconv.Itoa(pos) + ". " + EscapeXML(name) + "</strong> — " + EscapeXML(r.Constructor.Name) + "</p>")
		b.WriteString("<p>" + EscapeXML(f1PointsText(points)+" pts"))
		if grid > 0 {
			b.WriteString(" · grid P" + strconv.Itoa(grid))
		}
		if laps > 0 {
			b.WriteString(" · " + strconv.Itoa(laps) + " laps")
		}
		b.WriteString("</p>")
		if r.Time != nil && r.Time.Time != "" {
			b.WriteString("<p>Time: " + EscapeXML(r.Time.Time) + "</p>")
		}
		if r.Status != "" {
			b.WriteString("<p>Status: " + EscapeXML(r.Status) + "</p>")
		}
		if r.FastestLap != nil && r.FastestLap.Time.Time != "" {
			b.WriteString("<p>Fastest lap: " + EscapeXML(r.FastestLap.Time.Time) + " (lap " + EscapeXML(r.FastestLap.Lap) + ")</p>")
		}
		b.WriteString(`<p><a href="` + EscapeXML(raceURL) + `">Race page</a></p>`)

		extra := f1ResultExtra{
			Position:     pos,
			PositionText: r.PositionText,
			Points:       points,
			Grid:         grid,
			Laps:         laps,
			Status:       r.Status,
			DriverCode:   r.Driver.Code,
			Constructor:  r.Constructor.Name,
		}
		if r.Time != nil {
			extra.Time = r.Time.Time
			extra.TimeMS = int64(f1Int(r.Time.Millis))
		}
		if r.FastestLap != nil {
			extra.FastestLap = r.FastestLap.Time.Time
			extra.FastestLapRank = f1Int(r.FastestLap.Rank)
		}
		items = append(items, Item{
			ID:        race.Season + "-" + race.Round + "-" + r.Driver.DriverID,
			Title:     fmt.Sprintf("P%d. %s (%s)", pos, name, r.Constructor.Name),
			Text:      text,
			HTML:      b.String(),
			URL:       link,
			Images:    []string{},
			CreatedAt: raceAt.UTC(),
			Extra:     extra,
		})
	}
	return &Feed{
		UID:         race.Season + "/" + race.Round,
		ScreenName:  race.RaceName,
		Description: fmt.Sprintf("Race classification for the %s (%s round %s, %s). Data: Jolpica, CC BY-NC-SA 4.0.", race.RaceName, race.Season, race.Round, race.Circuit.CircuitName),
		FetchedAt:   e.FetchedAt.UTC(),
		Cached:      cached,
		Degraded:    degraded,
		TitleText:   fmt.Sprintf("F1 Results — %s (%s R%s)", race.RaceName, race.Season, race.Round),
		LinkText:    raceURL,
		TTL:         int(f1ResultsTTL.Minutes()),
		Language:    "en",
		Items:       items,
	}
}

// f1StandingsFeed maps one championship table onto the unified feed model.
func f1StandingsFeed(e cachedList[f1StandingRow], kind string, limit int, cached, degraded bool) *Feed {
	label := "Driver"
	if kind == "constructor" {
		label = "Constructor"
	}
	if len(e.Items) == 0 {
		return &Feed{Items: []Item{}, Cached: cached, Degraded: degraded, TitleText: "F1 " + label + " Standings", TTL: int(f1StandingsTTL.Minutes())}
	}
	season, round := e.Items[0].Season, e.Items[0].Round
	n := min(limit, len(e.Items))
	items := make([]Item, 0, n)
	for _, row := range e.Items[:n] {
		r := row.Row
		link := safeURLString(r.URL)
		if link == "" {
			continue
		}
		pos := f1Int(r.Position)
		points := f1Float(r.Points)
		wins := f1Int(r.Wins)
		title := fmt.Sprintf("P%d. %s — %s pts", pos, r.Name, f1PointsText(points))
		textParts := []string{fmt.Sprintf("P%d %s", pos, r.Name)}
		if len(r.Constructors) > 0 {
			textParts[0] += " (" + strings.Join(r.Constructors, ", ") + ")"
		}
		textParts = append(textParts, f1PointsText(points)+" pts, "+strconv.Itoa(wins)+" wins")
		if r.Nationality != "" {
			textParts = append(textParts, r.Nationality)
		}
		var b strings.Builder
		b.WriteString("<p><strong>P" + strconv.Itoa(pos) + ". " + EscapeXML(r.Name) + "</strong></p>")
		b.WriteString("<p>" + EscapeXML(f1PointsText(points)+" pts · "+strconv.Itoa(wins)+" wins") + "</p>")
		var meta []string
		if len(r.Constructors) > 0 {
			meta = append(meta, strings.Join(r.Constructors, ", "))
		}
		if r.Nationality != "" {
			meta = append(meta, r.Nationality)
		}
		if len(meta) > 0 {
			b.WriteString("<p>" + EscapeXML(strings.Join(meta, " · ")) + "</p>")
		}
		b.WriteString(`<p><a href="` + EscapeXML(link) + `">Profile</a></p>`)
		items = append(items, Item{
			ID:        season + "-" + r.ID,
			Title:     title,
			Text:      strings.Join(textParts, " · "),
			HTML:      b.String(),
			URL:       link,
			Images:    []string{},
			CreatedAt: e.FetchedAt.UTC(),
			Extra: f1StandingExtra{
				Position:     pos,
				Points:       points,
				Wins:         wins,
				DriverCode:   r.Code,
				Constructors: r.Constructors,
				Nationality:  r.Nationality,
			},
		})
	}
	return &Feed{
		UID:         season + "/" + round,
		ScreenName:  label + " Standings",
		Description: fmt.Sprintf("Championship standings after round %s of the %s season. Snapshot: points update in place; readers are not re-notified. Data: Jolpica, CC BY-NC-SA 4.0.", round, season),
		FetchedAt:   e.FetchedAt.UTC(),
		Cached:      cached,
		Degraded:    degraded,
		TitleText:   fmt.Sprintf("F1 %s Standings (%s)", label, season),
		LinkText:    "https://www.formula1.com/en/results.html",
		TTL:         int(f1StandingsTTL.Minutes()),
		Language:    "en",
		Items:       items,
	}
}

// f1CalendarFeed maps one season schedule onto the unified feed model. The
// upstream round order is preserved: a calendar is a schedule, not a timeline.
func f1CalendarFeed(e cachedList[f1.Race], limit int, cached, degraded bool) *Feed {
	if len(e.Items) == 0 {
		return &Feed{Items: []Item{}, Cached: cached, Degraded: degraded, TitleText: "F1 Calendar", TTL: int(f1CalendarTTL.Minutes())}
	}
	season := e.Items[0].Season
	n := min(limit, len(e.Items))
	items := make([]Item, 0, n)
	for _, race := range e.Items[:n] {
		link := safeURLString(race.URL)
		if link == "" {
			continue
		}
		raceAt := parseF1DateTime(race.Date, race.Time)
		created := raceAt
		if created.IsZero() {
			created = e.FetchedAt
		}
		loc := race.Circuit.Location
		textParts := []string{}
		if loc.Locality != "" || loc.Country != "" {
			textParts = append(textParts, strings.TrimSpace(loc.Locality+", "+loc.Country))
		}
		if race.Circuit.CircuitName != "" {
			textParts = append(textParts, race.Circuit.CircuitName)
		}
		if !raceAt.IsZero() {
			textParts = append(textParts, "Race "+raceAt.Format("2006-01-02 15:04 UTC"))
		}
		sessions := f1Sessions(race)
		var b strings.Builder
		b.WriteString("<p><strong>R" + EscapeXML(race.Round) + ". " + EscapeXML(race.RaceName) + "</strong></p>")
		b.WriteString("<p>" + EscapeXML(race.Circuit.CircuitName) + " — " + EscapeXML(strings.TrimSpace(loc.Locality+", "+loc.Country)) + "</p>")
		if len(sessions) > 0 {
			var lines []string
			for _, s := range sessions {
				lines = append(lines, EscapeXML(s.label+": "+s.at.Format("2006-01-02 15:04 UTC")))
			}
			b.WriteString("<p>" + strings.Join(lines, "<br/>") + "</p>")
		}
		b.WriteString(`<p><a href="` + EscapeXML(link) + `">Race page</a></p>`)
		extraSessions := make(map[string]string, len(sessions))
		for _, s := range sessions {
			extraSessions[s.key] = s.at.Format(time.RFC3339)
		}
		items = append(items, Item{
			ID:        race.Season + "-" + race.Round,
			Title:     fmt.Sprintf("R%s. %s", race.Round, race.RaceName),
			Text:      strings.Join(textParts, " · "),
			HTML:      b.String(),
			URL:       link,
			Images:    []string{},
			CreatedAt: created.UTC(),
			Extra: f1CalendarExtra{
				Round:    f1Int(race.Round),
				Season:   race.Season,
				Circuit:  race.Circuit.CircuitName,
				Locality: loc.Locality,
				Country:  loc.Country,
				Sessions: extraSessions,
			},
		})
	}
	return &Feed{
		UID:         season,
		ScreenName:  "F1 Calendar",
		Description: fmt.Sprintf("%s Formula 1 season: %d rounds. Data: Jolpica, CC BY-NC-SA 4.0.", season, len(e.Items)),
		FetchedAt:   e.FetchedAt.UTC(),
		Cached:      cached,
		Degraded:    degraded,
		TitleText:   fmt.Sprintf("F1 Calendar (%s)", season),
		LinkText:    "https://www.formula1.com/en/racing.html",
		TTL:         int(f1CalendarTTL.Minutes()),
		Language:    "en",
		Items:       items,
	}
}

// f1Session is one labelled, parsed session of a race weekend.
type f1Session struct {
	key   string
	label string
	at    time.Time
}

// f1Sessions lists the weekend's sessions in chronological order of the
// weekend (practice, sprint qualifying, sprint, qualifying, race).
func f1Sessions(race f1.Race) []f1Session {
	defs := []struct {
		key   string
		label string
		s     *f1.Session
	}{
		{"fp1", "FP1", race.FirstPractice},
		{"fp2", "FP2", race.SecondPractice},
		{"fp3", "FP3", race.ThirdPractice},
		{"sprint_qualifying", "Sprint Qualifying", race.SprintQualifying},
		{"sprint", "Sprint", race.Sprint},
		{"qualifying", "Qualifying", race.Qualifying},
	}
	var out []f1Session
	for _, d := range defs {
		if d.s == nil {
			continue
		}
		if at := parseF1DateTime(d.s.Date, d.s.Time); !at.IsZero() {
			out = append(out, f1Session{key: d.key, label: d.label, at: at})
		}
	}
	if at := parseF1DateTime(race.Date, race.Time); !at.IsZero() {
		out = append(out, f1Session{key: "race", label: "Race", at: at})
	}
	return out
}

// parseF1DateTime combines an Ergast date ("2006-01-02") and UTC clock
// ("15:04:05Z"); an empty clock leaves the date at midnight UTC.
func parseF1DateTime(date, clock string) time.Time {
	date = strings.TrimSpace(date)
	if date == "" {
		return time.Time{}
	}
	clock = strings.TrimSpace(clock)
	if clock != "" {
		if t, err := time.Parse(time.RFC3339, date+"T"+clock); err == nil {
			return t.UTC()
		}
	}
	if t, err := time.Parse("2006-01-02", date); err == nil {
		return t.UTC()
	}
	return time.Time{}
}

// f1Int parses an Ergast numeric string; anything unparsable is zero.
func f1Int(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

// f1Float parses an Ergast points string; anything unparsable is zero.
func f1Float(s string) float64 {
	f, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return f
}

// f1PointsText renders points without a trailing ".0".
func f1PointsText(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// cleanF1NewsURL strips the utm_* tracking parameters Motorsport.com appends
// to every link; other parameters survive.
func cleanF1NewsURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	q := u.Query()
	for k := range q {
		if strings.HasPrefix(strings.ToLower(k), "utm_") {
			q.Del(k)
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// f1Error classifies a provider failure for the HTTP layer. The deadline is
// checked first so a timeout wrapped in ErrUpstream still reads as TIMEOUT.
func f1Error(err error, target string) error {
	if err == nil {
		return nil
	}
	var we *apperr.Error
	if errors.As(err, &we) {
		return err
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return &apperr.Error{Code: apperr.CodeTimeout, Message: "f1 feed timed out", Err: err}
	case errors.Is(err, f1.ErrRateLimited):
		return &apperr.Error{Code: apperr.CodeRateLimited, Message: "f1 rate limited", Err: err}
	case errors.Is(err, f1.ErrBlocked):
		return &apperr.Error{Code: apperr.CodeUpstreamBlocked, Message: "f1 upstream blocked", Err: err}
	case errors.Is(err, f1.ErrBadResponse), errors.Is(err, f1.ErrUpstream):
		return &apperr.Error{Code: apperr.CodeUpstreamUnavailable, Message: "f1 feed " + target + " is unavailable", Err: err}
	default:
		return &apperr.Error{Code: apperr.CodeNetwork, Message: err.Error(), Err: err}
	}
}
