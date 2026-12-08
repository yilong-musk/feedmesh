package feed

import (
	"context"
	"errors"
	"fmt"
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
// item.extra. Kind tells releases, commits and activity entries apart.
type githubExtra struct {
	Kind string `json:"kind"`
	Tag  string `json:"tag,omitempty"`
	SHA  string `json:"sha,omitempty"`
	Ref  string `json:"ref,omitempty"`
	Verb string `json:"verb,omitempty"`
}

// GetGitHubReleases builds a repository release feed.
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
		errors.Is(err, github.ErrInvalidUser), errors.Is(err, github.ErrInvalidRef):
		return &apperr.Error{Code: apperr.CodeBadRequest, Message: fmt.Sprintf("invalid github target %q", target), Err: err}
	case errors.Is(err, github.ErrNotFound):
		return &apperr.Error{Code: apperr.CodeUserNotFound, Message: "github target " + target + " not found", Err: err}
	case errors.Is(err, github.ErrRateLimited):
		return &apperr.Error{Code: apperr.CodeRateLimited, Message: "github rate limited", Err: err}
	case errors.Is(err, github.ErrBlocked):
		return &apperr.Error{Code: apperr.CodeUpstreamBlocked, Message: "github blocked the request for " + target, Err: err}
	case errors.Is(err, github.ErrNotAtom), errors.Is(err, github.ErrBadFeed), errors.Is(err, github.ErrUpstream):
		return &apperr.Error{Code: apperr.CodeUpstreamUnavailable, Message: "github feed for " + target + " is unavailable", Err: err}
	case errors.Is(err, context.DeadlineExceeded):
		return &apperr.Error{Code: apperr.CodeTimeout, Message: "github feed timed out", Err: err}
	default:
		return &apperr.Error{Code: apperr.CodeNetwork, Message: err.Error(), Err: err}
	}
}
