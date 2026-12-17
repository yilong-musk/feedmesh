package producthunt

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/yilong-musk/feedmesh/internal/apperr"
)

type Config struct {
	BaseURL, HistoryURL string
	Timeout             time.Duration
}

type Client struct {
	cfg          Config
	http         *http.Client
	mu           sync.Mutex
	blockedUntil map[string]time.Time
}

func New(cfg Config) *Client {
	if cfg.BaseURL == "" {
		cfg.BaseURL = Official
	}
	if cfg.HistoryURL == "" {
		cfg.HistoryURL = History
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	return &Client{cfg: cfg, blockedUntil: make(map[string]time.Time), http: &http.Client{Timeout: cfg.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (c *Client) Posts(ctx context.Context, q Query) ([]Post, error) {
	base := c.cfg.BaseURL
	officialBoard := q.Kind != "new" && q.Kind != "yesterday"
	if q.Kind == "yesterday" {
		base = c.cfg.HistoryURL
	}
	if officialBoard {
		c.mu.Lock()
		blocked := time.Now().Before(c.blockedUntil[q.Kind])
		c.mu.Unlock()
		if blocked {
			return nil, apperr.New(apperr.CodeUpstreamBlocked, 403, "official product hunt %s leaderboard temporarily blocked", q.Kind)
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+q.Path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "feedmesh (+https://github.com/yilong-musk/feedmesh)")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("product hunt request: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusForbidden:
		if officialBoard {
			c.mu.Lock()
			c.blockedUntil[q.Kind] = time.Now().Add(10 * time.Minute)
			c.mu.Unlock()
		}
		return nil, apperr.New(apperr.CodeUpstreamBlocked, 403, "%s request blocked", q.Source)
	case http.StatusTooManyRequests:
		return nil, apperr.New(apperr.CodeRateLimited, 429, "%s rate limited", q.Source)
	default:
		return nil, fmt.Errorf("%s returned HTTP %d", q.Source, resp.StatusCode)
	}
	const maxSize = 6 << 20
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxSize {
		return nil, errBadData
	}
	switch q.Kind {
	case "new":
		return parseAtom(b, q.Category)
	case "yesterday":
		return parseHistory(b, q)
	default:
		return parseOfficial(b, q)
	}
}
