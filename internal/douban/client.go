// Package douban reads Douban subjects, reviews and comments through the
// mobile site's rexxar API.
//
// The desktop site (movie.douban.com) answers a 302 to sec.douban.com for plain
// HTTP clients, but the mobile API answers JSON without a cookie or a token.
// It does require a Referer of https://m.douban.com/ (a missing one returns 400
// invalid_request_1284), and it covers movies, books and music with the same
// shape.
package douban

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
	// DefaultBaseURL is the mobile site origin.
	DefaultBaseURL = "https://m.douban.com"
	// DefaultReferer is the header the API requires.
	DefaultReferer = "https://m.douban.com/"
	// DefaultLimit is the number of items returned when the caller is silent.
	DefaultLimit = 20
	// MaxLimit is the widest short-comment page the API accepts.
	MaxLimit = 50
	// MaxLongLimit is the widest long-review page: asking for more returns an
	// empty list instead of a larger page.
	MaxLongLimit = 20
)

// userAgent is a desktop browser string.
const userAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

// Provider errors.
var (
	// ErrInvalidKind reports a media type other than movie, book or music.
	ErrInvalidKind = errors.New("douban: invalid kind")
	// ErrInvalidID reports a subject id that is not numeric.
	ErrInvalidID = errors.New("douban: invalid id")
	// ErrInvalidReviews reports a stream other than comment or review.
	ErrInvalidReviews = errors.New("douban: invalid reviews")
	// ErrBadRequest reports the API's own 400 (usually a missing Referer).
	ErrBadRequest = errors.New("douban: bad request")
	// ErrNotFound reports a 404.
	ErrNotFound = errors.New("douban: not found")
	// ErrBlocked reports a 403.
	ErrBlocked = errors.New("douban: blocked")
	// ErrRateLimited reports a 429.
	ErrRateLimited = errors.New("douban: rate limited")
	// ErrBadResponse reports a document that does not match the expected shape.
	ErrBadResponse = errors.New("douban: unexpected response")
	// ErrUpstream reports a transport failure or a 5xx.
	ErrUpstream = errors.New("douban: upstream error")
)

var idRe = regexp.MustCompile(`^[0-9]{1,12}$`)

// Kind is the subject type.
type Kind string

// Supported subject types.
const (
	KindMovie Kind = "movie"
	KindBook  Kind = "book"
	KindMusic Kind = "music"
)

// Reviews selects the review stream.
type Reviews string

// Supported review streams.
const (
	// ReviewsShort is the short comment stream (interests).
	ReviewsShort Reviews = "comment"
	// ReviewsLong is the long review stream.
	ReviewsLong Reviews = "review"
)

// Config carries the client's endpoint, referer and deadline.
type Config struct {
	// BaseURL overrides the mobile origin; tests point it at a local server.
	BaseURL string
	// Referer overrides the required Referer header.
	Referer string
	// Timeout bounds one request.
	Timeout time.Duration
}

// Client reads Douban's mobile API.
type Client struct {
	baseURL string
	referer string
	http    *http.Client
}

// New builds a client.
func New(cfg Config) *Client {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = DefaultBaseURL
	}
	ref := strings.TrimSpace(cfg.Referer)
	if ref == "" {
		ref = DefaultReferer
	}
	return &Client{baseURL: base, referer: ref, http: &http.Client{Timeout: cfg.Timeout}}
}

// Subject is one movie, book or music entry.
type Subject struct {
	ID           string
	Kind         Kind
	Title        string
	Year         string
	Rating       float64 // 0-10; zero means unrated
	Votes        int
	ReviewCount  int
	CommentCount int
	Genres       []string
	Countries    []string
	Durations    []string
	Intro        string
	Cover        string
	CardSubtitle string
}

// Comment is one short comment or long review.
type Comment struct {
	ID            string
	Text          string
	Title         string
	Author        string
	AuthorID      string
	Rating        float64 // short comments use 0-5; long reviews may be 0
	CreatedAt     time.Time
	Status        string
	IPLocation    string
	CommentsCount int
	UsefulCount   int
	URL           string
	Photos        []string
}

// NormalizeKind validates a subject type.
func NormalizeKind(raw string) (Kind, error) {
	switch Kind(strings.ToLower(strings.TrimSpace(raw))) {
	case KindMovie:
		return KindMovie, nil
	case KindBook:
		return KindBook, nil
	case KindMusic:
		return KindMusic, nil
	default:
		return "", ErrInvalidKind
	}
}

// NormalizeID validates a subject id.
func NormalizeID(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if !idRe.MatchString(s) {
		return "", ErrInvalidID
	}
	return s, nil
}

// NormalizeReviews validates a review stream.
func NormalizeReviews(raw string) (Reviews, error) {
	switch Reviews(strings.ToLower(strings.TrimSpace(raw))) {
	case "", ReviewsShort:
		return ReviewsShort, nil
	case ReviewsLong:
		return ReviewsLong, nil
	case "interests":
		return ReviewsShort, nil
	case "reviews":
		return ReviewsLong, nil
	default:
		return "", ErrInvalidReviews
	}
}

// SubjectDoc is the subset of /rexxar/api/v2/{kind}/{id} this client reads.
type subjectDoc struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	Year         string   `json:"year"`
	Genres       []string `json:"genres"`
	Countries    []string `json:"countries"`
	Durations    []string `json:"durations"`
	Intro        string   `json:"intro"`
	CardSubtitle string   `json:"card_subtitle"`
	Rating       struct {
		Count     int     `json:"count"`
		Value     float64 `json:"value"`
		StarCount float64 `json:"star_count"`
	} `json:"rating"`
	ReviewCount  int `json:"review_count"`
	CommentCount int `json:"comment_count"`
	Pic          struct {
		Large  string `json:"large"`
		Normal string `json:"normal"`
	} `json:"pic"`
}

// Subject reads one subject.
func (c *Client) Subject(ctx context.Context, kind Kind, id string) (*Subject, error) {
	if _, err := NormalizeKind(string(kind)); err != nil {
		return nil, err
	}
	id, err := NormalizeID(id)
	if err != nil {
		return nil, err
	}
	var doc subjectDoc
	path := "/rexxar/api/v2/" + string(kind) + "/" + id
	if err := c.getJSON(ctx, path, &doc); err != nil {
		return nil, err
	}
	if strings.TrimSpace(doc.Title) == "" {
		return nil, fmt.Errorf("%w: subject has no title", ErrBadResponse)
	}
	s := &Subject{
		ID:           id,
		Kind:         kind,
		Title:        strings.TrimSpace(doc.Title),
		Year:         strings.TrimSpace(doc.Year),
		Rating:       doc.Rating.Value,
		Votes:        doc.Rating.Count,
		ReviewCount:  doc.ReviewCount,
		CommentCount: doc.CommentCount,
		Genres:       cleanList(doc.Genres),
		Countries:    cleanList(doc.Countries),
		Durations:    cleanList(doc.Durations),
		Intro:        strings.TrimSpace(doc.Intro),
		Cover:        strings.TrimSpace(doc.Pic.Large),
		CardSubtitle: strings.TrimSpace(doc.CardSubtitle),
	}
	if s.Cover == "" {
		s.Cover = strings.TrimSpace(doc.Pic.Normal)
	}
	return s, nil
}

// reviewDoc is the long-review list.
type reviewDoc struct {
	Start   int `json:"start"`
	Total   int `json:"total"`
	Reviews []struct {
		ID            string `json:"id"`
		Title         string `json:"title"`
		Abstract      string `json:"abstract"`
		CommentsCount int    `json:"comments_count"`
		UsefulCount   int    `json:"useful_count"`
		CreateTime    string `json:"create_time"`
		URL           string `json:"url"`
		Photos        []struct {
			Image struct {
				Large struct {
					URL string `json:"url"`
				} `json:"large"`
				Normal struct {
					URL string `json:"url"`
				} `json:"normal"`
			} `json:"image"`
		} `json:"photos"`
		Rating struct {
			Value float64 `json:"value"`
		} `json:"rating"`
		User struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"user"`
	} `json:"reviews"`
}

// interestDoc is the short-comment list.
type interestDoc struct {
	Start int `json:"start"`
	Total int `json:"total"`
	Items []struct {
		ID         string `json:"id"`
		Comment    string `json:"comment"`
		CreateTime string `json:"create_time"`
		IPLocation string `json:"ip_location"`
		Status     string `json:"status"`
		VoteCount  int    `json:"vote_count"`
		Rating     struct {
			Value     float64 `json:"value"`
			StarCount float64 `json:"star_count"`
		} `json:"rating"`
		User struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"user"`
	} `json:"interests"`
}

// Comments reads one page of comments or reviews.
func (c *Client) Comments(ctx context.Context, kind Kind, id string, stream Reviews, start, count int) ([]Comment, int, error) {
	if _, err := NormalizeKind(string(kind)); err != nil {
		return nil, 0, err
	}
	id, err := NormalizeID(id)
	if err != nil {
		return nil, 0, err
	}
	if _, err := NormalizeReviews(string(stream)); err != nil {
		return nil, 0, err
	}
	if stream == ReviewsLong {
		if count <= 0 || count > MaxLongLimit {
			count = MaxLongLimit
		}
	} else if count <= 0 || count > MaxLimit {
		count = MaxLimit
	}
	if start < 0 {
		start = 0
	}
	base := "/rexxar/api/v2/" + string(kind) + "/" + id
	if stream == ReviewsLong {
		var doc reviewDoc
		path := base + "/reviews?count=" + strconv.Itoa(count) + "&start=" + strconv.Itoa(start)
		if err := c.getJSON(ctx, path, &doc); err != nil {
			return nil, 0, err
		}
		out := make([]Comment, 0, len(doc.Reviews))
		for _, r := range doc.Reviews {
			text := strings.TrimSpace(r.Abstract)
			if text == "" {
				continue
			}
			photos := make([]string, 0, len(r.Photos))
			for _, p := range r.Photos {
				u := strings.TrimSpace(p.Image.Large.URL)
				if u == "" {
					u = strings.TrimSpace(p.Image.Normal.URL)
				}
				if u != "" {
					photos = append(photos, u)
				}
			}
			out = append(out, Comment{
				ID:            r.ID,
				Text:          text,
				Title:         strings.TrimSpace(r.Title),
				Author:        strings.TrimSpace(r.User.Name),
				AuthorID:      strings.TrimSpace(r.User.ID),
				Rating:        r.Rating.Value,
				CreatedAt:     parseTime(r.CreateTime),
				CommentsCount: r.CommentsCount,
				UsefulCount:   r.UsefulCount,
				URL:           strings.TrimSpace(r.URL),
				Photos:        photos,
				Status:        "review",
			})
		}
		return out, doc.Total, nil
	}

	var doc interestDoc
	path := base + "/interests?type=collect&count=" + strconv.Itoa(count) + "&start=" + strconv.Itoa(start)
	if err := c.getJSON(ctx, path, &doc); err != nil {
		return nil, 0, err
	}
	out := make([]Comment, 0, len(doc.Items))
	for _, it := range doc.Items {
		text := strings.TrimSpace(it.Comment)
		if text == "" {
			continue
		}
		rating := it.Rating.Value
		if rating == 0 && it.Rating.StarCount > 0 {
			rating = it.Rating.StarCount
		}
		out = append(out, Comment{
			ID:          it.ID,
			Text:        text,
			Author:      strings.TrimSpace(it.User.Name),
			AuthorID:    strings.TrimSpace(it.User.ID),
			Rating:      rating,
			CreatedAt:   parseTime(it.CreateTime),
			Status:      strings.TrimSpace(it.Status),
			IPLocation:  strings.TrimSpace(it.IPLocation),
			UsefulCount: it.VoteCount,
		})
	}
	return out, doc.Total, nil
}

// searchDoc is the suggestion response.
type searchDoc struct {
	Subjects struct {
		Total int `json:"total"`
		Items []struct {
			Target struct {
				ID     string `json:"id"`
				Title  string `json:"title"`
				Year   string `json:"year"`
				Cover  string `json:"cover_url"`
				Rating struct {
					Count int     `json:"count"`
					Value float64 `json:"value"`
				} `json:"rating"`
				CardSubtitle string `json:"card_subtitle"`
			} `json:"target"`
			TargetType string `json:"target_type"`
		} `json:"items"`
	} `json:"subjects"`
}

// Search finds subjects by name.
func (c *Client) Search(ctx context.Context, query string, kind Kind) ([]Subject, error) {
	q := strings.TrimSpace(query)
	if q == "" || len(q) > 200 {
		return nil, ErrNotFound
	}
	k, err := NormalizeKind(string(kind))
	if err != nil {
		return nil, err
	}
	var doc searchDoc
	path := "/rexxar/api/v2/search/subjects?q=" + url.QueryEscape(q) + "&type=" + string(k)
	if err := c.getJSON(ctx, path, &doc); err != nil {
		return nil, err
	}
	out := make([]Subject, 0, len(doc.Subjects.Items))
	for _, it := range doc.Subjects.Items {
		t := it.Target
		if t.ID == "" || t.Title == "" || (it.TargetType != "" && it.TargetType != string(k)) {
			continue
		}
		out = append(out, Subject{
			ID:           t.ID,
			Kind:         k,
			Title:        strings.TrimSpace(t.Title),
			Year:         strings.TrimSpace(t.Year),
			Rating:       t.Rating.Value,
			Votes:        t.Rating.Count,
			Cover:        strings.TrimSpace(t.Cover),
			CardSubtitle: strings.TrimSpace(t.CardSubtitle),
		})
	}
	return out, nil
}

// getJSON performs one API call and decodes its body.
func (c *Client) getJSON(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Referer", c.referer)

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusBadRequest:
		return ErrBadRequest
	case resp.StatusCode == http.StatusNotFound:
		return ErrNotFound
	case resp.StatusCode == http.StatusForbidden:
		return ErrBlocked
	case resp.StatusCode == http.StatusTooManyRequests:
		return ErrRateLimited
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

// parseTime reads Douban's Beijing time string.
func parseTime(s string) time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}
	}
	loc := time.FixedZone("CST", 8*3600)
	if t, err := time.ParseInLocation("2006-01-02 15:04:05", s, loc); err == nil {
		return t
	}
	return time.Time{}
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
