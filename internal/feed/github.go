package feed

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/yilong-musk/feedmesh/internal/apperr"
	"github.com/yilong-musk/feedmesh/internal/cachekey"
	"github.com/yilong-musk/feedmesh/internal/github"
)

// GitHub feed bounds. GitHub serves one page per Atom feed and ignores ?page=,
// so the ceiling of each kind is the page size itself: ten releases, twenty
// commits and thirty activity entries. Ten minutes matches the upstream's own
// refresh cadence and keeps the service well inside any anonymous rate limit.
const (
	// DefaultGitHubLimit is the number of entries returned when the caller is silent.
	DefaultGitHubLimit = 20
	// MaxGitHubLimit is the widest answer: one activity page.
	MaxGitHubLimit = github.ActivityLimit

	githubTTL = 10 * time.Minute
)

// GitHubTTL is the cache lifetime of one GitHub feed.
func GitHubTTL() time.Duration { return githubTTL }

// githubExtra is the provider-specific item metadata published under
// item.extra. Kind tells releases, commits, activity and trending entries
// apart.
type githubExtra struct {
	Kind         string   `json:"kind"`
	Tag          string   `json:"tag,omitempty"`
	SHA          string   `json:"sha,omitempty"`
	Ref          string   `json:"ref,omitempty"`
	Verb         string   `json:"verb,omitempty"`
	Period       string   `json:"period,omitempty"`
	Language     string   `json:"language,omitempty"`
	StarsToday   int64    `json:"stars_today,omitempty"`
	StarsTotal   int64    `json:"stars_total,omitempty"`
	Forks        int64    `json:"forks,omitempty"`
	Contributors []string `json:"contributors,omitempty"`
	AgeDays      int      `json:"age_days,omitempty"`
	PerDay       float64  `json:"per_day,omitempty"`
}

// GitHub trending limits. The public listing carries 15-25 cards depending on
// the period and language, and it has no pagination, so 25 is the ceiling.
const (
	// DefaultGitHubTrendingLimit is the number of repositories returned when
	// the caller is silent.
	DefaultGitHubTrendingLimit = github.DefaultTrendingLimit
	// MaxGitHubTrendingLimit is the widest answer: one full listing.
	MaxGitHubTrendingLimit = github.MaxTrendingLimit

	githubTrendingTTL = 30 * time.Minute
)

// GitHubTrendingTTL is the cache lifetime of one trending listing.
func GitHubTrendingTTL() time.Duration { return githubTrendingTTL }

// GetGitHubTrending builds a trending listing for one period, optionally
// filtered to one language.
func (s *Service) GetGitHubTrending(ctx context.Context, period, language string, limit int, refresh bool) (*Feed, error) {
	if s.clients.GitHub == nil {
		return nil, &apperr.Error{Code: apperr.CodeInternal, Message: "github provider is not configured"}
	}
	period, err := github.NormalizePeriod(period)
	if err != nil {
		return nil, githubError(err, "period")
	}
	language, err = github.NormalizeLanguage(language)
	if err != nil {
		return nil, githubError(err, "language")
	}
	if limit <= 0 {
		limit = DefaultGitHubTrendingLimit
	}
	if limit > MaxGitHubTrendingLimit {
		limit = MaxGitHubTrendingLimit
	}

	key := cachekey.GitHub.Key("trending", period+"@"+strings.ToLower(language))
	res, cached, degraded, err := fetchCached(ctx, s, key, githubTrendingTTL, refresh,
		func(ctx context.Context) (*github.TrendingResult, error) {
			// Read the full listing so a narrow first request cannot pin the
			// cache at that width.
			return s.clients.GitHub.Trending(ctx, period, language, github.MaxTrendingLimit)
		})
	if err != nil {
		return nil, githubError(err, "trending "+period)
	}
	return githubTrendingFeed(res, limit, cached, degraded), nil
}

// githubTrendingFeed maps one listing onto the unified feed model. The page
// order is GitHub's own ranking and is preserved.
func githubTrendingFeed(res *github.TrendingResult, limit int, cached, degraded bool) *Feed {
	if res == nil {
		return &Feed{Items: []Item{}, Cached: cached, Degraded: degraded}
	}
	n := len(res.Repos)
	if limit < n {
		n = limit
	}
	items := make([]Item, 0, n)
	for _, repo := range res.Repos[:n] {
		link := safeURLString(repo.URL)
		if link == "" {
			continue
		}
		text := strings.TrimSpace(repo.Description)
		if text == "" {
			text = repo.FullName()
		}
		items = append(items, Item{
			ID:        repo.FullName(),
			Title:     repo.FullName(),
			Text:      text,
			HTML:      githubTrendingHTML(repo),
			URL:       link,
			Images:    []string{},
			CreatedAt: res.FetchedAt.UTC(),
			Extra: githubExtra{
				Kind:         "trending",
				Period:       res.Period,
				Language:     repo.Language,
				StarsToday:   repo.StarsToday,
				StarsTotal:   repo.Stars,
				Forks:        repo.Forks,
				Contributors: repo.Contributors,
			},
		})
	}
	title := "GitHub trending (" + res.Period
	if res.Language != "" {
		title += ", " + res.Language
	}
	title += ")"
	return &Feed{
		UID:         "trending/" + res.Period + "/" + strings.ToLower(res.Language),
		ScreenName:  title,
		Description: "Repositories trending on GitHub (" + res.Period + ")",
		FetchedAt:   res.FetchedAt.UTC(),
		Cached:      cached,
		Degraded:    degraded,
		TitleText:   title,
		LinkText:    res.Link,
		TTL:         int(githubTrendingTTL.Minutes()),
		Items:       items,
	}
}

// commaInt formats a counter with thousands separators the way GitHub does.
func commaInt(n int64) string {
	s := strconv.FormatInt(n, 10)
	if n < 1000 {
		return s
	}
	first := len(s) % 3
	if first == 0 {
		first = 3
	}
	var b strings.Builder
	b.WriteString(s[:first])
	for i := first; i < len(s); i += 3 {
		b.WriteByte(',')
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

// githubTrendingHTML renders one trending card: the description, the language
// and counters, the contributors and a link to the repository.
func githubTrendingHTML(repo github.TrendingRepo) string {
	var b strings.Builder
	if desc := strings.TrimSpace(repo.Description); desc != "" {
		b.WriteString("<p>")
		b.WriteString(EscapeXML(desc))
		b.WriteString("</p>")
	}
	stats := make([]string, 0, 4)
	if repo.Language != "" {
		stats = append(stats, EscapeXML(repo.Language))
	}
	if repo.StarsToday > 0 {
		stats = append(stats, "+"+commaInt(repo.StarsToday)+" stars today")
	}
	stats = append(stats, commaInt(repo.Stars)+" stars", commaInt(repo.Forks)+" forks")
	b.WriteString("<p>")
	b.WriteString(strings.Join(stats, " · "))
	b.WriteString("</p>")
	if len(repo.Contributors) > 0 {
		b.WriteString("<p>Built by ")
		for i, name := range repo.Contributors {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(`<a href="https://github.com/`)
			b.WriteString(EscapeXML(name))
			b.WriteString(`">`)
			b.WriteString(EscapeXML(name))
			b.WriteString("</a>")
		}
		b.WriteString("</p>")
	}
	b.WriteString(`<p><a href="`)
	b.WriteString(EscapeXML(repo.URL))
	b.WriteString(`">View repository on GitHub</a></p>`)
	return b.String()
}

// GitHub discovery limits. Both listings are Search API pages; the new list
// is capped at 30 entries and the rising list is filtered before it is sorted.
const (
	// DefaultGitHubDiscoveryLimit is the number of repositories returned when
	// the caller is silent.
	DefaultGitHubDiscoveryLimit = github.SearchDefaultLimit
	// MaxGitHubDiscoveryLimit caps one listing response.
	MaxGitHubDiscoveryLimit = github.SearchMaxLimit

	githubDiscoveryTTL = 30 * time.Minute
)

// GitHubDiscoveryTTL is the cache lifetime of one discovery listing.
func GitHubDiscoveryTTL() time.Duration { return githubDiscoveryTTL }

// GetGitHubNew builds the "created in the last week" listing.
func (s *Service) GetGitHubNew(ctx context.Context, limit int, refresh bool) (*Feed, error) {
	return s.getGitHubDiscovery(ctx, "new", limit, refresh, func(ctx context.Context, n int) (*github.SearchResult, error) {
		return s.clients.GitHub.NewRepos(ctx, n)
	})
}

// GetGitHubRising builds the "young but rising" listing.
func (s *Service) GetGitHubRising(ctx context.Context, limit int, refresh bool) (*Feed, error) {
	return s.getGitHubDiscovery(ctx, "rising", limit, refresh, func(ctx context.Context, n int) (*github.SearchResult, error) {
		return s.clients.GitHub.RisingRepos(ctx, n)
	})
}

// getGitHubDiscovery shares the cache, clamping and mapping of both listings.
func (s *Service) getGitHubDiscovery(ctx context.Context, kind string, limit int, refresh bool,
	fetch func(context.Context, int) (*github.SearchResult, error)) (*Feed, error) {

	if s.clients.GitHub == nil {
		return nil, &apperr.Error{Code: apperr.CodeInternal, Message: "github provider is not configured"}
	}
	if limit <= 0 {
		limit = DefaultGitHubDiscoveryLimit
	}
	if limit > MaxGitHubDiscoveryLimit {
		limit = MaxGitHubDiscoveryLimit
	}
	key := cachekey.GitHub.Key(kind)
	res, cached, degraded, err := fetchCached(ctx, s, key, githubDiscoveryTTL, refresh,
		func(ctx context.Context) (*github.SearchResult, error) {
			return fetch(ctx, github.SearchMaxLimit)
		})
	if err != nil {
		return nil, githubError(err, kind)
	}
	return githubDiscoveryFeed(res, limit, cached, degraded), nil
}

// githubDiscoveryFeed maps one Search API listing onto the unified feed model.
func githubDiscoveryFeed(res *github.SearchResult, limit int, cached, degraded bool) *Feed {
	if res == nil {
		return &Feed{Items: []Item{}, Cached: cached, Degraded: degraded}
	}
	n := len(res.Repos)
	if limit < n {
		n = limit
	}
	items := make([]Item, 0, n)
	for _, repo := range res.Repos[:n] {
		link := safeURLString(repo.URL)
		if link == "" {
			continue
		}
		text := strings.TrimSpace(repo.Description)
		if text == "" {
			text = repo.FullName
		}
		extra := githubExtra{
			Kind:       res.Kind,
			Language:   repo.Language,
			StarsTotal: repo.Stars,
			Forks:      repo.Forks,
			AgeDays:    repo.AgeDays,
			PerDay:     repo.PerDay,
		}
		items = append(items, Item{
			ID:        repo.FullName,
			Title:     repo.FullName,
			Text:      text,
			HTML:      githubDiscoveryHTML(repo, res.Kind),
			URL:       link,
			Images:    []string{},
			CreatedAt: repo.CreatedAt.UTC(),
			Extra:     extra,
		})
	}
	title := "GitHub new repositories (" + strconv.Itoa(github.NewWindowDays) + " days)"
	if res.Kind == "rising" {
		title = "GitHub rising repositories"
	}
	return &Feed{
		UID:         res.Kind,
		ScreenName:  title,
		Description: githubDiscoveryDescription(res.Kind),
		FetchedAt:   res.FetchedAt.UTC(),
		Cached:      cached,
		Degraded:    degraded,
		TitleText:   title,
		LinkText:    res.Link,
		TTL:         int(githubDiscoveryTTL.Minutes()),
		Items:       items,
	}
}

// githubDiscoveryDescription is the channel description of one listing.
func githubDiscoveryDescription(kind string) string {
	if kind == "rising" {
		return "Young GitHub repositories gaining stars fastest per day"
	}
	return "GitHub repositories created in the last " + strconv.Itoa(github.NewWindowDays) + " days"
}

// githubDiscoveryHTML renders one discovery card: the description, counters
// and the repository link.
func githubDiscoveryHTML(repo github.SearchRepo, kind string) string {
	var b strings.Builder
	if desc := strings.TrimSpace(repo.Description); desc != "" {
		b.WriteString("<p>")
		b.WriteString(EscapeXML(desc))
		b.WriteString("</p>")
	}
	stats := make([]string, 0, 5)
	if repo.Language != "" {
		stats = append(stats, EscapeXML(repo.Language))
	}
	stats = append(stats, commaInt(repo.Stars)+" stars", commaInt(repo.Forks)+" forks")
	if kind == "rising" && repo.AgeDays > 0 {
		stats = append(stats, strconv.Itoa(repo.AgeDays)+" days old")
		stats = append(stats, "+"+strconv.FormatFloat(repo.PerDay, 'f', 1, 64)+"/day")
	}
	b.WriteString("<p>")
	b.WriteString(strings.Join(stats, " · "))
	b.WriteString("</p>")
	b.WriteString(`<p><a href="`)
	b.WriteString(EscapeXML(repo.URL))
	b.WriteString(`">View repository on GitHub</a></p>`)
	return b.String()
}
func (s *Service) GetGitHubReleases(ctx context.Context, owner, repo string, limit int, refresh bool) (*Feed, error) {
	if s.clients.GitHub == nil {
		return nil, &apperr.Error{Code: apperr.CodeInternal, Message: "github provider is not configured"}
	}
	owner, err := github.NormalizeOwner(owner)
	if err != nil {
		return nil, githubError(err, "owner")
	}
	repo, err = github.NormalizeRepo(repo)
	if err != nil {
		return nil, githubError(err, "repository")
	}
	limit = clampGitHubLimit(limit)

	key := cachekey.GitHub.Key("releases", strings.ToLower(owner)+"/"+strings.ToLower(repo))
	res, cached, degraded, err := fetchCached(ctx, s, key, githubTTL, refresh,
		func(ctx context.Context) (*github.Result, error) {
			// Always read the full page so a narrow first request does not
			// pin the cache at that width.
			return s.clients.GitHub.Releases(ctx, owner, repo, github.ReleasesLimit)
		})
	if err != nil {
		return nil, githubError(err, owner+"/"+repo)
	}
	return githubFeed(res, limit, cached, degraded), nil
}

// GetGitHubCommits builds a commit feed for one branch or tag; an empty ref
// means the repository's default branch.
func (s *Service) GetGitHubCommits(ctx context.Context, owner, repo, ref string, limit int, refresh bool) (*Feed, error) {
	if s.clients.GitHub == nil {
		return nil, &apperr.Error{Code: apperr.CodeInternal, Message: "github provider is not configured"}
	}
	owner, err := github.NormalizeOwner(owner)
	if err != nil {
		return nil, githubError(err, "owner")
	}
	repo, err = github.NormalizeRepo(repo)
	if err != nil {
		return nil, githubError(err, "repository")
	}
	if ref != "" {
		ref, err = github.NormalizeRef(ref)
		if err != nil {
			return nil, githubError(err, "ref")
		}
	}
	limit = clampGitHubLimit(limit)

	key := cachekey.GitHub.Key("commits", strings.ToLower(owner)+"/"+strings.ToLower(repo)+"@"+ref)
	res, cached, degraded, err := fetchCached(ctx, s, key, githubTTL, refresh,
		func(ctx context.Context) (*github.Result, error) {
			return s.clients.GitHub.Commits(ctx, owner, repo, ref, github.CommitsLimit)
		})
	if err != nil {
		return nil, githubError(err, owner+"/"+repo)
	}
	return githubFeed(res, limit, cached, degraded), nil
}

// GetGitHubActivity builds one user's public activity feed.
func (s *Service) GetGitHubActivity(ctx context.Context, user string, limit int, refresh bool) (*Feed, error) {
	if s.clients.GitHub == nil {
		return nil, &apperr.Error{Code: apperr.CodeInternal, Message: "github provider is not configured"}
	}
	user, err := github.NormalizeUser(user)
	if err != nil {
		return nil, githubError(err, "user")
	}
	limit = clampGitHubLimit(limit)

	key := cachekey.GitHub.Key("activity", strings.ToLower(user))
	res, cached, degraded, err := fetchCached(ctx, s, key, githubTTL, refresh,
		func(ctx context.Context) (*github.Result, error) {
			return s.clients.GitHub.Activity(ctx, user, github.ActivityLimit)
		})
	if err != nil {
		return nil, githubError(err, user)
	}
	return githubFeed(res, limit, cached, degraded), nil
}

// clampGitHubLimit applies the shared default and ceiling.
func clampGitHubLimit(limit int) int {
	if limit <= 0 {
		return DefaultGitHubLimit
	}
	if limit > MaxGitHubLimit {
		return MaxGitHubLimit
	}
	return limit
}

// githubFeed maps one provider read onto the unified feed model.
func githubFeed(res *github.Result, limit int, cached, degraded bool) *Feed {
	if res == nil {
		return &Feed{Items: []Item{}, Cached: cached, Degraded: degraded}
	}
	n := len(res.Entries)
	if limit < n {
		n = limit
	}
	items := make([]Item, 0, n)
	for _, e := range res.Entries[:n] {
		link := safeURLString(e.URL)
		if link == "" {
			continue
		}
		title := strings.TrimSpace(e.Title)
		if title == "" {
			title = "(no content)"
		}
		created := e.Updated
		if created.IsZero() {
			created = res.FetchedAt
		}
		id := strings.TrimSpace(e.ID)
		if id == "" {
			id = link
		}
		items = append(items, Item{
			ID:        id,
			Title:     title,
			Author:    strings.TrimSpace(e.Author),
			Text:      HTMLToText(e.Content),
			HTML:      NormalizeHTMLBase(e.Content, "https://github.com"),
			URL:       link,
			Images:    []string{},
			CreatedAt: created.UTC(),
			Extra: githubExtra{
				Kind: string(res.Kind),
				Tag:  e.Tag,
				SHA:  e.SHA,
				Ref:  res.Ref,
				Verb: e.Verb,
			},
		})
	}
	return &Feed{
		UID:         githubUID(res),
		ScreenName:  res.Title,
		Description: githubDescription(res),
		FetchedAt:   res.FetchedAt.UTC(),
		Cached:      cached,
		Degraded:    degraded,
		TitleText:   res.Title,
		LinkText:    res.Link,
		TTL:         int(githubTTL.Minutes()),
		Items:       items,
	}
}

// githubUID is the cache-visible identity of one feed.
func githubUID(res *github.Result) string {
	switch res.Kind {
	case github.KindReleases:
		return res.Owner + "/" + res.Repo + "/releases"
	case github.KindCommits:
		uid := res.Owner + "/" + res.Repo + "/commits"
		if res.Ref != "" {
			uid += "/" + res.Ref
		}
		return uid
	case github.KindActivity:
		return res.User
	default:
		return res.Title
	}
}

// githubDescription is the channel description.
func githubDescription(res *github.Result) string {
	switch res.Kind {
	case github.KindReleases:
		return "Release notes for " + res.Owner + "/" + res.Repo
	case github.KindCommits:
		if res.Ref != "" {
			return "Commits on " + res.Owner + "/" + res.Repo + " (" + res.Ref + ")"
		}
		return "Commits on " + res.Owner + "/" + res.Repo
	case github.KindActivity:
		return "Public activity of " + res.User + " on GitHub"
	default:
		return res.Title
	}
}

// githubError classifies a provider failure for the HTTP layer.
func githubError(err error, target string) error {
	if err == nil {
		return nil
	}
	var we *apperr.Error
	if errors.As(err, &we) {
		return err
	}
	switch {
	case errors.Is(err, github.ErrInvalidOwner), errors.Is(err, github.ErrInvalidRepo),
		errors.Is(err, github.ErrInvalidUser), errors.Is(err, github.ErrInvalidRef),
		errors.Is(err, github.ErrInvalidPeriod), errors.Is(err, github.ErrInvalidLanguage):
		return &apperr.Error{Code: apperr.CodeBadRequest, Message: fmt.Sprintf("invalid github target %q", target), Err: err}
	case errors.Is(err, github.ErrNotFound):
		return &apperr.Error{Code: apperr.CodeUserNotFound, Message: "github target " + target + " not found", Err: err}
	case errors.Is(err, github.ErrRateLimited):
		return &apperr.Error{Code: apperr.CodeRateLimited, Message: "github rate limited", Err: err}
	case errors.Is(err, github.ErrBlocked):
		return &apperr.Error{Code: apperr.CodeUpstreamBlocked, Message: "github blocked the request for " + target, Err: err}
	case errors.Is(err, github.ErrNotAtom), errors.Is(err, github.ErrBadFeed), errors.Is(err, github.ErrUpstream),
		errors.Is(err, github.ErrSearchUnavailable):
		return &apperr.Error{Code: apperr.CodeUpstreamUnavailable, Message: "github feed for " + target + " is unavailable", Err: err}
	case errors.Is(err, context.DeadlineExceeded):
		return &apperr.Error{Code: apperr.CodeTimeout, Message: "github feed timed out", Err: err}
	default:
		return &apperr.Error{Code: apperr.CodeNetwork, Message: err.Error(), Err: err}
	}
}
