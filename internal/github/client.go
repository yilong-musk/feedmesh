// Package github reads GitHub's public Atom feeds.
//
// Three endpoints answer anonymously, with no token and no browser:
//
//	/{owner}/{repo}/releases.atom       releases, newest first
//	/{owner}/{repo}/commits/{ref}.atom  commits on a branch or tag
//	/{user}.atom                        a user's public activity
//
// Each endpoint serves one page and ignores ?page=, so a reader gets the latest
// ten releases, twenty commits or thirty activity entries and no history.
// The activity feed stamps times as "2006-01-02 15:04:05 -0700" while the repo
// feeds use RFC 3339; parseTime accepts both.
package github

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/yilong-musk/feedmesh/internal/upstream"
)

// DefaultBaseURL is the public site. Tests point BaseURL at an httptest
// server, which keeps the same path shape.
const DefaultBaseURL = "https://github.com"

// DefaultAPIBaseURL is the Search API host.
const DefaultAPIBaseURL = "https://api.github.com"

// Page sizes. GitHub serves one page per feed and offers no cursor, so these
// are hard ceilings rather than defaults the caller may raise.
const (
	// ReleasesLimit is how many releases one feed slice carries.
	ReleasesLimit = 10
	// CommitsLimit is how many commits one feed slice carries.
	CommitsLimit = 20
	// ActivityLimit is how many public activity entries one feed carries.
	ActivityLimit = 30
)

// userAgent is a desktop browser UA. The Atom endpoints answer plain Go
// clients today, but the edge varies by UA and a browser shape is the one the
// site is tested against.
const userAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

// Errors callers map onto HTTP responses.
var (
	// ErrInvalidOwner means the owner name is malformed.
	ErrInvalidOwner = errors.New("invalid github owner")
	// ErrInvalidRepo means the repository name is malformed.
	ErrInvalidRepo = errors.New("invalid github repository")
	// ErrInvalidUser means the user name is malformed.
	ErrInvalidUser = errors.New("invalid github user")
	// ErrInvalidRef means the branch or tag name is malformed.
	ErrInvalidRef = errors.New("invalid github ref")
	// ErrNotFound means the repository or user does not exist.
	ErrNotFound = errors.New("github target not found")
	// ErrNotAtom means the path exists but serves no Atom feed (HTTP 406).
	ErrNotAtom = errors.New("github path serves no atom feed")
	// ErrRateLimited means GitHub asked us to slow down.
	ErrRateLimited = errors.New("github rate limited")
	// ErrBlocked means the edge refused the request (403).
	ErrBlocked = errors.New("github request blocked")
	// ErrUpstream means the endpoint answered with an unusable status.
	ErrUpstream = errors.New("github upstream unavailable")
	// ErrBadFeed means the body parsed as XML but is not an Atom feed.
	ErrBadFeed = errors.New("github atom feed could not be parsed")
)

// Config tunes a Client.
type Config struct {
	// BaseURL replaces the public host; tests and mirrors use it.
	BaseURL string
	// APIBaseURL replaces the Search API host; tests point it at the same
	// fake server.
	APIBaseURL string
	Timeout    time.Duration
	UserAgent  string
	// Token is an optional fallback for Search API requests. Calls go
	// anonymous first; when that budget is exhausted (403 with remaining 0,
	// or 429) and a token is set, the request is retried once with it. Empty
	// keeps pure anonymous behavior. HTML and Atom reads never send it.
	Token string
}

// Client reads GitHub's public Atom feeds and Search API. It is safe for
// concurrent use.
type Client struct {
	base    string
	apiBase string
	ua      string
	token   string
	http    *http.Client
	now     func() time.Time
}

// New builds a Client with production defaults.
func New(cfg Config) *Client {
	if cfg.BaseURL == "" {
		cfg.BaseURL = DefaultBaseURL
	}
	if cfg.APIBaseURL == "" {
		cfg.APIBaseURL = DefaultAPIBaseURL
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 15 * time.Second
	}
	if cfg.UserAgent == "" {
		cfg.UserAgent = userAgent
	}
	return &Client{
		base:    strings.TrimRight(cfg.BaseURL, "/"),
		apiBase: strings.TrimRight(cfg.APIBaseURL, "/"),
		ua:      cfg.UserAgent,
		token:   strings.TrimSpace(cfg.Token),
		http:    &http.Client{Timeout: cfg.Timeout},
		now:     time.Now,
	}
}

// Kind names the feed a Result came from.
type Kind string

// Feed kinds.
const (
	KindReleases Kind = "releases"
	KindCommits  Kind = "commits"
	KindActivity Kind = "activity"
)

// Entry is one Atom entry, already normalised.
type Entry struct {
	// ID is the Atom id, usually a tag: URI.
	ID string
	// Title is the entry title with runs of whitespace collapsed.
	Title string
	// URL is the human-facing page.
	URL string
	// Author is the GitHub account that produced the entry.
	Author string
	// Content is the HTML body supplied by GitHub, unsanitised.
	Content string
	// Updated is the entry timestamp in UTC.
	Updated time.Time
	// Tag is set for release entries (v1.2.3).
	Tag string
	// SHA is set for commit entries.
	SHA string
	// Verb is set for activity entries (pushed, opened, starred, ...).
	Verb string
}

// Result is one feed read: the channel metadata plus its entries.
type Result struct {
	Kind      Kind      `json:"kind"`
	Owner     string    `json:"owner,omitempty"`
	Repo      string    `json:"repo,omitempty"`
	Ref       string    `json:"ref,omitempty"`
	User      string    `json:"user,omitempty"`
	Title     string    `json:"title"`
	Link      string    `json:"link"`
	FetchedAt time.Time `json:"fetched_at"`
	Entries   []Entry   `json:"entries"`
}

// nameRE is the shape GitHub uses for owners, repositories and user names.
// Letters, digits, dot, underscore and hyphen cover every live account, and a
// leading alphanumeric keeps ".." and ".git" style path tricks out.
var nameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)

// refSegmentRE is the shape of one ref path segment. Git allows no space or
// control character in a ref name; the allowlist is narrower still.
var refSegmentRE = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)

// NormalizeOwner accepts a bare owner name and returns it unchanged.
func NormalizeOwner(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if !nameRE.MatchString(name) {
		return "", ErrInvalidOwner
	}
	return name, nil
}

// NormalizeRepo accepts a bare repository name and returns it unchanged.
func NormalizeRepo(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if !nameRE.MatchString(name) {
		return "", ErrInvalidRepo
	}
	return name, nil
}

// NormalizeUser accepts a bare user name, an @handle, or a profile URL and
// returns the bare name.
func NormalizeUser(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	name = strings.TrimPrefix(name, "https://")
	name = strings.TrimPrefix(name, "http://")
	name = strings.TrimPrefix(name, "www.")
	name = strings.TrimPrefix(name, "github.com/")
	name = strings.Trim(name, "/")
	name = strings.TrimPrefix(name, "@")
	if !nameRE.MatchString(name) {
		return "", ErrInvalidUser
	}
	return name, nil
}

// NormalizeRef accepts a branch or tag name, with or without the refs/heads/
// or refs/tags/ prefix, and rejects path traversal.
func NormalizeRef(raw string) (string, error) {
	ref := strings.TrimSpace(raw)
	ref = strings.TrimPrefix(ref, "refs/heads/")
	ref = strings.TrimPrefix(ref, "refs/tags/")
	ref = strings.Trim(ref, "/")
	if ref == "" {
		return "", ErrInvalidRef
	}
	for _, seg := range strings.Split(ref, "/") {
		if seg == "." || seg == ".." || !refSegmentRE.MatchString(seg) {
			return "", ErrInvalidRef
		}
	}
	return ref, nil
}

// Releases reads the repository release feed.
func (c *Client) Releases(ctx context.Context, owner, repo string, limit int) (*Result, error) {
	owner, err := NormalizeOwner(owner)
	if err != nil {
		return nil, err
	}
	repo, err = NormalizeRepo(repo)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = ReleasesLimit
	}
	if limit > ReleasesLimit {
		limit = ReleasesLimit
	}

	body, err := c.get(ctx, "/"+owner+"/"+repo+"/releases.atom")
	if err != nil {
		return nil, err
	}
	doc, err := parseAtom(body)
	if err != nil {
		return nil, err
	}
	res := &Result{
		Kind:      KindReleases,
		Owner:     owner,
		Repo:      repo,
		Title:     owner + "/" + repo + " releases",
		Link:      c.base + "/" + owner + "/" + repo + "/releases",
		FetchedAt: c.now().UTC(),
		Entries:   make([]Entry, 0, len(doc.Entries)),
	}
	for _, e := range doc.Entries {
		entry := convert(e)
		entry.Tag = tagFromLink(entry.URL)
		res.Entries = append(res.Entries, entry)
	}
	if len(res.Entries) > limit {
		res.Entries = res.Entries[:limit]
	}
	return res, nil
}

// Commits reads the commit feed of one branch or tag; an empty ref means the
// repository's default branch.
func (c *Client) Commits(ctx context.Context, owner, repo, ref string, limit int) (*Result, error) {
	owner, err := NormalizeOwner(owner)
	if err != nil {
		return nil, err
	}
	repo, err = NormalizeRepo(repo)
	if err != nil {
		return nil, err
	}
	path := "/" + owner + "/" + repo + "/commits.atom"
	link := c.base + "/" + owner + "/" + repo + "/commits"
	if ref != "" {
		ref, err = NormalizeRef(ref)
		if err != nil {
			return nil, err
		}
		path = "/" + owner + "/" + repo + "/commits/" + escapeRef(ref) + ".atom"
		link = c.base + "/" + owner + "/" + repo + "/commits/" + escapeRef(ref)
	}
	if limit <= 0 {
		limit = CommitsLimit
	}
	if limit > CommitsLimit {
		limit = CommitsLimit
	}

	body, err := c.get(ctx, path)
	if err != nil {
		return nil, err
	}
	doc, err := parseAtom(body)
	if err != nil {
		return nil, err
	}
	title := owner + "/" + repo + " commits"
	if ref != "" {
		title += " (" + ref + ")"
	}
	res := &Result{
		Kind:      KindCommits,
		Owner:     owner,
		Repo:      repo,
		Ref:       ref,
		Title:     title,
		Link:      link,
		FetchedAt: c.now().UTC(),
		Entries:   make([]Entry, 0, len(doc.Entries)),
	}
	for _, e := range doc.Entries {
		entry := convert(e)
		entry.SHA = shaFromLink(entry.URL)
		res.Entries = append(res.Entries, entry)
	}
	if len(res.Entries) > limit {
		res.Entries = res.Entries[:limit]
	}
	return res, nil
}

// Activity reads one user's public activity feed.
func (c *Client) Activity(ctx context.Context, user string, limit int) (*Result, error) {
	user, err := NormalizeUser(user)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = ActivityLimit
	}
	if limit > ActivityLimit {
		limit = ActivityLimit
	}

	body, err := c.get(ctx, "/"+user+".atom")
	if err != nil {
		return nil, err
	}
	doc, err := parseAtom(body)
	if err != nil {
		return nil, err
	}
	res := &Result{
		Kind:      KindActivity,
		User:      user,
		Title:     user + " on GitHub",
		Link:      c.base + "/" + user,
		FetchedAt: c.now().UTC(),
		Entries:   make([]Entry, 0, len(doc.Entries)),
	}
	for _, e := range doc.Entries {
		entry := convert(e)
		entry.Verb = verbFromTitle(entry.Title)
		res.Entries = append(res.Entries, entry)
	}
	if len(res.Entries) > limit {
		res.Entries = res.Entries[:limit]
	}
	return res, nil
}

// get fetches one Atom path and maps the status onto a provider error.
func (c *Client) get(ctx context.Context, path string) ([]byte, error) {
	return c.fetch(ctx, path, "application/atom+xml, application/xml;q=0.9, */*;q=0.8")
}

// getHTML fetches one HTML page (the trending listing) with the same status
// mapping as get.
func (c *Client) getHTML(ctx context.Context, path string) ([]byte, error) {
	return c.fetch(ctx, path, "text/html,application/xhtml+xml;q=0.9,*/*;q=0.8")
}

// fetch performs one GET and maps the status onto a provider error.
func (c *Client) fetch(ctx context.Context, path, accept string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Accept", accept)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("github request failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := upstream.ReadBody(resp.Body, 8<<20)
	if err != nil {
		return nil, fmt.Errorf("github read failed: %w", err)
	}
	if resp.StatusCode == http.StatusOK {
		return body, nil
	}
	switch resp.StatusCode {
	case http.StatusNotFound:
		return nil, ErrNotFound
	case http.StatusNotAcceptable:
		return nil, ErrNotAtom
	case http.StatusTooManyRequests:
		return nil, ErrRateLimited
	case http.StatusForbidden:
		return nil, ErrBlocked
	default:
		return nil, fmt.Errorf("%w: HTTP %d", ErrUpstream, resp.StatusCode)
	}
}

// atomDoc is the subset of an Atom feed this package reads. The feed fields
// live at the top level because encoding/xml does not match a nested struct
// tag against a default-namespaced root element.
type atomDoc struct {
	XMLName xml.Name
	Title   string      `xml:"title"`
	Entries []atomEntry `xml:"entry"`
}

// atomEntry is one Atom entry. GitHub's activity timestamps are not RFC 3339,
// which parseTime handles.
type atomEntry struct {
	ID      string `xml:"id"`
	Title   string `xml:"title"`
	Updated string `xml:"updated"`
	Content struct {
		Type string `xml:"type,attr"`
		Body string `xml:",chardata"`
	} `xml:"content"`
	Author struct {
		Name string `xml:"name"`
	} `xml:"author"`
	Links []struct {
		Rel  string `xml:"rel,attr"`
		Type string `xml:"type,attr"`
		Href string `xml:"href,attr"`
	} `xml:"link"`
}

// parseAtom decodes an Atom document. GitHub serves a valid empty feed for a
// repository without releases, so an empty entry list is not an error.
func parseAtom(body []byte) (*atomDoc, error) {
	var doc atomDoc
	if err := xml.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadFeed, err)
	}
	if doc.Title == "" && len(doc.Entries) == 0 {
		// A 200 HTML shell has no <feed> element and would unmarshal into an
		// empty struct without an error; treat it as a parse failure instead
		// of caching an empty feed.
		if !strings.Contains(string(body), "<feed") {
			return nil, ErrBadFeed
		}
	}
	return &doc, nil
}

// convert normalises one XML entry.
func convert(e atomEntry) Entry {
	entry := Entry{
		ID:      strings.TrimSpace(e.ID),
		Title:   collapseSpace(e.Title),
		Author:  strings.TrimSpace(e.Author.Name),
		Content: e.Content.Body,
		Updated: parseTime(e.Updated),
	}
	for _, l := range e.Links {
		if l.Rel == "alternate" && l.Href != "" {
			entry.URL = strings.TrimSpace(l.Href)
			break
		}
	}
	if entry.URL == "" {
		for _, l := range e.Links {
			if l.Href != "" {
				entry.URL = strings.TrimSpace(l.Href)
				break
			}
		}
	}
	if entry.ID == "" {
		entry.ID = entry.URL
	}
	return entry
}

// parseTime accepts the two stamps GitHub emits: RFC 3339 on repository feeds
// and "2006-01-02 15:04:05 -0700" on the activity feed.
func parseTime(s string) time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC()
	}
	if t, err := time.Parse("2006-01-02 15:04:05 -0700", s); err == nil {
		return t.UTC()
	}
	return time.Time{}
}

// collapseSpace turns the indented XML title into one line.
func collapseSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// escapeRef escapes each ref segment but keeps the slashes that name a nested
// branch such as release/v1.2.3.
func escapeRef(ref string) string {
	parts := strings.Split(ref, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

// tagFromLink extracts the release tag from a /releases/tag/<tag> URL.
func tagFromLink(link string) string {
	u, err := url.Parse(link)
	if err != nil {
		return ""
	}
	p := strings.TrimSuffix(u.Path, "/")
	const marker = "/releases/tag/"
	i := strings.LastIndex(p, marker)
	if i < 0 {
		return ""
	}
	return p[i+len(marker):]
}

// shaFromLink extracts the commit SHA from a /commit/<sha> URL.
func shaFromLink(link string) string {
	u, err := url.Parse(link)
	if err != nil {
		return ""
	}
	p := strings.TrimSuffix(u.Path, "/")
	i := strings.LastIndex(p, "/commit/")
	if i < 0 {
		return ""
	}
	return p[i+len("/commit/"):]
}

// verbFromTitle reads the activity verb out of a title such as
// "octocat opened a pull request in hello-world".
func verbFromTitle(title string) string {
	fields := strings.Fields(title)
	if len(fields) < 2 {
		return ""
	}
	return fields[1]
}
