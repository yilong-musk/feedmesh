package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"time"

	"github.com/yilong-musk/feedmesh/internal/upstream"
)

// GitHub's Search API powers the two discovery listings that the trending page
// does not cover: repositories created in the last week and "rising" projects
// that are young but already popular. The API is anonymous, and an
// unauthenticated client gets 10 search requests per minute, which is well
// above the two calls this service makes per cache lifetime.

// Discovery windows and filters, matching what the daily digest has always
// used so the feed and the digest stay comparable.
const (
	// NewWindowDays is how far back the new-repository listing looks.
	NewWindowDays = 7
	// NewMinStars drops repositories nobody has starred yet.
	NewMinStars = 150
	// RisingWindowDays is how far back the rising listing looks.
	RisingWindowDays = 90
	// RisingMinStars and RisingMaxStars keep out brand-new noise and projects
	// that are already famous.
	RisingMinStars = 200
	RisingMaxStars = 25000
	// RisingMinAgeDays is the youngest a repository may be in the rising list.
	RisingMinAgeDays = 7
	// RisingMaxPushAgeDays drops repositories that stopped moving.
	RisingMaxPushAgeDays = 10
	// RisingPageSize is one Search API page.
	RisingPageSize = 100

	// SearchDefaultLimit is the number of repositories returned when the
	// caller is silent.
	SearchDefaultLimit = 10
	// SearchMaxLimit caps one listing response.
	SearchMaxLimit = 30
)

// ErrSearchUnavailable means the Search API answered with an unusable status.
var ErrSearchUnavailable = errors.New("github search unavailable")

// SearchRepo is one repository from a Search API listing.
type SearchRepo struct {
	FullName    string
	Description string
	Language    string
	Stars       int64
	Forks       int64
	CreatedAt   time.Time
	PushedAt    time.Time
	URL         string
	// AgeDays and PerDay are filled for the rising listing.
	AgeDays int
	PerDay  float64
}

// SearchResult is one discovery listing read.
type SearchResult struct {
	Kind      string
	Link      string
	FetchedAt time.Time
	Repos     []SearchRepo
}

// searchItem is one item of the Search API response.
type searchItem struct {
	FullName    string `json:"full_name"`
	Description string `json:"description"`
	Language    string `json:"language"`
	Stars       int64  `json:"stargazers_count"`
	Forks       int64  `json:"forks_count"`
	Archived    bool   `json:"archived"`
	Disabled    bool   `json:"disabled"`
	CreatedAt   string `json:"created_at"`
	PushedAt    string `json:"pushed_at"`
	HTMLURL     string `json:"html_url"`
}

// searchResponse is the subset of the Search API response this package reads.
type searchResponse struct {
	TotalCount int          `json:"total_count"`
	Items      []searchItem `json:"items"`
}

// NewRepos reads repositories created in the last week, most stars first.
func (c *Client) NewRepos(ctx context.Context, limit int) (*SearchResult, error) {
	if limit <= 0 {
		limit = SearchDefaultLimit
	}
	if limit > SearchMaxLimit {
		limit = SearchMaxLimit
	}
	since := c.now().UTC().AddDate(0, 0, -NewWindowDays).Format("2006-01-02")
	q := "created:>" + since + " stars:>" + strconv.Itoa(NewMinStars)
	doc, err := c.search(ctx, q, "stars", SearchMaxLimit)
	if err != nil {
		return nil, err
	}
	repos := make([]SearchRepo, 0, len(doc.Items))
	for _, item := range doc.Items {
		repos = append(repos, toSearchRepo(item))
	}
	if len(repos) > limit {
		repos = repos[:limit]
	}
	return &SearchResult{
		Kind:      "new",
		Link:      searchPageLink(q),
		FetchedAt: c.now().UTC(),
		Repos:     repos,
	}, nil
}

// RisingRepos reads repositories created in the last quarter that are gaining
// stars fastest per day, after the same anti-spam filters the digest uses:
// at least 7 days old, forks >= max(10, 1% of stars), pushed within 10 days,
// not archived or disabled.
func (c *Client) RisingRepos(ctx context.Context, limit int) (*SearchResult, error) {
	if limit <= 0 {
		limit = SearchDefaultLimit
	}
	if limit > SearchMaxLimit {
		limit = SearchMaxLimit
	}
	now := c.now().UTC()
	since := now.AddDate(0, 0, -RisingWindowDays).Format("2006-01-02")
	q := "created:>" + since + fmt.Sprintf(" stars:%d..%d", RisingMinStars, RisingMaxStars)
	doc, err := c.search(ctx, q, "stars", RisingPageSize)
	if err != nil {
		return nil, err
	}
	repos := make([]SearchRepo, 0, len(doc.Items))
	for _, item := range doc.Items {
		if item.Archived || item.Disabled {
			continue
		}
		stars, forks := item.Stars, item.Forks
		if forks < maxInt64(10, stars/100) {
			continue
		}
		created := parseTime(item.CreatedAt)
		if created.IsZero() {
			continue
		}
		age := int(now.Sub(created).Hours() / 24)
		if age < RisingMinAgeDays {
			continue
		}
		if pushed := parseTime(item.PushedAt); !pushed.IsZero() {
			if now.Sub(pushed).Hours() > float64(RisingMaxPushAgeDays)*24 {
				continue
			}
		}
		repo := toSearchRepo(item)
		repo.AgeDays = age
		if age > 0 {
			repo.PerDay = float64(stars) / float64(age)
		}
		repos = append(repos, repo)
	}
	if len(repos) == 0 {
		return nil, ErrSearchUnavailable
	}
	sort.SliceStable(repos, func(i, j int) bool {
		if repos[i].PerDay != repos[j].PerDay {
			return repos[i].PerDay > repos[j].PerDay
		}
		return repos[i].Stars > repos[j].Stars
	})
	if len(repos) > limit {
		repos = repos[:limit]
	}
	return &SearchResult{
		Kind:      "rising",
		Link:      searchPageLink(q),
		FetchedAt: c.now().UTC(),
		Repos:     repos,
	}, nil
}

// searchReply is one Search API response before it is decoded.
type searchReply struct {
	status    int
	remaining string
	body      []byte
}

// searchOnce performs one Search API request. The caller decides whether it
// carries the token, so an anonymous budget failure can be retried with it.
func (c *Client) searchOnce(ctx context.Context, query, sortBy string, perPage int, authenticated bool) (*searchReply, error) {
	if perPage <= 0 || perPage > 100 {
		perPage = 30
	}
	values := url.Values{}
	values.Set("q", query)
	values.Set("sort", sortBy)
	values.Set("order", "desc")
	values.Set("per_page", strconv.Itoa(perPage))
	endpoint := c.apiBase + "/search/repositories?" + values.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if authenticated && c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("github search request failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := upstream.ReadBody(resp.Body, 8<<20)
	if err != nil {
		return nil, fmt.Errorf("github search read failed: %w", err)
	}
	return &searchReply{
		status:    resp.StatusCode,
		remaining: resp.Header.Get("X-RateLimit-Remaining"),
		body:      body,
	}, nil
}

// search reads the Search API. The anonymous request goes first because the
// token is a fallback, not the default: when another process on the same
// address has spent the 10-per-minute budget, the configured token buys a
// second attempt on its own 30-per-minute budget.
func (c *Client) search(ctx context.Context, query, sortBy string, perPage int) (*searchResponse, error) {
	reply, err := c.searchOnce(ctx, query, sortBy, perPage, false)
	if err != nil {
		return nil, err
	}
	if rateLimited(reply) && c.token != "" {
		reply, err = c.searchOnce(ctx, query, sortBy, perPage, true)
		if err != nil {
			return nil, err
		}
	}
	switch reply.status {
	case http.StatusOK:
	case http.StatusForbidden, http.StatusTooManyRequests:
		// Both statuses mean "slow down" when the remaining budget is zero;
		// a bare 403 is a block.
		if reply.remaining == "0" {
			return nil, ErrRateLimited
		}
		return nil, ErrBlocked
	case http.StatusNotFound:
		return nil, ErrNotFound
	default:
		return nil, fmt.Errorf("%w: HTTP %d", ErrSearchUnavailable, reply.status)
	}
	var doc searchResponse
	if err := json.Unmarshal(reply.body, &doc); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSearchUnavailable, err)
	}
	return &doc, nil
}

// rateLimited reports whether a reply means the request budget is gone.
func rateLimited(reply *searchReply) bool {
	return reply.status == http.StatusTooManyRequests ||
		(reply.status == http.StatusForbidden && reply.remaining == "0")
}

// toSearchRepo converts one Search API item.
func toSearchRepo(item searchItem) SearchRepo {
	repo := SearchRepo{
		FullName:    item.FullName,
		Description: oneLine(item.Description),
		Language:    item.Language,
		Stars:       item.Stars,
		Forks:       item.Forks,
		URL:         item.HTMLURL,
		CreatedAt:   parseTime(item.CreatedAt),
		PushedAt:    parseTime(item.PushedAt),
	}
	if repo.URL == "" && item.FullName != "" {
		repo.URL = DefaultBaseURL + "/" + item.FullName
	}
	return repo
}

// searchPageLink is the human-facing search page for one query.
func searchPageLink(query string) string {
	values := url.Values{}
	values.Set("q", query)
	values.Set("type", "repositories")
	return DefaultBaseURL + "/search?" + values.Encode()
}

// oneLine collapses whitespace and caps a description at 240 characters.
func oneLine(s string) string {
	s = collapseSpace(s)
	const limit = 240
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && s[cut] != ' ' {
		cut--
	}
	if cut == 0 {
		cut = limit
	}
	return s[:cut] + "…"
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
