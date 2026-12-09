package github

import (
	"context"
	"errors"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Trending is GitHub's HTML trending listing. It has no API and no feed, so
// the page is parsed; the card shape is asserted by the tests and an empty
// parse is reported as an error instead of caching an empty listing.

// Trending periods GitHub accepts in ?since=.
const (
	PeriodDaily   = "daily"
	PeriodWeekly  = "weekly"
	PeriodMonthly = "monthly"
)

// Trending limits. The listing carries 15-25 cards depending on the period and
// language, and there is no pagination.
const (
	// DefaultTrendingLimit is the number of repositories returned when the
	// caller is silent.
	DefaultTrendingLimit = 10
	// MaxTrendingLimit is the widest answer: one full listing.
	MaxTrendingLimit = 25
)

// Errors specific to the trending listing.
var (
	// ErrInvalidPeriod means the period is not daily, weekly or monthly.
	ErrInvalidPeriod = errors.New("invalid github trending period")
	// ErrInvalidLanguage means the language filter is malformed.
	ErrInvalidLanguage = errors.New("invalid github trending language")
	// ErrBadTrendingPage means the page carried no parsable repository cards.
	ErrBadTrendingPage = errors.New("github trending page could not be parsed")
)

// TrendingRepo is one card on the trending page.
type TrendingRepo struct {
	Owner        string
	Repo         string
	Description  string
	Language     string
	Stars        int64
	Forks        int64
	StarsToday   int64
	Contributors []string
	URL          string
}

// FullName is "owner/repo".
func (r TrendingRepo) FullName() string { return r.Owner + "/" + r.Repo }

// TrendingResult is one listing read.
type TrendingResult struct {
	Period    string         `json:"period"`
	Language  string         `json:"language,omitempty"`
	Link      string         `json:"link"`
	FetchedAt time.Time      `json:"fetched_at"`
	Repos     []TrendingRepo `json:"repos"`
}

// NormalizePeriod accepts daily, weekly or monthly; an empty value means daily.
func NormalizePeriod(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", PeriodDaily:
		return PeriodDaily, nil
	case PeriodWeekly:
		return PeriodWeekly, nil
	case PeriodMonthly:
		return PeriodMonthly, nil
	default:
		return "", ErrInvalidPeriod
	}
}

// languageRE is the shape of a GitHub language slug. GitHub accepts "c++",
// "c#", "objective-c" and plain names; the allowlist covers every one and
// keeps path tricks out.
var languageRE = regexp.MustCompile(`^[A-Za-z0-9+#._ -]{1,40}$`)

// NormalizeLanguage accepts a bare language name and returns it trim
// surrounded; an empty value means all languages.
func NormalizeLanguage(raw string) (string, error) {
	lang := strings.TrimSpace(raw)
	if lang == "" {
		return "", nil
	}
	if !languageRE.MatchString(lang) {
		return "", ErrInvalidLanguage
	}
	return lang, nil
}

// Trending reads the public trending listing for one period, optionally
// filtered to one language.
func (c *Client) Trending(ctx context.Context, period, language string, limit int) (*TrendingResult, error) {
	period, err := NormalizePeriod(period)
	if err != nil {
		return nil, err
	}
	language, err = NormalizeLanguage(language)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = DefaultTrendingLimit
	}
	if limit > MaxTrendingLimit {
		limit = MaxTrendingLimit
	}

	path := "/trending"
	link := DefaultBaseURL + "/trending?since=" + period
	if language != "" {
		path += "/" + url.PathEscape(language)
		link += "&language=" + url.QueryEscape(language)
	}
	path += "?since=" + period

	body, err := c.getHTML(ctx, path)
	if err != nil {
		return nil, err
	}
	repos, err := parseTrending(body)
	if err != nil {
		return nil, err
	}
	if len(repos) > limit {
		repos = repos[:limit]
	}
	return &TrendingResult{
		Period:    period,
		Language:  language,
		Link:      link,
		FetchedAt: c.now().UTC(),
		Repos:     repos,
	}, nil
}

var (
	trendingCard     = regexp.MustCompile(`(?s)<article class="Box-row">(.*?)</article>`)
	trendingHeading  = regexp.MustCompile(`(?s)<h2[^>]*class="h3 lh-condensed"[^>]*>(.*?)</h2>`)
	trendingRepoHref = regexp.MustCompile(`href="/([^"/]+)/([^"/]+)"`)
	trendingDesc     = regexp.MustCompile(`(?s)<p class="col-9[^"]*"[^>]*>(.*?)</p>`)
	trendingLang     = regexp.MustCompile(`itemprop="programmingLanguage"[^>]*>([^<]+)<`)
	trendingStars    = regexp.MustCompile(`(?s)href="[^"]*/stargazers"[^>]*>.*?([\d,]+)\s*</a>`)
	trendingForks    = regexp.MustCompile(`(?s)href="[^"]*/forks"[^>]*>.*?([\d,]+)\s*</a>`)
	trendingToday    = regexp.MustCompile(`([\d,]+)\s+stars today`)
	trendingUser     = regexp.MustCompile(`data-hovercard-url="/users/([^/"]+)/hovercard"`)
	trendingApp      = regexp.MustCompile(`href="/apps/([^"/]+)"`)
	trendingTag      = regexp.MustCompile(`(?s)<[^>]*>`)
)

// parseTrending turns the listing page into cards. An unrecognised page shape
// fails instead of returning an empty feed, so a GitHub layout change is loud.
func parseTrending(body []byte) ([]TrendingRepo, error) {
	cards := trendingCard.FindAllSubmatch(body, -1)
	if len(cards) == 0 {
		return nil, ErrBadTrendingPage
	}
	repos := make([]TrendingRepo, 0, len(cards))
	for _, card := range cards {
		block := string(card[1])
		heading := trendingHeading.FindStringSubmatch(block)
		if heading == nil {
			continue
		}
		href := trendingRepoHref.FindStringSubmatch(heading[1])
		if href == nil {
			continue
		}
		repo := TrendingRepo{
			Owner:        strings.TrimSpace(href[1]),
			Repo:         strings.TrimSpace(href[2]),
			URL:          DefaultBaseURL + "/" + strings.TrimSpace(href[1]) + "/" + strings.TrimSpace(href[2]),
			Contributors: []string{},
		}
		if desc := trendingDesc.FindStringSubmatch(block); desc != nil {
			repo.Description = collapseSpace(html.UnescapeString(trendingTag.ReplaceAllString(desc[1], " ")))
		}
		if lang := trendingLang.FindStringSubmatch(block); lang != nil {
			repo.Language = strings.TrimSpace(html.UnescapeString(lang[1]))
		}
		if stars := trendingStars.FindStringSubmatch(block); stars != nil {
			repo.Stars = parseCount(stars[1])
		}
		if forks := trendingForks.FindStringSubmatch(block); forks != nil {
			repo.Forks = parseCount(forks[1])
		}
		if today := trendingToday.FindStringSubmatch(block); today != nil {
			repo.StarsToday = parseCount(today[1])
		}
		repo.Contributors = trendingContributors(block)
		if repo.Owner == "" || repo.Repo == "" {
			continue
		}
		repos = append(repos, repo)
	}
	if len(repos) == 0 {
		return nil, ErrBadTrendingPage
	}
	return repos, nil
}

// trendingContributors returns the "Built by" logins in page order, without
// duplicates and capped at five.
func trendingContributors(block string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, 5)
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] || len(out) >= 5 {
			return
		}
		seen[name] = true
		out = append(out, name)
	}
	for _, m := range trendingUser.FindAllStringSubmatch(block, -1) {
		add(m[1])
	}
	for _, m := range trendingApp.FindAllStringSubmatch(block, -1) {
		add(m[1])
	}
	return out
}

// parseCount reads a page counter such as "62,236".
func parseCount(raw string) int64 {
	raw = strings.ReplaceAll(strings.TrimSpace(raw), ",", "")
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0
	}
	return n
}
