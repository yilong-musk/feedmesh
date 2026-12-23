// Package letterboxd reads public member feeds and film metadata.
package letterboxd

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// DefaultBaseURL is Letterboxd's public origin.
const DefaultBaseURL = "https://letterboxd.com"

// Feed bounds. One RSS page carries at most 100 entries and there is no way to
// ask for more, so 100 is both the default read width and the ceiling.
const (
	// DefaultLimit is the number of entries returned when the caller is silent.
	DefaultLimit = 20
	// MaxLimit is one full RSS page.
	MaxLimit = 100
)

// userAgent is a desktop browser string: the RSS endpoint is served to feed
// readers too, but a browser UA keeps the request indistinguishable from an
// ordinary subscription.
const userAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36"

// Provider errors.
var (
	// ErrInvalidUser reports an invalid member handle or film slug.
	ErrInvalidUser = errors.New("letterboxd: invalid user")
	// ErrUserNotFound reports a 404 from a member feed or film page.
	ErrUserNotFound = errors.New("letterboxd: user not found")
	// ErrBlocked reports a Cloudflare challenge instead of the feed.
	ErrBlocked = errors.New("letterboxd: blocked by cloudflare")
	// ErrRateLimited reports a 429 from the upstream.
	ErrRateLimited = errors.New("letterboxd: rate limited")
	// ErrBadFeed reports a document that is not the expected feed or film page.
	ErrBadFeed = errors.New("letterboxd: unexpected feed")
	// ErrUpstream reports a 5xx or a transport failure.
	ErrUpstream = errors.New("letterboxd: upstream error")
)

// Config carries the client's endpoint and deadline.
type Config struct {
	// BaseURL overrides Letterboxd's origin; tests point it at a local server.
	BaseURL string
	// Timeout bounds one request. Zero keeps the caller's context deadline.
	Timeout time.Duration
}

// Client reads public Letterboxd feeds and film pages.
type Client struct {
	baseURL string
	http    *http.Client
	gate    chan struct{}
	// A film-page challenge need not block member RSS. Rate limits apply site-wide.
	filmBlockedUntil time.Time
	blockedUntil     time.Time
	blockErr         error
}

// New builds a client. A nil-safe zero Config uses the public origin.
func New(cfg Config) *Client {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = DefaultBaseURL
	}
	return &Client{
		baseURL: base,
		gate:    make(chan struct{}, 1),
		http:    &http.Client{Timeout: cfg.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

// Entry is one item of a member feed: a review, a watch or a list.
type Entry struct {
	// ID is the RSS guid, stable across reads.
	ID string
	// Kind is review, watch, list or entry when the guid carries no kind.
	Kind string
	// Title is the raw RSS title: the film name and stars, or the list name.
	Title string
	// URL points at the member's page for this entry.
	URL string
	// FilmTitle and FilmYear are empty for list entries.
	FilmTitle string
	FilmYear  int
	// Rating is the member's score in half stars; zero means unrated.
	Rating float64
	// Liked and Rewatch mirror Letterboxd's Yes/No flags.
	Liked   bool
	Rewatch bool
	// WatchedDate is the diary date; zero for lists.
	WatchedDate time.Time
	// MovieID is the TMDB movie ID.
	MovieID string
	// DescriptionHTML is the review body, or the list description, as served.
	DescriptionHTML string
	// Published is the feed's publication time.
	Published time.Time
	// Author is the member handle echoed by the feed.
	Author string
}

// Result is one member feed read.
type Result struct {
	// User is the normalised handle.
	User string
	// Title is the channel title.
	Title string
	// Link is the member profile URL.
	Link string
	// FetchedAt is when the upstream read finished.
	FetchedAt time.Time
	// Entries preserve the feed's own order, newest first.
	Entries []Entry
}

// NormalizeUser validates a Letterboxd handle. Handles are letters, digits,
// underscores and hyphens, at most 30 characters.
func NormalizeUser(raw string) (string, error) {
	u := strings.TrimSpace(raw)
	u = strings.TrimPrefix(u, "@")
	if u == "" || len(u) > 30 {
		return "", ErrInvalidUser
	}
	for _, r := range u {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '_', r == '-':
		default:
			return "", ErrInvalidUser
		}
	}
	return u, nil
}

// Feed reads one member's public RSS feed.
func (c *Client) Feed(ctx context.Context, user string, limit int) (*Result, error) {
	handle, err := NormalizeUser(user)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > MaxLimit {
		limit = MaxLimit
	}
	body, err := c.get(ctx, "/"+handle+"/rss/", "application/rss+xml, application/xml;q=0.9, */*;q=0.8")
	if err != nil {
		return nil, err
	}
	res, err := parseFeed(handle, body)
	if err != nil {
		return nil, err
	}
	// Keep the contract: never return more than one page.
	if len(res.Entries) > limit {
		res.Entries = res.Entries[:limit]
	}
	return res, nil
}

func (c *Client) get(ctx context.Context, path, accept string) ([]byte, error) {
	select {
	case c.gate <- struct{}{}:
		defer func() { <-c.gate }()
	case <-ctx.Done():
		return nil, fmt.Errorf("%w: %w", ErrUpstream, ctx.Err())
	}
	if accept == "text/html" && time.Now().Before(c.filmBlockedUntil) {
		return nil, ErrBlocked
	}
	if time.Now().Before(c.blockedUntil) {
		return nil, c.blockErr
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUpstream, err)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", accept)
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUpstream, err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotFound:
		return nil, ErrUserNotFound
	case http.StatusForbidden:
		return nil, c.block(accept, ErrBlocked)
	case http.StatusTooManyRequests:
		return nil, c.block(accept, ErrRateLimited)
	case http.StatusOK:
		if strings.EqualFold(resp.Header.Get("Cf-Mitigated"), "challenge") {
			return nil, c.block(accept, ErrBlocked)
		}
	default:
		return nil, fmt.Errorf("%w: status %d", ErrUpstream, resp.StatusCode)
	}
	const maxBody = 4 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUpstream, err)
	}
	if len(body) > maxBody {
		return nil, ErrBadFeed
	}
	if bytes.Contains(body, []byte("<title>Just a moment...</title>")) || bytes.Contains(body, []byte("window._cf_chl_opt")) {
		return nil, c.block(accept, ErrBlocked)
	}
	return body, nil
}

func (c *Client) block(accept string, err error) error {
	until := time.Now().Add(time.Minute)
	if err == ErrBlocked && accept == "text/html" {
		c.filmBlockedUntil = until
	} else {
		c.blockedUntil, c.blockErr = until, err
	}
	return err
}

// rssDoc is the subset of the Letterboxd document this client reads. The
// vendor fields carry the letterboxd: namespace; encoding/xml matches a bare
// local name regardless of namespace, so the tags stay unprefixed.
type rssDoc struct {
	Channel struct {
		Title string    `xml:"title"`
		Link  string    `xml:"link"`
		Items []rssItem `xml:"item"`
	} `xml:"channel"`
}

type rssItem struct {
	Title        string `xml:"title"`
	Link         string `xml:"link"`
	GUID         string `xml:"guid"`
	PubDate      string `xml:"pubDate"`
	WatchedDate  string `xml:"watchedDate"`
	Rewatch      string `xml:"rewatch"`
	FilmTitle    string `xml:"filmTitle"`
	FilmYear     string `xml:"filmYear"`
	MemberRating string `xml:"memberRating"`
	MemberLike   string `xml:"memberLike"`
	MovieID      string `xml:"movieId"`
	Description  string `xml:"description"`
	Creator      string `xml:"creator"`
}

// parseFeed maps one RSS document onto the provider model.
func parseFeed(user string, body []byte) (*Result, error) {
	var doc rssDoc
	if err := xml.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadFeed, err)
	}
	if strings.TrimSpace(doc.Channel.Title) == "" && len(doc.Channel.Items) == 0 {
		return nil, ErrBadFeed
	}
	res := &Result{
		User:      user,
		Title:     strings.TrimSpace(doc.Channel.Title),
		Link:      safeURL(strings.TrimSpace(doc.Channel.Link)),
		FetchedAt: time.Now().UTC(),
		Entries:   make([]Entry, 0, len(doc.Channel.Items)),
	}
	for _, it := range doc.Channel.Items {
		link := safeURL(strings.TrimSpace(it.Link))
		if link == "" {
			continue
		}
		guid := strings.TrimSpace(it.GUID)
		kind := kindOf(guid)
		year, _ := strconv.Atoi(strings.TrimSpace(it.FilmYear))
		rating, _ := strconv.ParseFloat(strings.TrimSpace(it.MemberRating), 64)
		res.Entries = append(res.Entries, Entry{
			ID:              guid,
			Kind:            kind,
			Title:           strings.TrimSpace(it.Title),
			URL:             link,
			FilmTitle:       strings.TrimSpace(it.FilmTitle),
			FilmYear:        year,
			Rating:          rating,
			Liked:           strings.EqualFold(strings.TrimSpace(it.MemberLike), "yes"),
			Rewatch:         strings.EqualFold(strings.TrimSpace(it.Rewatch), "yes"),
			WatchedDate:     parseDate(it.WatchedDate),
			MovieID:         strings.TrimSpace(it.MovieID),
			DescriptionHTML: strings.TrimSpace(it.Description),
			Published:       parsePubDate(it.PubDate),
			Author:          strings.TrimSpace(it.Creator),
		})
	}
	return res, nil
}

// kindOf extracts the entry kind from the guid: letterboxd-review-…,
// letterboxd-watch-… and letterboxd-list-… are the three shapes the feed
// carries.
func kindOf(guid string) string {
	const prefix = "letterboxd-"
	if !strings.HasPrefix(guid, prefix) {
		return "entry"
	}
	rest := strings.TrimPrefix(guid, prefix)
	if i := strings.IndexByte(rest, '-'); i > 0 {
		return rest[:i]
	}
	return "entry"
}

// parsePubDate accepts the RFC 1123 variant Letterboxd serves.
func parsePubDate(s string) time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC1123Z, time.RFC1123, "Mon, 2 Jan 2006 15:04:05 -0700"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

// parseDate reads a diary date, which is a bare calendar day.
func parseDate(s string) time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// safeURL keeps only absolute http(s) links.
func safeURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://") {
		return raw
	}
	return ""
}
