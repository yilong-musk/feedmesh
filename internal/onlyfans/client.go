// Package onlyfans reads anonymous creator timelines, never media files.
package onlyfans

import (
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/yilong-musk/feedmesh/internal/apperr"
)

const (
	BaseURL  = "https://onlyfans.com"
	MaxLimit = 50
	rulesURL = "https://raw.githubusercontent.com/rafa-9/dynamic-rules/main/rules.json"
)

var handle = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,63}$`)

func ParseUser(raw string) (string, error) {
	user := strings.TrimPrefix(strings.TrimSpace(raw), "@")
	if !handle.MatchString(user) {
		return "", &apperr.Error{Code: apperr.CodeBadRequest, Message: "invalid onlyfans user"}
	}
	return strings.ToLower(user), nil
}

type Config struct {
	BaseURL, RulesURL string
	Timeout           time.Duration
}

type Client struct {
	cfg       Config
	http      *http.Client
	rulesLock chan struct{}
	rules     signingRules
	expires   time.Time
}

func New(cfg Config) *Client {
	if cfg.BaseURL == "" {
		cfg.BaseURL = BaseURL
	}
	if cfg.RulesURL == "" {
		cfg.RulesURL = rulesURL
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 15 * time.Second
	}
	return &Client{cfg: cfg, http: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, rulesLock: make(chan struct{}, 1)}
}

type signingRules struct {
	AppToken string `json:"app-token"`
	Static   string `json:"static_param"`
	Prefix   string `json:"prefix"`
	Suffix   string `json:"suffix"`
	Constant int    `json:"checksum_constant"`
	Indexes  []int  `json:"checksum_indexes"`
}

func (r *signingRules) UnmarshalJSON(data []byte) error {
	// Zero is valid for both fields, but null must not decode as zero.
	type plain signingRules
	var raw struct {
		plain
		Constant *int   `json:"checksum_constant"`
		Indexes  []*int `json:"checksum_indexes"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if raw.Constant == nil {
		return errors.New("missing checksum constant")
	}
	next := signingRules(raw.plain)
	next.Constant = *raw.Constant
	next.Indexes = make([]int, len(raw.Indexes))
	for i, index := range raw.Indexes {
		if index == nil {
			return errors.New("null checksum index")
		}
		next.Indexes[i] = *index
	}
	*r = next
	return nil
}

// Public web client parameters, not account credentials. Used on a cold start
// if the rules host is down. Never execute code or take URLs from that host.
var fallback = signingRules{
	AppToken: "33d57ade8c02dbc5a333db99ff9ae26a", Static: "UQe4c0nznfr5xt8EANtG9HyHmvMdqNRX", Prefix: "64937", Suffix: "6aa15875", Constant: 728,
	Indexes: []int{2, 5, 6, 7, 8, 9, 11, 14, 14, 14, 15, 15, 16, 18, 22, 23, 24, 24, 25, 25, 26, 27, 27, 32, 33, 33, 34, 35, 35, 35, 38, 39},
}

var field = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

func (r signingRules) valid() bool {
	if !field.MatchString(r.AppToken) || !field.MatchString(r.Static) || !field.MatchString(r.Prefix) || !field.MatchString(r.Suffix) || len(r.Indexes) == 0 || len(r.Indexes) > 128 || r.Constant < -1000000 || r.Constant > 1000000 {
		return false
	}
	for _, i := range r.Indexes {
		if i < 0 || i >= sha1.Size*2 {
			return false
		}
	}
	return true
}

func (r signingRules) sign(path, stamp string) string {
	// The final zero denotes an anonymous reader. The checksum uses hex characters, not bytes of the digest.
	digest := sha1.Sum([]byte(r.Static + "\n" + stamp + "\n" + path + "\n0"))
	text := hex.EncodeToString(digest[:])
	sum := r.Constant
	for _, i := range r.Indexes {
		sum += int(text[i])
	}
	if sum < 0 {
		sum = -sum
	}
	return fmt.Sprintf("%s:%s:%x:%s", r.Prefix, text, sum, r.Suffix)
}

func (c *Client) currentRules(ctx context.Context) (signingRules, error) {
	select {
	case c.rulesLock <- struct{}{}:
		defer func() { <-c.rulesLock }()
	case <-ctx.Done():
		return signingRules{}, ctx.Err()
	}
	if time.Now().Before(c.expires) {
		return c.rules, nil
	}
	rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var r signingRules
	if err := c.get(rctx, c.cfg.RulesURL, "", signingRules{}, 8192, &r); err == nil && r.valid() {
		c.rules = r
		c.expires = time.Now().Add(time.Hour)
	} else if ctx.Err() != nil {
		return signingRules{}, ctx.Err()
	} else {
		if !c.rules.valid() {
			c.rules = fallback
		}
		c.expires = time.Now().Add(5 * time.Minute)
	}
	return c.rules, nil
}

func (c *Client) get(ctx context.Context, base, path string, rules signingRules, maxBytes int64, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if path != "" {
		stamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
		req.Header.Set("Time", stamp)
		req.Header.Set("Sign", rules.sign(path, stamp))
		req.Header.Set("App-Token", rules.AppToken)
		var id [20]byte
		if _, err := rand.Read(id[:]); err != nil {
			return err
		}
		req.Header.Set("X-Bc", hex.EncodeToString(id[:]))
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		code := apperr.CodeUpstreamUnavailable
		switch resp.StatusCode {
		case 401, 403:
			code = apperr.CodeUpstreamBlocked
		case 429:
			code = apperr.CodeRateLimited
		case 404:
			code = apperr.CodeUserNotFound
		}
		return &apperr.Error{Code: code, Status: resp.StatusCode, Message: fmt.Sprintf("onlyfans returned HTTP %d", resp.StatusCode)}
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return err
	}
	if int64(len(b)) > maxBytes {
		return errors.New("onlyfans response too large")
	}
	return json.Unmarshal(b, dst)
}

type Post struct {
	ID         int64            `json:"id"`
	Text       string           `json:"text"`
	PostedAt   time.Time        `json:"postedAt"`
	Favorites  int64            `json:"favoritesCount"`
	Reactions  map[string]int64 `json:"reactions"`
	MediaCount int              `json:"mediaCount"`
	Locked     bool             `json:"locked"`
	Name       string           `json:"name"`
}

func (c *Client) Posts(ctx context.Context, user string, limit int) ([]Post, error) {
	user, err := ParseUser(user)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()
	rules, err := c.currentRules(ctx)
	if err != nil {
		return nil, err
	}
	var profile struct {
		ID             int64
		Username, Name string
	}
	if err := c.get(ctx, c.cfg.BaseURL, "/api2/v2/users/"+user, rules, 1<<20, &profile); err != nil {
		return nil, err
	}
	if profile.ID <= 0 || !strings.EqualFold(profile.Username, user) {
		return nil, errors.New("invalid onlyfans profile")
	}
	path := fmt.Sprintf("/api2/v2/users/%d/posts?limit=%d&order=publish_date_desc&skip_users=all&format=infinite&pinned=0", profile.ID, min(max(1, limit), MaxLimit))
	var page struct {
		List []struct {
			Post
			Author       struct{ ID int64 }
			CanViewMedia *bool
			Media        []struct{ CanView *bool }
		}
	}
	if err := c.get(ctx, c.cfg.BaseURL, path, rules, 4<<20, &page); err != nil {
		return nil, err
	}
	if len(page.List) == 0 {
		return nil, errors.New("onlyfans returned no posts")
	}
	posts := make([]Post, 0, len(page.List))
	for _, row := range page.List {
		p := row.Post
		if p.ID <= 0 || p.PostedAt.IsZero() || row.Author.ID != 0 && row.Author.ID != profile.ID {
			return nil, errors.New("invalid onlyfans post")
		}
		p.Name = profile.Name
		p.MediaCount = max(p.MediaCount, len(row.Media))
		p.Locked = row.CanViewMedia != nil && !*row.CanViewMedia
		for _, m := range row.Media {
			if m.CanView != nil && !*m.CanView {
				p.Locked = true
			}
		}
		posts = append(posts, p)
	}
	return posts, nil
}
