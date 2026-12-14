// Package rottentomatoes reads a title's public scorecard from
// rottentomatoes.com.
//
// The site serves title pages server-side and answers plain HTTP requests
// without a cookie or browser, but its review API (/napi/rtcf/v1/...) answers
// 401 to anonymous clients, so reviews are not available. What the page does
// carry is the Tomatometer, the Popcornmeter and the review counts; this
// package reads exactly that.
package rottentomatoes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// DefaultBaseURL is Rotten Tomatoes' public origin.
const DefaultBaseURL = "https://www.rottentomatoes.com"

// userAgent is a desktop browser string.
const userAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36"

// Provider errors.
var (
	// ErrInvalidKind reports a media type other than movie or tv.
	ErrInvalidKind = errors.New("rottentomatoes: invalid media type")
	// ErrInvalidSlug reports a slug that cannot be a title page.
	ErrInvalidSlug = errors.New("rottentomatoes: invalid slug")
	// ErrNotFound reports a missing title.
	ErrNotFound = errors.New("rottentomatoes: title not found")
	// ErrBlocked reports a 403.
	ErrBlocked = errors.New("rottentomatoes: blocked")
	// ErrRateLimited reports a 429.
	ErrRateLimited = errors.New("rottentomatoes: rate limited")
	// ErrBadPage reports a page without the expected scorecard.
	ErrBadPage = errors.New("rottentomatoes: unexpected page")
	// ErrUpstream reports a 5xx or a transport failure.
	ErrUpstream = errors.New("rottentomatoes: upstream error")
)

var (
	titleRe    = regexp.MustCompile(`(?is)<title>\s*(.*?)\s*\|\s*Rotten Tomatoes\s*</title>`)
	criticsRe  = regexp.MustCompile(`(?is)slot="critics-score"(?:\s[^>]*)?>\s*(\d+)%`)
	audienceRe = regexp.MustCompile(`(?is)slot="audience-score"(?:\s[^>]*)?>\s*(\d+)%`)
	reviewsRe  = regexp.MustCompile(`([0-9][0-9,]*) Reviews`)
	ratingsRe  = regexp.MustCompile(`([0-9][0-9,]*\+?) (?:Verified )?Ratings`)
	posterRe   = regexp.MustCompile(`(?is)<meta property="og:image" content="([^"]+)"`)

	// The main scorecard is one <media-scorecard> element. Recommendation
	// cards further down the page reuse the same critics-score and
	// audience-score slots at smaller sizes, so every score read has to stay
	// inside this block.
	scorecardBlockRe = regexp.MustCompile(`(?is)<media-scorecard(?:\s[^>]*)?>(.*?)</media-scorecard\s*>`)
	// The page also ships the same main scorecard as JSON, which states the
	// review count without any markup ambiguity.
	scorecardJSONRe = regexp.MustCompile(`(?is)<script[^>]*id="media-scorecard-json"[^>]*>(.*?)</script>`)
	percentRe       = regexp.MustCompile(`^\s*(\d{1,3})%\s*$`)
	bandedCountRe   = regexp.MustCompile(`^\s*([0-9][0-9,]*\+?)`)
)

// mediaScorecardJSON is the subset of media-scorecard-json this provider needs.
type mediaScorecardJSON struct {
	CriticsScore struct {
		ScorePercent string `json:"scorePercent"`
		ReviewCount  int    `json:"reviewCount"`
	} `json:"criticsScore"`
	AudienceScore struct {
		ScorePercent      string `json:"scorePercent"`
		BandedRatingCount string `json:"bandedRatingCount"`
	} `json:"audienceScore"`
}

// Kind is the media type of a title.
type Kind string

// Supported media types.
const (
	KindMovie Kind = "movie"
	KindTV    Kind = "tv"
)

// Config carries the client's endpoint and deadline.
type Config struct {
	// BaseURL overrides Rotten Tomatoes' origin; tests point it at a local server.
	BaseURL string
	// Timeout bounds one request.
	Timeout time.Duration
}

// Client reads title pages.
type Client struct {
	baseURL string
	http    *http.Client
}

// New builds a client.
func New(cfg Config) *Client {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = DefaultBaseURL
	}
	return &Client{baseURL: base, http: &http.Client{Timeout: cfg.Timeout}}
}

// Scorecard is the public score summary of one title.
type Scorecard struct {
	// Title is the page title without the site suffix.
	Title string
	Slug  string
	Kind  Kind
	// Tomatometer and Popcornmeter are percentages; zero means unrated.
	Tomatometer  int
	Popcornmeter int
	// CriticReviews is the number of critic reviews behind the Tomatometer.
	CriticReviews int
	// AudienceRatings is the raw audience count ("25,000+"), which the page
	// only offers as text.
	AudienceRatings string
	PosterURL       string
	FetchedAt       time.Time
}

// NormalizeKind validates a media type.
func NormalizeKind(raw string) (Kind, error) {
	switch Kind(strings.ToLower(strings.TrimSpace(raw))) {
	case KindMovie:
		return KindMovie, nil
	case KindTV:
		return KindTV, nil
	default:
		return "", ErrInvalidKind
	}
}

// NormalizeSlug validates a title slug. Rotten Tomatoes slugs use lower-case
// letters, digits and underscores (oppenheimer_2023, the_bear).
func NormalizeSlug(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" || len(s) > 120 {
		return "", ErrInvalidSlug
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= '0' && r <= '9':
		case r == '_', r == '-':
		default:
			return "", ErrInvalidSlug
		}
	}
	return s, nil
}

// pathPrefix is the URL segment of one kind.
func (k Kind) pathPrefix() string {
	if k == KindTV {
		return "tv"
	}
	return "m"
}

// Scorecard reads one title page and parses its scores.
func (c *Client) Scorecard(ctx context.Context, kind Kind, slug string) (*Scorecard, error) {
	if _, err := NormalizeKind(string(kind)); err != nil {
		return nil, err
	}
	slug, err := NormalizeSlug(slug)
	if err != nil {
		return nil, err
	}
	url := c.baseURL + "/" + kind.pathPrefix() + "/" + slug

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, ErrNotFound
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, ErrRateLimited
	case resp.StatusCode == http.StatusForbidden:
		return nil, ErrBlocked
	case resp.StatusCode >= 500:
		return nil, fmt.Errorf("%w: status %d", ErrUpstream, resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("%w: status %d", ErrUpstream, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	return parsePage(kind, slug, string(body))
}

// parsePage extracts the scorecard from one title page.
func parsePage(kind Kind, slug, html string) (*Scorecard, error) {
	m := titleRe.FindStringSubmatch(html)
	if len(m) != 2 || strings.TrimSpace(m[1]) == "" {
		return nil, ErrBadPage
	}
	card := &Scorecard{
		Title:     strings.TrimSpace(m[1]),
		Slug:      slug,
		Kind:      kind,
		FetchedAt: time.Now().UTC(),
	}
	if sc, ok := parseScorecardJSON(html); ok {
		card.Tomatometer = parsePercent(sc.CriticsScore.ScorePercent)
		card.CriticReviews = sc.CriticsScore.ReviewCount
		card.Popcornmeter = parsePercent(sc.AudienceScore.ScorePercent)
		card.AudienceRatings = parseBandedCount(sc.AudienceScore.BandedRatingCount)
	} else if m := scorecardBlockRe.FindStringSubmatch(html); len(m) == 2 {
		block := m[1]
		if m := criticsRe.FindStringSubmatch(block); len(m) == 2 {
			card.Tomatometer, _ = strconv.Atoi(m[1])
		}
		if m := audienceRe.FindStringSubmatch(block); len(m) == 2 {
			card.Popcornmeter, _ = strconv.Atoi(m[1])
		}
		if m := reviewsRe.FindStringSubmatch(block); len(m) == 2 {
			card.CriticReviews = atoiCount(m[1])
		}
		if m := ratingsRe.FindStringSubmatch(block); len(m) == 2 {
			card.AudienceRatings = strings.TrimSpace(m[1])
		}
	}
	// A percentage without reviews or ratings behind it is not this title's
	// score: unrated titles still render recommendation cards that carry the
	// same score slots, and those percentages belong to other films. Drop
	// them rather than reporting a foreign score as the title's own.
	if card.CriticReviews == 0 {
		card.Tomatometer = 0
	}
	if audienceCount(card.AudienceRatings) == 0 {
		card.Popcornmeter = 0
	}
	if m := posterRe.FindStringSubmatch(html); len(m) == 2 {
		card.PosterURL = safeURL(strings.TrimSpace(m[1]))
	}
	return card, nil
}

// parseScorecardJSON reads the embedded media-scorecard-json block.
func parseScorecardJSON(html string) (*mediaScorecardJSON, bool) {
	m := scorecardJSONRe.FindStringSubmatch(html)
	if len(m) != 2 {
		return nil, false
	}
	var sc mediaScorecardJSON
	if err := json.Unmarshal([]byte(m[1]), &sc); err != nil {
		return nil, false
	}
	if sc.CriticsScore.ScorePercent == "" && sc.CriticsScore.ReviewCount == 0 &&
		sc.AudienceScore.ScorePercent == "" && sc.AudienceScore.BandedRatingCount == "" {
		return nil, false
	}
	return &sc, true
}

// parsePercent turns "93%" into 93; anything else is unrated.
func parsePercent(raw string) int {
	m := percentRe.FindStringSubmatch(raw)
	if len(m) != 2 {
		return 0
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n < 0 || n > 100 {
		return 0
	}
	return n
}

// parseBandedCount turns "10,000+ Verified Ratings" into "10,000+".
func parseBandedCount(raw string) string {
	m := bandedCountRe.FindStringSubmatch(raw)
	if len(m) != 2 {
		return ""
	}
	return m[1]
}

// audienceCount is the number a banded audience count starts with.
func audienceCount(raw string) int {
	banded := parseBandedCount(raw)
	banded = strings.TrimSuffix(banded, "+")
	n, _ := strconv.Atoi(strings.ReplaceAll(banded, ",", ""))
	return n
}

// AudienceCount is the numeric head of a banded audience count
// ("25,000+ Verified Ratings" reports 25000).
func AudienceCount(raw string) int { return audienceCount(raw) }

// atoiCount parses "25,000" into 25000.
func atoiCount(s string) int {
	n, _ := strconv.Atoi(strings.ReplaceAll(s, ",", ""))
	return n
}

// safeURL keeps only absolute http(s) links.
func safeURL(raw string) string {
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://") {
		return raw
	}
	return ""
}
