// Package pornhub reads a public Pornhub model page.
//
// Pornhub publishes no RSS feed and no public channel API. A model page
// (/model/<slug>/videos, which redirects to /pornstar/<slug>) renders one page
// of video cards as HTML: every <li data-video-vkey="..."> carries the title,
// duration, view count, thumbnail and uploader. robots.txt allows
// "/model/*/videos*" and the page needs no account or API key.
//
// The cards carry no publish date, so items are dated with the fetch time;
// the page order (newest first) is preserved.
package pornhub

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// DefaultBaseURL is the public site. Tests point BaseURL at an httptest server.
const DefaultBaseURL = "https://www.pornhub.com"

const (
	// DefaultLimit is the number of videos returned when the caller is silent.
	DefaultLimit = 33
	// MaxLimit caps one read at three listing pages.
	MaxLimit = 99
	// pageSize is the number of cards the site renders per listing page.
	pageSize = 33

	userAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/139.0.0.0 Safari/537.36"
)

// Errors callers map onto HTTP responses.
var (
	// ErrInvalidModel means the slug is malformed.
	ErrInvalidModel = errors.New("invalid pornhub model")
	// ErrModelNotFound means the model page returned 404.
	ErrModelNotFound = errors.New("pornhub model not found")
	// ErrUnexpectedPage means the response was not a listing page.
	ErrUnexpectedPage = errors.New("pornhub returned a page without videos")
	// ErrRateLimited means the site asked us to slow down.
	ErrRateLimited = errors.New("pornhub rate limited")
	// ErrBlocked means the edge refused the request (login or age wall).
	ErrBlocked = errors.New("pornhub blocked the request")
	// ErrUpstream means the site answered with an unusable status.
	ErrUpstream = errors.New("pornhub upstream unavailable")
)

// Config tunes a Client.
type Config struct {
	BaseURL   string
	Timeout   time.Duration
	UserAgent string
}

// Client reads public Pornhub model pages. It is safe for concurrent use.
type Client struct {
	base string
	ua   string
	http *http.Client
	now  func() time.Time
}

// New builds a Client with production defaults.
func New(cfg Config) *Client {
	if cfg.BaseURL == "" {
		cfg.BaseURL = DefaultBaseURL
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 20 * time.Second
	}
	if cfg.UserAgent == "" {
		cfg.UserAgent = userAgent
	}
	return &Client{
		base: strings.TrimRight(cfg.BaseURL, "/"),
		ua:   cfg.UserAgent,
		// The site's edge answers TLS 1.2 handshakes from Go with a 403
		// "Down for maintenance" page while curl (TLS 1.3) gets the listing,
		// so pin TLS 1.3 for this provider.
		http: &http.Client{
			Timeout: cfg.Timeout,
			Transport: &http.Transport{
				Proxy:           http.ProxyFromEnvironment,
				TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13},
			},
		},
		now: time.Now,
	}
}

// Video is one card from the listing.
type Video struct {
	ID        string
	Title     string
	URL       string
	Thumbnail string
	Author    string
	Duration  time.Duration
	Views     int64
}

// Result is one model read.
type Result struct {
	// Slug is the requested model slug.
	Slug      string
	Model     string
	FetchedAt time.Time
	Videos    []Video
}

var (
	modelRE    = regexp.MustCompile(`^[a-z0-9_-]{1,64}$`)
	cardRE     = regexp.MustCompile(`(?s)<li[^>]*data-video-vkey="([0-9a-z]+)"[^>]*>(.*?)</li>`)
	titleRE    = regexp.MustCompile(`title="([^"]*)"`)
	durationRE = regexp.MustCompile(`(?s)<var class="duration">\s*([^<]+?)\s*</var>`)
	viewsRE    = regexp.MustCompile(`(?s)<span class="views">\s*<var>\s*([^<]+?)\s*</var>`)
	thumbRE    = regexp.MustCompile(`data-image="([^"]+)"`)
	uploaderRE = regexp.MustCompile(`href="/model/[^"]*"[^>]*>([^<]+)</a>`)
	nameRE     = regexp.MustCompile(`(?s)<h1[^>]*itemprop="name"[^>]*>(.*?)</h1>`)
	tagRE      = regexp.MustCompile(`<[^>]+>`)
)

// ParseModel accepts a slug, a model URL (/model/<slug>/videos) or a pornstar
// URL (/pornstar/<slug>) and returns the slug.
func ParseModel(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "@")
	if s == "" {
		return "", ErrInvalidModel
	}
	if strings.Contains(s, "://") || strings.HasPrefix(strings.ToLower(s), "www.") {
		if !strings.Contains(s, "://") {
			s = "https://" + s
		}
		u, err := url.Parse(s)
		if err != nil {
			return "", ErrInvalidModel
		}
		s = u.Path
	}
	s = strings.Trim(s, "/")
	for _, prefix := range []string{"model/", "models/", "pornstar/", "pornstars/"} {
		s = strings.TrimPrefix(s, prefix)
	}
	if i := strings.IndexByte(s, '/'); i >= 0 {
		s = s[:i]
	}
	s = strings.ToLower(strings.TrimSpace(s))
	if !modelRE.MatchString(s) {
		return "", ErrInvalidModel
	}
	return s, nil
}

// Model reads up to limit videos from one model page, newest first.
func (c *Client) Model(ctx context.Context, model string, limit int) (*Result, error) {
	model, err := ParseModel(model)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = DefaultLimit
	}
	if limit > MaxLimit {
		limit = MaxLimit
	}
	pages := (limit + pageSize - 1) / pageSize
	if pages < 1 {
		pages = 1
	}
	res := &Result{Slug: model, Model: model, FetchedAt: c.now().UTC()}
	seen := make(map[string]struct{}, limit)
	for page := 1; page <= pages; page++ {
		body, err := c.page(ctx, model, page)
		if err != nil {
			return nil, err
		}
		if page == 1 {
			if name := parseName(body); name != "" {
				res.Model = name
			}
		}
		cards := parseCards(body)
		if len(cards) == 0 {
			if page == 1 && isListingPage(body) {
				return res, nil
			}
			break
		}
		added := 0
		for _, v := range cards {
			if _, ok := seen[v.ID]; ok {
				continue
			}
			seen[v.ID] = struct{}{}
			res.Videos = append(res.Videos, v)
			added++
			if len(res.Videos) >= limit {
				break
			}
		}
		// An out-of-range page repeats the last page; no new ids means the
		// listing has ended.
		if added == 0 || len(res.Videos) >= limit {
			break
		}
	}
	if len(res.Videos) == 0 {
		return nil, ErrUnexpectedPage
	}
	return res, nil
}

// page fetches one listing page (1-based).
func (c *Client) page(ctx context.Context, model string, page int) (string, error) {
	u := c.base + "/model/" + url.PathEscape(model) + "/videos"
	if page > 1 {
		u += "?page=" + strconv.Itoa(page)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return "", err
	}
	switch {
	case resp.StatusCode == http.StatusOK:
	case resp.StatusCode == http.StatusNotFound:
		return "", ErrModelNotFound
	case resp.StatusCode == http.StatusTooManyRequests:
		return "", ErrRateLimited
	case resp.StatusCode == http.StatusForbidden, resp.StatusCode == http.StatusUnauthorized:
		return "", ErrBlocked
	case resp.StatusCode >= 500:
		return "", ErrUpstream
	default:
		return "", fmt.Errorf("%w: HTTP %d", ErrUpstream, resp.StatusCode)
	}
	if resp.Request != nil && resp.Request.URL != nil {
		final := resp.Request.URL.Path
		if strings.Contains(final, "login") {
			return "", ErrBlocked
		}
		// An unknown slug is not a 404: the site redirects to the
		// "Top Trending Pornstars" page and renders its videos, which would
		// otherwise be published under the requested name.
		if !matchesModelPath(final, model) {
			return "", ErrModelNotFound
		}
	}
	return string(body), nil
}

// matchesModelPath reports whether the final URL still addresses the requested
// model (/model/<slug>... or /pornstar/<slug>).
func matchesModelPath(path, slug string) bool {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	return len(parts) >= 2 && (parts[0] == "model" || parts[0] == "pornstar") && strings.EqualFold(parts[1], slug)
}

func parseCards(body string) []Video {
	matches := cardRE.FindAllStringSubmatch(body, -1)
	out := make([]Video, 0, len(matches))
	for _, m := range matches {
		vkey := m[1]
		card := m[2]
		title := ""
		if t := titleRE.FindStringSubmatch(card); t != nil {
			title = strings.TrimSpace(html.UnescapeString(t[1]))
		}
		if title == "" {
			continue
		}
		video := Video{
			ID:    vkey,
			Title: title,
			URL:   "https://www.pornhub.com/view_video.php?viewkey=" + vkey,
		}
		if t := durationRE.FindStringSubmatch(card); t != nil {
			video.Duration = parseDuration(t[1])
		}
		if t := viewsRE.FindStringSubmatch(card); t != nil {
			video.Views = parseViews(t[1])
		}
		if t := thumbRE.FindStringSubmatch(card); t != nil {
			video.Thumbnail = html.UnescapeString(t[1])
		}
		if t := uploaderRE.FindStringSubmatch(card); t != nil {
			video.Author = strings.TrimSpace(html.UnescapeString(t[1]))
		}
		out = append(out, video)
	}
	return out
}

func parseName(body string) string {
	m := nameRE.FindStringSubmatch(body)
	if m == nil {
		return ""
	}
	name := tagRE.ReplaceAllString(m[1], " ")
	name = strings.Join(strings.Fields(html.UnescapeString(name)), " ")
	if len(name) > 120 {
		name = name[:120]
	}
	return name
}

// isListingPage reports whether an empty page is a real "no videos" state
// rather than a login or age wall.
func isListingPage(body string) bool {
	lower := strings.ToLower(body)
	for _, marker := range []string{"no videos", "noresults", "there are no videos", "hasn't uploaded"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// parseDuration reads "31:20" or "1:02:03".
func parseDuration(raw string) time.Duration {
	parts := strings.Split(strings.TrimSpace(raw), ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0
	}
	total := 0
	for _, p := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || n < 0 {
			return 0
		}
		total = total*60 + n
	}
	return time.Duration(total) * time.Second
}

// parseViews reads "232K", "1.2M" or "1,234".
func parseViews(raw string) int64 {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimSuffix(s, "views")
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, ",", "")
	mult := 1.0
	switch {
	case strings.HasSuffix(s, "k"):
		mult, s = 1e3, strings.TrimSuffix(s, "k")
	case strings.HasSuffix(s, "m"):
		mult, s = 1e6, strings.TrimSuffix(s, "m")
	case strings.HasSuffix(s, "b"):
		mult, s = 1e9, strings.TrimSuffix(s, "b")
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || f < 0 {
		return 0
	}
	return int64(f * mult)
}
