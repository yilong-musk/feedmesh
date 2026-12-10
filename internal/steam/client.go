// Package steam reads Steam's public store and Web API endpoints.
//
// Steam exposes its news, store details, featured categories and current
// player counts without a key, a cookie or a token; the only thing it does not
// expose any more is the user-review API (appreviews now redirects to the
// store front page).
package steam

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Default endpoints and bounds.
const (
	// DefaultAPIBase is the Web API origin.
	DefaultAPIBase = "https://api.steampowered.com"
	// DefaultStoreBase is the store origin.
	DefaultStoreBase = "https://store.steampowered.com"
	// DefaultCC is the store country used for prices.
	DefaultCC = "us"
	// DefaultLanguage is the store language.
	DefaultLanguage = "english"
	// DefaultNewsCount is the number of news items read when the caller is
	// silent.
	DefaultNewsCount = 20
	// MaxNewsCount is the widest news page.
	MaxNewsCount = 100
)

// userAgent is a desktop browser string.
const userAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

// Provider errors.
var (
	// ErrInvalidAppID reports an app id that is not a positive integer.
	ErrInvalidAppID = errors.New("steam: invalid app id")
	// ErrInvalidCC reports a country code that is not two letters.
	ErrInvalidCC = errors.New("steam: invalid country code")
	// ErrNotFound reports an appid or endpoint that does not exist.
	ErrNotFound = errors.New("steam: not found")
	// ErrRateLimited reports a 429.
	ErrRateLimited = errors.New("steam: rate limited")
	// ErrBadResponse reports a document that does not match the expected shape.
	ErrBadResponse = errors.New("steam: unexpected response")
	// ErrUpstream reports a transport failure or a 5xx.
	ErrUpstream = errors.New("steam: upstream error")
)

var ccRe = regexp.MustCompile(`^[a-zA-Z]{2}$`)

// Config carries the endpoints, store region and deadline.
type Config struct {
	// APIBase overrides the Web API origin; tests point it at a local server.
	APIBase string
	// StoreBase overrides the store origin.
	StoreBase string
	// CC is the store country code (prices follow it).
	CC string
	// Language is the store language.
	Language string
	// Timeout bounds one request.
	Timeout time.Duration
}

// Client reads Steam's public endpoints.
type Client struct {
	apiBase   string
	storeBase string
	cc        string
	lang      string
	http      *http.Client
}

// New builds a client.
func New(cfg Config) *Client {
	apiBase := strings.TrimRight(strings.TrimSpace(cfg.APIBase), "/")
	if apiBase == "" {
		apiBase = DefaultAPIBase
	}
	storeBase := strings.TrimRight(strings.TrimSpace(cfg.StoreBase), "/")
	if storeBase == "" {
		storeBase = DefaultStoreBase
	}
	cc := strings.ToLower(strings.TrimSpace(cfg.CC))
	if cc == "" {
		cc = DefaultCC
	}
	lang := strings.TrimSpace(cfg.Language)
	if lang == "" {
		lang = DefaultLanguage
	}
	return &Client{apiBase: apiBase, storeBase: storeBase, cc: cc, lang: lang, http: &http.Client{Timeout: cfg.Timeout}}
}

// NormalizeAppID validates a numeric app id.
func NormalizeAppID(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 10 {
		return "", ErrInvalidAppID
	}
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return "", ErrInvalidAppID
	}
	return strconv.Itoa(n), nil
}

// NormalizeCC validates a two-letter country code.
func NormalizeCC(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return DefaultCC, nil
	}
	if !ccRe.MatchString(s) {
		return "", ErrInvalidCC
	}
	return strings.ToLower(s), nil
}

// NewsItem is one Steam news entry.
type NewsItem struct {
	GID       string
	Title     string
	URL       string
	Contents  string
	Author    string
	FeedLabel string
	Date      time.Time
}

// Price is one store price in minor units.
type Price struct {
	Final     int
	Original  int
	Currency  string
	Discount  int
	Formatted string
}

// StoreItem is one featured-category entry.
type StoreItem struct {
	ID                 int
	Name               string
	HeaderImage        string
	LargeCapsule       string
	Discounted         bool
	DiscountPercent    int
	OriginalPrice      int
	FinalPrice         int
	Currency           string
	DiscountExpiration time.Time
}

// App is one store app's details.
type App struct {
	ID              int
	Name            string
	Type            string
	HeaderImage     string
	ShortDesc       string
	Developers      []string
	Publishers      []string
	Genres          []string
	Recommendations int
	ReleaseDate     string
	IsFree          bool
	Price           *Price
}

// Featured is the store's front-page selection.
type Featured struct {
	Specials    []StoreItem
	NewReleases []StoreItem
	TopSellers  []StoreItem
	ComingSoon  []StoreItem
}

// News reads one app's news feed.
func (c *Client) News(ctx context.Context, appid string, count, maxlength int) ([]NewsItem, error) {
	id, err := NormalizeAppID(appid)
	if err != nil {
		return nil, err
	}
	if count <= 0 || count > MaxNewsCount {
		count = DefaultNewsCount
	}
	if maxlength <= 0 {
		maxlength = 1200
	}
	var doc struct {
		AppNews struct {
			Items []struct {
				GID       string `json:"gid"`
				Title     string `json:"title"`
				URL       string `json:"url"`
				Contents  string `json:"contents"`
				Author    string `json:"author"`
				FeedLabel string `json:"feedlabel"`
				Date      int64  `json:"date"`
			} `json:"newsitems"`
		} `json:"appnews"`
	}
	q := url.Values{}
	q.Set("appid", id)
	q.Set("count", strconv.Itoa(count))
	q.Set("maxlength", strconv.Itoa(maxlength))
	q.Set("format", "json")
	if err := c.getJSON(ctx, c.apiBase+"/ISteamNews/GetNewsForApp/v2/?"+q.Encode(), &doc); err != nil {
		return nil, err
	}
	out := make([]NewsItem, 0, len(doc.AppNews.Items))
	for _, it := range doc.AppNews.Items {
		if strings.TrimSpace(it.Title) == "" {
			continue
		}
		out = append(out, NewsItem{
			GID:       it.GID,
			Title:     strings.TrimSpace(it.Title),
			URL:       strings.TrimSpace(it.URL),
			Contents:  it.Contents,
			Author:    strings.TrimSpace(it.Author),
			FeedLabel: strings.TrimSpace(it.FeedLabel),
			Date:      time.Unix(it.Date, 0).UTC(),
		})
	}
	return out, nil
}

// App reads one store app's details.
func (c *Client) App(ctx context.Context, appid string) (*App, error) {
	id, err := NormalizeAppID(appid)
	if err != nil {
		return nil, err
	}
	var doc map[string]struct {
		Success bool `json:"success"`
		Data    struct {
			Type        string   `json:"type"`
			Name        string   `json:"name"`
			SteamAppID  int      `json:"steam_appid"`
			HeaderImage string   `json:"header_image"`
			ShortDesc   string   `json:"short_description"`
			Developers  []string `json:"developers"`
			Publishers  []string `json:"publishers"`
			Genres      []struct {
				Description string `json:"description"`
			} `json:"genres"`
			Recommendations struct {
				Total int `json:"total"`
			} `json:"recommendations"`
			ReleaseDate struct {
				Date string `json:"date"`
			} `json:"release_date"`
			IsFree        bool `json:"is_free"`
			PriceOverview struct {
				Currency      string `json:"currency"`
				Initial       int    `json:"initial"`
				Final         int    `json:"final"`
				DiscountPrice int    `json:"discount_percent"`
				Formatted     string `json:"final_formatted"`
			} `json:"price_overview"`
		} `json:"data"`
	}
	q := url.Values{}
	q.Set("appids", id)
	q.Set("cc", c.cc)
	q.Set("l", c.lang)
	if err := c.getJSON(ctx, c.storeBase+"/api/appdetails?"+q.Encode(), &doc); err != nil {
		return nil, err
	}
	entry, ok := doc[id]
	if !ok || !entry.Success || strings.TrimSpace(entry.Data.Name) == "" {
		return nil, ErrNotFound
	}
	d := entry.Data
	app := &App{
		ID:              d.SteamAppID,
		Name:            strings.TrimSpace(d.Name),
		Type:            strings.TrimSpace(d.Type),
		HeaderImage:     strings.TrimSpace(d.HeaderImage),
		ShortDesc:       strings.TrimSpace(d.ShortDesc),
		Developers:      cleanList(d.Developers),
		Publishers:      cleanList(d.Publishers),
		Recommendations: d.Recommendations.Total,
		ReleaseDate:     strings.TrimSpace(d.ReleaseDate.Date),
		IsFree:          d.IsFree,
	}
	if app.ID == 0 {
		app.ID, _ = strconv.Atoi(id)
	}
	for _, g := range d.Genres {
		if v := strings.TrimSpace(g.Description); v != "" {
			app.Genres = append(app.Genres, v)
		}
	}
	if d.PriceOverview.Currency != "" || d.PriceOverview.Final > 0 {
		app.Price = &Price{
			Final:     d.PriceOverview.Final,
			Original:  d.PriceOverview.Initial,
			Currency:  d.PriceOverview.Currency,
			Discount:  d.PriceOverview.DiscountPrice,
			Formatted: strings.TrimSpace(d.PriceOverview.Formatted),
		}
	}
	return app, nil
}

// Featured reads the store's featured categories.
func (c *Client) Featured(ctx context.Context) (*Featured, error) {
	var doc struct {
		Specials    featuredGroup `json:"specials"`
		NewReleases featuredGroup `json:"new_releases"`
		TopSellers  featuredGroup `json:"top_sellers"`
		ComingSoon  featuredGroup `json:"coming_soon"`
	}
	q := url.Values{}
	q.Set("cc", c.cc)
	q.Set("l", c.lang)
	if err := c.getJSON(ctx, c.storeBase+"/api/featuredcategories?"+q.Encode(), &doc); err != nil {
		return nil, err
	}
	return &Featured{
		Specials:    doc.Specials.items(),
		NewReleases: doc.NewReleases.items(),
		TopSellers:  doc.TopSellers.items(),
		ComingSoon:  doc.ComingSoon.items(),
	}, nil
}

// featuredGroup is one category in the featured response.
type featuredGroup struct {
	Items []struct {
		ID                 int    `json:"id"`
		Name               string `json:"name"`
		HeaderImage        string `json:"header_image"`
		LargeCapsule       string `json:"large_capsule_image"`
		Discounted         bool   `json:"discounted"`
		DiscountPercent    int    `json:"discount_percent"`
		OriginalPrice      int    `json:"original_price"`
		FinalPrice         int    `json:"final_price"`
		Currency           string `json:"currency"`
		DiscountExpiration int64  `json:"discount_expiration"`
	} `json:"items"`
}

// items normalises one group.
func (g featuredGroup) items() []StoreItem {
	out := make([]StoreItem, 0, len(g.Items))
	for _, it := range g.Items {
		if it.ID <= 0 || strings.TrimSpace(it.Name) == "" {
			continue
		}
		out = append(out, StoreItem{
			ID:                 it.ID,
			Name:               strings.TrimSpace(it.Name),
			HeaderImage:        strings.TrimSpace(it.HeaderImage),
			LargeCapsule:       strings.TrimSpace(it.LargeCapsule),
			Discounted:         it.Discounted,
			DiscountPercent:    it.DiscountPercent,
			OriginalPrice:      it.OriginalPrice,
			FinalPrice:         it.FinalPrice,
			Currency:           strings.TrimSpace(it.Currency),
			DiscountExpiration: time.Unix(it.DiscountExpiration, 0).UTC(),
		})
	}
	return out
}

// Players reads one app's current player count.
func (c *Client) Players(ctx context.Context, appid string) (int, error) {
	id, err := NormalizeAppID(appid)
	if err != nil {
		return 0, err
	}
	var doc struct {
		Response struct {
			Result      int `json:"result"`
			PlayerCount int `json:"player_count"`
		} `json:"response"`
	}
	q := url.Values{}
	q.Set("appid", id)
	if err := c.getJSON(ctx, c.apiBase+"/ISteamUserStats/GetNumberOfCurrentPlayers/v1/?"+q.Encode(), &doc); err != nil {
		return 0, err
	}
	if doc.Response.Result != 1 {
		return 0, ErrNotFound
	}
	return doc.Response.PlayerCount, nil
}

// getJSON performs one request and decodes its body.
func (c *Client) getJSON(ctx context.Context, rawURL string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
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
	case resp.StatusCode >= 500:
		return fmt.Errorf("%w: status %d", ErrUpstream, resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("%w: status %d", ErrUpstream, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("%w: %v", ErrBadResponse, err)
	}
	return nil
}

// cleanList trims entries and drops empties.
func cleanList(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if v := strings.TrimSpace(s); v != "" {
			out = append(out, v)
		}
	}
	return out
}
