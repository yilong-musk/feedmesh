// Package metacritic reads Metacritic's public backend JSON.
//
// The website itself sits behind a Cloudflare challenge, but its frontend
// backend (backend.metacritic.com) answers plain HTTP requests without an API
// key, cookie or browser and returns the same objects the pages render. That
// backend is undocumented and carries no contract: a shape change must fail
// loudly rather than produce an empty feed.
//
// Three media types are supported (movie, game, show), each with the newest
// critic reviews or the newest user reviews. The backend returns ten reviews
// per request and ignores limit/offset/page, so ten is the feed's ceiling.
package metacritic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultBaseURL is Metacritic's frontend backend.
const DefaultBaseURL = "https://backend.metacritic.com"

// MaxReviews is the number of reviews one backend request returns.
const MaxReviews = 10

// userAgent is a desktop browser string: the backend only expects requests that
// look like they come from the site's own frontend.
const userAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36"

// Provider errors.
var (
	// ErrInvalidKind reports a media type other than movie, game or show.
	ErrInvalidKind = errors.New("metacritic: invalid media type")
	// ErrInvalidSlug reports a slug that cannot be a Metacritic page.
	ErrInvalidSlug = errors.New("metacritic: invalid slug")
	// ErrInvalidReviews reports a review kind other than critic or user.
	ErrInvalidReviews = errors.New("metacritic: invalid review kind")
	// ErrNotFound reports a 404 for the requested title.
	ErrNotFound = errors.New("metacritic: title not found")
	// ErrBlocked reports a Cloudflare challenge or an explicit denial.
	ErrBlocked = errors.New("metacritic: blocked")
	// ErrRateLimited reports a 429.
	ErrRateLimited = errors.New("metacritic: rate limited")
	// ErrBadResponse reports a document that does not match the backend shape.
	ErrBadResponse = errors.New("metacritic: unexpected response")
	// ErrUpstream reports a 5xx or a transport failure.
	ErrUpstream = errors.New("metacritic: upstream error")
)

// Kind is the media type of a title.
type Kind string

// Supported media types.
const (
	KindMovie Kind = "movie"
	KindGame  Kind = "game"
	KindShow  Kind = "show"
)

// ReviewKind selects which review stream a feed carries.
type ReviewKind string

// Supported review streams.
const (
	ReviewsCritic ReviewKind = "critic"
	ReviewsUser   ReviewKind = "user"
)

// Config carries the client's endpoint and deadline.
type Config struct {
	// BaseURL overrides the backend origin; tests point it at a local server.
	BaseURL string
	// Timeout bounds one request. Zero keeps the caller's context deadline.
	Timeout time.Duration
}

// Client reads Metacritic's backend.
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

// Product is the title metadata a feed needs.
type Product struct {
	Title       string
	Slug        string
	Kind        Kind
	ReleaseDate string
	Rating      string
	Genres      []string
	Description string
	// Metascore is the critic score out of 100; zero means unrated.
	Metascore float64
	// CriticReviews is the number of critic reviews behind the score.
	CriticReviews int
	Positive      int
	Neutral       int
	Negative      int
	Sentiment     string
	// UserScore is the user score out of 10; zero means unrated/unavailable.
	UserScore   float64
	UserReviews int
}

// Review is one critic or user review.
type Review struct {
	ID          string
	Quote       string
	Score       float64
	Date        time.Time
	Author      string
	Publication string
	URL         string
	Spoiler     bool
	ThumbsUp    int
	ThumbsDown  int
}

// Result is one title read.
type Result struct {
	Product   Product
	Reviews   []Review
	Kind      ReviewKind
	FetchedAt time.Time
}

// NormalizeKind validates a media type.
func NormalizeKind(raw string) (Kind, error) {
	switch Kind(strings.ToLower(strings.TrimSpace(raw))) {
	case KindMovie:
		return KindMovie, nil
	case KindGame:
		return KindGame, nil
	case KindShow:
		return KindShow, nil
	default:
		return "", ErrInvalidKind
	}
}

// NormalizeReviews validates a review stream.
func NormalizeReviews(raw string) (ReviewKind, error) {
	switch ReviewKind(strings.ToLower(strings.TrimSpace(raw))) {
	case "", ReviewsCritic:
		return ReviewsCritic, nil
	case ReviewsUser:
		return ReviewsUser, nil
	default:
		return "", ErrInvalidReviews
	}
}

// NormalizeSlug validates a title slug.
func NormalizeSlug(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" || len(s) > 120 {
		return "", ErrInvalidSlug
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= '0' && r <= '9':
		case r == '-':
		default:
			return "", ErrInvalidSlug
		}
	}
	return s, nil
}

// plural is the path segment the backend uses for one kind.
func (k Kind) plural() string {
	switch k {
	case KindMovie:
		return "movies"
	case KindGame:
		return "games"
	case KindShow:
		return "shows"
	default:
		return ""
	}
}

// Feed reads one title with its newest reviews of the requested kind.
func (c *Client) Feed(ctx context.Context, kind Kind, slug string, reviews ReviewKind) (*Result, error) {
	if _, err := NormalizeKind(string(kind)); err != nil {
		return nil, err
	}
	if _, err := NormalizeReviews(string(reviews)); err != nil {
		return nil, err
	}
	slug, err := NormalizeSlug(slug)
	if err != nil {
		return nil, err
	}

	product, err := c.product(ctx, kind, slug)
	if err != nil {
		return nil, err
	}
	list, err := c.reviews(ctx, kind, slug, reviews)
	if err != nil {
		return nil, err
	}
	res := &Result{
		Product:   *product,
		Reviews:   list,
		Kind:      reviews,
		FetchedAt: time.Now().UTC(),
	}
	// The user score lives in its own stats object; a failure there must not
	// hide the reviews, so it stays best-effort.
	if stats, serr := c.userStats(ctx, kind, slug); serr == nil {
		res.Product.UserScore = stats.score
		res.Product.UserReviews = stats.count
	}
	if len(res.Reviews) > MaxReviews {
		res.Reviews = res.Reviews[:MaxReviews]
	}
	return res, nil
}

// productDoc is the subset of the product component this client reads.
type productDoc struct {
	Data struct {
		Item struct {
			Title       string `json:"title"`
			Slug        string `json:"slug"`
			Type        string `json:"type"`
			ReleaseDate string `json:"releaseDate"`
			Rating      string `json:"rating"`
			Description string `json:"description"`
			Genres      []struct {
				Name string `json:"name"`
			} `json:"genres"`
			CriticScoreSummary struct {
				Score         *float64 `json:"score"`
				ReviewCount   *int     `json:"reviewCount"`
				PositiveCount *int     `json:"positiveCount"`
				NeutralCount  *int     `json:"neutralCount"`
				NegativeCount *int     `json:"negativeCount"`
				Sentiment     string   `json:"sentiment"`
			} `json:"criticScoreSummary"`
		} `json:"item"`
	} `json:"data"`
}

func (c *Client) product(ctx context.Context, kind Kind, slug string) (*Product, error) {
	var doc productDoc
	path := "/" + kind.plural() + "/metacritic/" + url.PathEscape(slug) +
		"/web?componentName=product&componentType=Product"
	if err := c.getJSON(ctx, path, &doc); err != nil {
		return nil, err
	}
	item := doc.Data.Item
	if strings.TrimSpace(item.Title) == "" {
		return nil, fmt.Errorf("%w: product has no title", ErrBadResponse)
	}
	p := &Product{
		Title:       strings.TrimSpace(item.Title),
		Slug:        strings.TrimSpace(item.Slug),
		Kind:        kind,
		ReleaseDate: strings.TrimSpace(item.ReleaseDate),
		Rating:      strings.TrimSpace(item.Rating),
		Description: strings.TrimSpace(item.Description),
		Sentiment:   strings.TrimSpace(item.CriticScoreSummary.Sentiment),
	}
	for _, g := range item.Genres {
		if name := strings.TrimSpace(g.Name); name != "" {
			p.Genres = append(p.Genres, name)
		}
	}
	if item.CriticScoreSummary.Score != nil {
		p.Metascore = *item.CriticScoreSummary.Score
	}
	if item.CriticScoreSummary.ReviewCount != nil {
		p.CriticReviews = *item.CriticScoreSummary.ReviewCount
	}
	if item.CriticScoreSummary.PositiveCount != nil {
		p.Positive = *item.CriticScoreSummary.PositiveCount
	}
	if item.CriticScoreSummary.NeutralCount != nil {
		p.Neutral = *item.CriticScoreSummary.NeutralCount
	}
	if item.CriticScoreSummary.NegativeCount != nil {
		p.Negative = *item.CriticScoreSummary.NegativeCount
	}
	return p, nil
}

// reviewsDoc is the subset of a review list this client reads.
type reviewsDoc struct {
	Data struct {
		TotalResults int `json:"totalResults"`
		Items        []struct {
			ID              string   `json:"id"`
			Quote           string   `json:"quote"`
			Score           *float64 `json:"score"`
			Date            string   `json:"date"`
			Author          string   `json:"author"`
			PublicationName string   `json:"publicationName"`
			URL             string   `json:"url"`
			Spoiler         bool     `json:"spoiler"`
			ThumbsUp        *int     `json:"thumbsUp"`
			ThumbsDown      *int     `json:"thumbsDown"`
		} `json:"items"`
	} `json:"data"`
}

func (c *Client) reviews(ctx context.Context, kind Kind, slug string, reviews ReviewKind) ([]Review, error) {
	var doc reviewsDoc
	path := "/reviews/metacritic/" + string(reviews) + "/" + kind.plural() + "/" +
		url.PathEscape(slug) + "/web?componentName=" + string(reviews) + "-reviews&componentType=Reviews"
	if err := c.getJSON(ctx, path, &doc); err != nil {
		return nil, err
	}
	out := make([]Review, 0, len(doc.Data.Items))
	for _, it := range doc.Data.Items {
		r := Review{
			ID:          strings.TrimSpace(it.ID),
			Quote:       strings.TrimSpace(it.Quote),
			Date:        parseDate(it.Date),
			Author:      strings.TrimSpace(it.Author),
			Publication: strings.TrimSpace(it.PublicationName),
			URL:         strings.TrimSpace(it.URL),
			Spoiler:     it.Spoiler,
		}
		if it.Score != nil {
			r.Score = *it.Score
		}
		if it.ThumbsUp != nil {
			r.ThumbsUp = *it.ThumbsUp
		}
		if it.ThumbsDown != nil {
			r.ThumbsDown = *it.ThumbsDown
		}
		if r.Quote == "" {
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

// userStatsDoc is the user-score summary.
type userStatsDoc struct {
	Data struct {
		Item struct {
			Max         *float64 `json:"max"`
			Score       *float64 `json:"score"`
			ReviewCount *int     `json:"reviewCount"`
		} `json:"item"`
	} `json:"data"`
}

type userStats struct {
	score float64
	count int
}

func (c *Client) userStats(ctx context.Context, kind Kind, slug string) (userStats, error) {
	var doc userStatsDoc
	path := "/reviews/metacritic/user/" + kind.plural() + "/" + url.PathEscape(slug) +
		"/stats/web?componentName=user-score-summary&componentType=ScoreSummary"
	if err := c.getJSON(ctx, path, &doc); err != nil {
		return userStats{}, err
	}
	var s userStats
	if doc.Data.Item.Score != nil {
		s.score = *doc.Data.Item.Score
	}
	if doc.Data.Item.ReviewCount != nil {
		s.count = *doc.Data.Item.ReviewCount
	}
	return s, nil
}

// getJSON performs one backend call and decodes its JSON body.
func (c *Client) getJSON(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Referer", "https://www.metacritic.com/")
	req.Header.Set("Origin", "https://www.metacritic.com")

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusNotFound:
		return ErrNotFound
	case resp.StatusCode == http.StatusTooManyRequests:
		return ErrRateLimited
	case resp.StatusCode == http.StatusForbidden:
		return ErrBlocked
	case resp.StatusCode >= 500:
		return fmt.Errorf("%w: status %d", ErrUpstream, resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("%w: status %d", ErrUpstream, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("%w: %v", ErrBadResponse, err)
	}
	return nil
}

// parseDate reads the calendar day the backend serves.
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
