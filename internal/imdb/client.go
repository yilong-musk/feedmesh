// Package imdb reads IMDb ratings from the official daily dataset and title
// metadata from the public suggestion endpoint.
//
// imdb.com itself answers an AWS WAF challenge (202) to every plain HTTP
// request and 403 to a headless browser, so the site, its review pages and its
// GraphQL API are not usable. Two anonymous endpoints remain:
//
//   - https://v3.sg.media-imdb.com/suggestion/x/{query}.json — title id,
//     name, year, stars and poster for a search or a tconst.
//   - https://datasets.imdbws.com/title.ratings.tsv.gz — the official dataset,
//     about 8.8 MB gzipped, 1.7M rows, refreshed once a day, carrying
//     tconst/averageRating/numVotes.
//
// The dataset has no reviews; a feed can only report scores and vote counts.
package imdb

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Default endpoints.
const (
	// DefaultSuggestionURL is the public search suggestion endpoint.
	DefaultSuggestionURL = "https://v3.sg.media-imdb.com/suggestion/x/"
	// DefaultRatingsURL is the official daily ratings dataset.
	DefaultRatingsURL = "https://datasets.imdbws.com/title.ratings.tsv.gz"
	// DefaultDir is where the dataset is cached between reads.
	DefaultDir = "imdb"
)

// ratingsMaxAge is how long a downloaded dataset is reused. IMDb refreshes it
// once a day, so a day is the natural window.
const ratingsMaxAge = 24 * time.Hour

// ratingsTimeout bounds the dataset download, which is much slower than a JSON
// call.
const ratingsTimeout = 3 * time.Minute

// Provider errors.
var (
	// ErrInvalidTconst reports an id that is not a tt-number.
	ErrInvalidTconst = errors.New("imdb: invalid tconst")
	// ErrNotFound reports an id missing from the dataset or a search with no
	// result.
	ErrNotFound = errors.New("imdb: title not found")
	// ErrBlocked reports a 403 from the suggestion endpoint.
	ErrBlocked = errors.New("imdb: blocked")
	// ErrRateLimited reports a 429.
	ErrRateLimited = errors.New("imdb: rate limited")
	// ErrBadResponse reports a document that does not match the expected shape.
	ErrBadResponse = errors.New("imdb: unexpected response")
	// ErrUpstream reports a transport failure or a 5xx.
	ErrUpstream = errors.New("imdb: upstream error")
)

var tconstRe = regexp.MustCompile(`^tt[0-9]{5,10}$`)

// Config carries the client's endpoints, cache directory and deadline.
type Config struct {
	// SuggestionURL overrides the suggestion endpoint; tests point it at a
	// local server.
	SuggestionURL string
	// RatingsURL overrides the dataset URL; tests point it at a local file
	// server.
	RatingsURL string
	// Dir is where the dataset file is cached. Empty disables the disk cache
	// and downloads on every read.
	Dir string
	// Timeout bounds a suggestion request.
	Timeout time.Duration
	// DatasetMaxAge overrides how long a downloaded dataset is reused. Zero
	// keeps the daily window; tests set a tiny value.
	DatasetMaxAge time.Duration
}

// Client reads IMDb suggestions and the ratings dataset.
type Client struct {
	suggestionURL string
	ratingsURL    string
	dir           string
	http          *http.Client
	download      *http.Client
	maxAge        time.Duration
	mu            sync.Mutex
}

// New builds a client.
func New(cfg Config) *Client {
	sug := strings.TrimRight(strings.TrimSpace(cfg.SuggestionURL), "/")
	if sug == "" {
		sug = DefaultSuggestionURL
	}
	ratings := strings.TrimSpace(cfg.RatingsURL)
	if ratings == "" {
		ratings = DefaultRatingsURL
	}
	dir := strings.TrimSpace(cfg.Dir)
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "feedmesh-imdb")
	}
	maxAge := cfg.DatasetMaxAge
	if maxAge <= 0 {
		maxAge = ratingsMaxAge
	}
	return &Client{
		suggestionURL: sug,
		ratingsURL:    ratings,
		dir:           dir,
		maxAge:        maxAge,
		http:          &http.Client{Timeout: cfg.Timeout},
		// The dataset is several megabytes; its deadline comes from the
		// request context, not from the short JSON timeout.
		download: &http.Client{},
	}
}

// Title is one suggestion result.
type Title struct {
	Tconst   string
	Title    string
	Year     int
	Kind     string
	Stars    string
	ImageURL string
}

// Rating is one dataset row.
type Rating struct {
	Tconst  string
	Average float64
	Votes   int
}

// NormalizeTconst validates an IMDb title id.
func NormalizeTconst(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if !tconstRe.MatchString(s) {
		return "", ErrInvalidTconst
	}
	return s, nil
}

// suggestionDoc is the subset of the suggestion response this client reads.
type suggestionDoc struct {
	Items []struct {
		ID    string `json:"id"`
		Label string `json:"l"`
		Year  int    `json:"y"`
		Kind  string `json:"qid"`
		Stars string `json:"s"`
		Image struct {
			URL string `json:"imageUrl"`
		} `json:"i"`
	} `json:"d"`
}

// Suggest returns the suggestion matches for a query (a name or a tconst).
func (c *Client) Suggest(ctx context.Context, query string) ([]Title, error) {
	q := strings.TrimSpace(query)
	if q == "" || len(q) > 200 {
		return nil, ErrNotFound
	}
	u := c.suggestionURL + "/" + url.PathEscape(q) + ".json"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36")
	req.Header.Set("Accept", "application/json")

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
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	var doc suggestionDoc
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadResponse, err)
	}
	out := make([]Title, 0, len(doc.Items))
	for _, it := range doc.Items {
		if it.ID == "" || !tconstRe.MatchString(it.ID) {
			continue
		}
		out = append(out, Title{
			Tconst:   it.ID,
			Title:    strings.TrimSpace(it.Label),
			Year:     it.Year,
			Kind:     strings.TrimSpace(it.Kind),
			Stars:    strings.TrimSpace(it.Stars),
			ImageURL: strings.TrimSpace(it.Image.URL),
		})
	}
	return out, nil
}

// Rating looks one title up in the ratings dataset.
func (c *Client) Rating(ctx context.Context, tconst string) (*Rating, error) {
	id, err := NormalizeTconst(tconst)
	if err != nil {
		return nil, err
	}
	path, err := c.dataset(ctx)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadResponse, err)
	}
	defer zr.Close()

	sc := bufio.NewScanner(zr)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, id+"\t") {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) != 3 {
			continue
		}
		avg, _ := strconv.ParseFloat(fields[1], 64)
		votes, _ := strconv.Atoi(fields[2])
		return &Rating{Tconst: id, Average: avg, Votes: votes}, nil
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	return nil, ErrNotFound
}

// dataset returns the local dataset path, downloading it when missing or older
// than a day. The write is atomic and serialised across callers.
func (c *Client) dataset(ctx context.Context) (string, error) {
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		return "", fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	path := filepath.Join(c.dir, "title.ratings.tsv.gz")

	c.mu.Lock()
	defer c.mu.Unlock()
	if st, err := os.Stat(path); err == nil && time.Since(st.ModTime()) < c.maxAge {
		return path, nil
	}

	dctx, cancel := context.WithTimeout(ctx, ratingsTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(dctx, http.MethodGet, c.ratingsURL, nil)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	req.Header.Set("User-Agent", "feedmesh/1.0 (+https://github.com/yilong-musk/feedmesh)")
	resp, err := c.download.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%w: dataset status %d", ErrUpstream, resp.StatusCode)
	}
	tmp, err := os.CreateTemp(c.dir, "ratings-*.tmp")
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := io.Copy(tmp, io.LimitReader(resp.Body, 64<<20)); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return "", fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	return path, nil
}
