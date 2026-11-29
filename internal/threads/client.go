// Package threads reads a public Threads profile page.
//
// Threads does not publish an RSS feed. A document navigation (the sec-fetch
// headers a browser sends when opening a page) embeds the recent posts as JSON
// inside script tags. The same URL without those headers is an empty shell.
// There is no anonymous pagination; the page only carries the posts it embeds.
package threads

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/yilong-musk/feedmesh/internal/upstream"
)

// DefaultBaseURL is the public site. Tests point BaseURL at an httptest server.
const DefaultBaseURL = "https://www.threads.com"

const (
	// DefaultLimit is the number of posts returned when the caller is silent.
	DefaultLimit = 10
	// MaxLimit is the widest slice returned. The profile page embeds only the
	// recent posts and does not page, so a larger request cannot reach older ones.
	MaxLimit = 20

	userAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/139.0.0.0 Safari/537.36"
)

// Errors callers map onto HTTP responses.
var (
	// ErrInvalidUser means the handle is malformed.
	ErrInvalidUser = errors.New("invalid threads user")
	// ErrUserNotFound means the profile redirected to the login page.
	ErrUserNotFound = errors.New("threads user not found")
	// ErrUnexpectedPage means the document did not embed a timeline.
	ErrUnexpectedPage = errors.New("threads returned a page without posts")
	// ErrRateLimited means Threads asked us to slow down.
	ErrRateLimited = errors.New("threads rate limited")
	// ErrBlocked means the edge refused the request.
	ErrBlocked = errors.New("threads request blocked")
	// ErrUpstream means the endpoint answered with an unusable status.
	ErrUpstream = errors.New("threads upstream unavailable")
)

// Config tunes a Client.
type Config struct {
	BaseURL   string
	Timeout   time.Duration
	UserAgent string
}

// Client reads public Threads profiles. It is safe for concurrent use.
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
		http: &http.Client{Timeout: cfg.Timeout},
		now:  time.Now,
	}
}

// Post is one embedded status.
type Post struct {
	ID        string
	Author    string
	Username  string
	Text      string
	URL       string
	Images    []string
	Video     string
	Published time.Time
	Likes     int64
}

// Result is one profile read.
type Result struct {
	Username  string
	FullName  string
	Biography string
	Link      string
	FetchedAt time.Time
	Posts     []Post
}

var userRE = regexp.MustCompile(`^[A-Za-z0-9._]{1,30}$`)

// ParseUser accepts a handle, an @handle, or a profile URL.
func ParseUser(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "https://")
	s = strings.TrimPrefix(s, "http://")
	s = strings.TrimPrefix(s, "www.")
	for _, host := range []string{"threads.com/", "threads.net/"} {
		s = strings.TrimPrefix(s, host)
	}
	s = strings.Trim(s, "/")
	if i := strings.IndexByte(s, '/'); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimPrefix(s, "@")
	s = strings.ToLower(s)
	if !userRE.MatchString(s) {
		return "", ErrInvalidUser
	}
	return s, nil
}

// Profile reads one public profile. limit only truncates the embedded posts.
func (c *Client) Profile(ctx context.Context, user string, limit int) (*Result, error) {
	user, err := ParseUser(user)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = DefaultLimit
	}
	if limit > MaxLimit {
		limit = MaxLimit
	}
	body, final, err := c.get(ctx, user)
	if err != nil {
		return nil, err
	}
	if strings.Contains(final, "/login") {
		return nil, ErrUserNotFound
	}
	posts, profile := parseDocument(body)
	if len(posts) == 0 && !strings.Contains(body, `"mediaData":{"edges":[]`) {
		return nil, ErrUnexpectedPage
	}
	res := &Result{
		Username:  user,
		FullName:  profile.fullName,
		Biography: profile.biography,
		Link:      "https://www.threads.com/@" + user,
		FetchedAt: c.now().UTC(),
		Posts:     make([]Post, 0, len(posts)),
	}
	if res.FullName == "" {
		res.FullName = profile.username
	}
	seen := map[string]struct{}{}
	for _, raw := range posts {
		post := decodePost(raw)
		if post.ID == "" || !strings.EqualFold(post.Username, user) {
			continue
		}
		if _, ok := seen[post.ID]; ok {
			continue
		}
		seen[post.ID] = struct{}{}
		if post.URL == "" {
			post.URL = "https://www.threads.com/@" + user + "/post/" + post.ID
		}
		res.Posts = append(res.Posts, post)
		if len(res.Posts) >= limit {
			break
		}
	}
	return res, nil
}

func (c *Client) get(ctx context.Context, user string) (string, string, error) {
	u := c.base + "/@" + url.PathEscape(user)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	req.Header.Set("Sec-Ch-Ua", `"Chromium";v="139", "Not;A=Brand";v="24", "Google Chrome";v="139"`)
	req.Header.Set("Sec-Ch-Ua-Mobile", "?0")
	req.Header.Set("Sec-Ch-Ua-Platform", `"macOS"`)
	req.Header.Set("Sec-Fetch-Dest", "document")
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	req.Header.Set("Sec-Fetch-Site", "none")
	req.Header.Set("Sec-Fetch-User", "?1")
	req.Header.Set("Upgrade-Insecure-Requests", "1")
	req.Header.Set("Referer", "https://www.threads.com/")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("threads request failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := upstream.ReadBody(resp.Body, 8<<20)
	if err != nil {
		return "", "", fmt.Errorf("threads read failed: %w", err)
	}
	final := ""
	if resp.Request != nil && resp.Request.URL != nil {
		final = resp.Request.URL.String()
	}
	if resp.StatusCode == http.StatusOK {
		return string(body), final, nil
	}
	switch resp.StatusCode {
	case http.StatusNotFound:
		return "", final, ErrUserNotFound
	case http.StatusTooManyRequests:
		return "", final, ErrRateLimited
	case http.StatusForbidden, http.StatusTeapot:
		return "", final, ErrBlocked
	default:
		return "", final, fmt.Errorf("%w: HTTP %d", ErrUpstream, resp.StatusCode)
	}
}

var scriptRE = regexp.MustCompile(`(?s)<script\b[^>]*\bdata-sjs\b[^>]*>(.*?)</script>`)

type profileInfo struct {
	username  string
	fullName  string
	biography string
}

func parseDocument(body string) ([]map[string]any, profileInfo) {
	var posts []map[string]any
	var profile profileInfo
	for _, m := range scriptRE.FindAllStringSubmatch(body, -1) {
		raw := m[1]
		if !strings.Contains(raw, "thread_items") && !strings.Contains(raw, "biography") {
			continue
		}
		var v any
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			continue
		}
		walk(v, &posts, &profile)
	}
	return posts, profile
}

func walk(v any, posts *[]map[string]any, profile *profileInfo) {
	switch n := v.(type) {
	case map[string]any:
		if items, ok := n["thread_items"].([]any); ok {
			for _, it := range items {
				if m, ok := it.(map[string]any); ok {
					if post, ok := m["post"].(map[string]any); ok {
						*posts = append(*posts, post)
					}
				}
			}
		}
		if profile.biography == "" {
			if bio, ok := n["biography"].(string); ok && bio != "" {
				profile.biography = bio
				profile.username, _ = n["username"].(string)
				profile.fullName, _ = n["full_name"].(string)
			}
		}
		for _, child := range n {
			walk(child, posts, profile)
		}
	case []any:
		for _, child := range n {
			walk(child, posts, profile)
		}
	}
}

func decodePost(p map[string]any) Post {
	post := Post{ID: str(p["code"])}
	if user, ok := p["user"].(map[string]any); ok {
		post.Username = str(user["username"])
		post.Author = str(user["full_name"])
	}
	if cap, ok := p["caption"].(map[string]any); ok {
		post.Text = str(cap["text"])
	}
	if quoted := quotedText(p); quoted != "" {
		if post.Text != "" {
			post.Text += "\n\n"
		}
		post.Text += quoted
	}
	post.URL = str(p["permalink"])
	post.Images = imagesOf(p)
	post.Video = videoOf(p)
	if ts, ok := num(p["taken_at"]); ok {
		post.Published = time.Unix(ts, 0).UTC()
	}
	if likes, ok := num(p["like_count"]); ok {
		post.Likes = likes
	}
	return post
}

func quotedText(p map[string]any) string {
	info, _ := p["text_post_app_info"].(map[string]any)
	share, _ := info["share_info"].(map[string]any)
	quoted, _ := share["quoted_post"].(map[string]any)
	if quoted == nil {
		return ""
	}
	cap, _ := quoted["caption"].(map[string]any)
	text := str(cap["text"])
	if text == "" {
		return ""
	}
	who := ""
	if user, ok := quoted["user"].(map[string]any); ok {
		who = str(user["username"])
	}
	if who != "" {
		return "Quoted @" + who + ": " + text
	}
	return "Quoted: " + text
}

func imagesOf(p map[string]any) []string {
	var out []string
	add := func(node map[string]any) {
		if u := bestImage(node["image_versions2"]); u != "" {
			out = append(out, u)
		}
	}
	if media, ok := p["carousel_media"].([]any); ok && len(media) > 0 {
		for _, item := range media {
			if m, ok := item.(map[string]any); ok {
				add(m)
			}
		}
		return dedupe(out)
	}
	add(p)
	return dedupe(out)
}

func bestImage(v any) string {
	node, _ := v.(map[string]any)
	cands, _ := node["candidates"].([]any)
	var best string
	var width int64
	for _, c := range cands {
		m, ok := c.(map[string]any)
		if !ok {
			continue
		}
		u := str(m["url"])
		if !strings.HasPrefix(u, "https://") {
			continue
		}
		w, _ := num(m["width"])
		if best == "" || w > width {
			best, width = u, w
		}
	}
	return best
}

func videoOf(p map[string]any) string {
	vers, _ := p["video_versions"].([]any)
	for _, v := range vers {
		m, ok := v.(map[string]any)
		if !ok {
			continue
		}
		if u := str(m["url"]); strings.HasPrefix(u, "https://") {
			return u
		}
	}
	return ""
}

func dedupe(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := map[string]struct{}{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

func str(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func num(v any) (int64, bool) {
	switch n := v.(type) {
	case float64:
		return int64(n), true
	case json.Number:
		i, err := n.Int64()
		return i, err == nil
	default:
		return 0, false
	}
}
