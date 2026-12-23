package letterboxd

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var (
	slugPattern  = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	activityPath = regexp.MustCompile(`^/[a-zA-Z0-9_-]{1,30}/film/([^/]+)(/[0-9]+)?/?$`)
)

// ValidSlug reports whether slug is a single Letterboxd film identifier.
func ValidSlug(slug string) bool {
	// Leave room for the cache key prefix and file suffix.
	return len(slug) <= 220 && slugPattern.MatchString(slug)
}

// FilmSlug extracts the film identifier from a film or member activity URL.
func FilmSlug(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.User != nil || !strings.EqualFold(u.Host, "letterboxd.com") || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	path := u.EscapedPath()
	if match := activityPath.FindStringSubmatch(path); match != nil && ValidSlug(match[1]) {
		return match[1]
	}
	slug, ok := strings.CutPrefix(strings.TrimSuffix(path, "/"), "/film/")
	if ok && ValidSlug(slug) {
		return slug
	}
	return ""
}

// Film holds the public community rating. Zero means unrated.
type Film struct {
	Slug, Title              string
	Year                     int
	Rating                   float64
	RatingCount, ReviewCount int
}

// Film reads a single public film page without member credentials.
func (c *Client) Film(ctx context.Context, slug string) (*Film, error) {
	if !ValidSlug(slug) {
		return nil, ErrInvalidUser
	}
	body, err := c.get(ctx, "/film/"+slug+"/", "text/html")
	if err != nil {
		return nil, err
	}
	return parseFilm(slug, body)
}

var filmScript = regexp.MustCompile(`(?is)<script(?:\s[^>]*)?\stype\s*=\s*["']application/ld\+json["'][^>]*>(.*?)</script\s*>`)

type movieLD struct {
	Type            string `json:"@type"`
	ID              string `json:"@id"`
	URL             string
	Name            string
	DateCreated     string
	AggregateRating struct {
		RatingValue float64
		RatingCount int
		ReviewCount *int
	}
}

func parseFilm(slug string, body []byte) (*Film, error) {
	for _, m := range filmScript.FindAllSubmatch(body, -1) {
		raw := strings.TrimSpace(string(m[1]))
		raw = strings.TrimPrefix(raw, "/* <![CDATA[ */")
		raw = strings.TrimSuffix(raw, "/* ]]> */")
		var movie movieLD
		if json.Unmarshal([]byte(raw), &movie) != nil || movie.Type != "Movie" {
			continue
		}
		// Recommendations and reviews must never supply the main film's score.
		canonical := DefaultBaseURL + "/film/" + slug
		if movie.URL == "" && movie.ID == "" {
			continue
		}
		if movie.URL != "" && strings.TrimSuffix(movie.URL, "/") != canonical {
			continue
		}
		if movie.ID != "" && strings.TrimSuffix(movie.ID, "/") != canonical {
			continue
		}
		year, _, _ := strings.Cut(movie.DateCreated, "-")
		y, _ := strconv.Atoi(year)
		a := movie.AggregateRating
		if a.RatingValue > 0 && (a.RatingCount <= 0 || a.ReviewCount == nil) {
			return nil, ErrBadFeed
		}
		reviews := 0
		if a.ReviewCount != nil {
			reviews = *a.ReviewCount
		}
		if strings.TrimSpace(movie.Name) == "" || a.RatingValue < 0 || a.RatingValue > 5 || a.RatingCount < 0 || reviews < 0 {
			return nil, ErrBadFeed
		}
		return &Film{
			Slug: slug, Title: strings.TrimSpace(movie.Name), Year: y,
			Rating: a.RatingValue, RatingCount: a.RatingCount, ReviewCount: reviews,
		}, nil
	}
	return nil, ErrBadFeed
}
