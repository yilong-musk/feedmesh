// Package xnitter reads X (Twitter) timelines through public Nitter
// instances.
//
// Nitter needs no API key and serves plain RSS per profile, so the client reads
// a chronological timeline that X's anonymous GraphQL endpoint does not give.
// Instance health is unstable: the pool is refreshed from status.d420.de with a
// baked-in fallback, and instances behind an Anubis proof-of-work gate are
// solved in-process with a cached cookie.
package xnitter

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	stdhtml "html"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yilong-musk/feedmesh/internal/logx"
	"github.com/yilong-musk/feedmesh/internal/upstream"
)

// Errors callers classify instead of matching message text.
var (
	// ErrAllInstances means every mirror in the pool failed for one timeline.
	ErrAllInstances = errors.New("all instances failed")
	// ErrNonPublicHost means a host resolved to a private or link-local address.
	ErrNonPublicHost = errors.New("refusing to connect to non-public host")
	// ErrUnsafeRedirect means a challenge answer tried to leave the instance.
	ErrUnsafeRedirect = errors.New("refusing unsafe redirect")
)

const (
	// StatusURL lists public instance health.
	StatusURL = "https://status.d420.de/api/v1/instances"
	// MaxLimit is one Nitter RSS page.
	MaxLimit = 20
	// poolTTL is how long a fetched instance list is reused.
	poolTTL = 30 * time.Minute
	// poolFailureTTL stops a dead status directory from adding a timeout to
	// every X request.
	poolFailureTTL = 30 * time.Second
	// instanceCooldown is how long a failed instance is ranked behind the
	// healthy ones. It is an ordering hint, not a ban: when every candidate is
	// cooling down they are still tried in their original order.
	instanceCooldown = 10 * time.Minute
	// instanceHealthRetention drops health records that have gone quiet, so
	// the map cannot grow with every directory refresh.
	instanceHealthRetention = 2 * time.Hour
	// sweepBudget bounds one Timeline call across every instance. Per-instance
	// attempts are already capped, but the pool plus the fallback list could
	// otherwise stack up to six slow attempts on a single HTTP request.
	sweepBudget = 45 * time.Second

	maxBody          = 4 << 20
	maxNonce         = 2_000_000
	maxDifficulty    = 12
	maxRandomData    = 2 << 10
	maxPoolAttempts  = 3
	maxPoolInstances = 20
)

// defaultInstances are used when the status directory is unreachable.
var defaultInstances = []string{
	"https://nitter.kareem.one",
	"https://nitter.meowing.monster",
	"https://nitter.netbub.com",
}

// Tweet is one timeline entry.
type Tweet struct {
	ID        string
	URL       string
	Author    string
	AuthorID  string
	Title     string
	HTML      string
	Text      string
	Images    []string
	CardImage string
	Video     *Video
	Quoted    *Quoted
	Likes     int
	Replies   int
	Published time.Time
	IsRetweet bool
}

// Video is the playable form of a post, filled from the embed endpoint because
// Nitter's RSS only carries a poster image.
type Video struct {
	URL        string
	Thumbnail  string
	DurationMS int
	Views      int64
}

// Quoted is the post a tweet quotes. Nitter's RSS exposes it as a blockquote,
// which is enough for author, text and images; the embed endpoint adds ids and
// media when the enrichment pass runs.
type Quoted struct {
	ID         string
	URL        string
	Author     string
	AuthorName string
	Text       string
	Images     []string
	Video      *Video
}

// Config tunes a Client.
type Config struct {
	Instances []string
	StatusURL string
	Timeout   time.Duration
	UserAgent string
	Now       func() time.Time
	// Log receives per-instance failure details. The HTTP error stays generic
	// on purpose, so the journal is the only place an operator can see which
	// mirror failed and why.
	Log *logx.Logger
	// SyndicationURL overrides the embed endpoint (tests).
	SyndicationURL string
	// DisableEnrichment keeps Timeline to the RSS-only surface: no embed
	// request per post, so no playable video and no engagement counts.
	DisableEnrichment bool
}

// Client fetches timelines from a pool of Nitter instances.
type Client struct {
	http           *http.Client
	ua             string
	fallback       []string
	fallbackSet    map[string]struct{}
	statusURL      string
	now            func() time.Time
	attemptTimeout time.Duration
	trusted        map[string]struct{}
	dialer         *net.Dialer
	log            *logx.Logger
	syndicationURL string
	disableEnrich  bool

	mu           sync.Mutex
	pool         []string
	pooledAt     time.Time
	poolFailedAt time.Time
	health       map[string]instanceHealth
	fetchMu      sync.Mutex

	// proxyFromEnv picks the egress proxy for a request; tests replace it
	// because http.ProxyFromEnvironment reads the environment only once.
	proxyFromEnv func(*http.Request) (*url.URL, error)
}

// instanceHealth records how one mirror behaved on its last attempts. It only
// affects attempt order, never eligibility.
type instanceHealth struct {
	fails    int
	lastFail time.Time
}

// New builds a Client with production defaults.
func New(cfg Config) *Client {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 20 * time.Second
	}
	if cfg.UserAgent == "" {
		cfg.UserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/122.0 Safari/537.36"
	}
	if cfg.StatusURL == "" {
		cfg.StatusURL = StatusURL
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Log == nil {
		cfg.Log = logx.Discard()
	}
	if cfg.SyndicationURL == "" {
		cfg.SyndicationURL = SyndicationURL
	}
	fallback := append([]string(nil), cfg.Instances...)
	if len(fallback) == 0 {
		fallback = append([]string(nil), defaultInstances...)
	}
	fallbackSet := make(map[string]struct{}, len(fallback))
	for _, inst := range fallback {
		fallbackSet[inst] = struct{}{}
	}
	// A real jar so Anubis session cookies survive to the retry.
	jar, _ := cookiejar.New(nil)
	c := &Client{
		ua:             cfg.UserAgent,
		fallback:       fallback,
		fallbackSet:    fallbackSet,
		statusURL:      cfg.StatusURL,
		now:            cfg.Now,
		attemptTimeout: cfg.Timeout,
		trusted:        trustedHosts(cfg.StatusURL, fallback),
		dialer:         &net.Dialer{Timeout: cfg.Timeout, KeepAlive: 30 * time.Second},
		log:            cfg.Log,
		syndicationURL: cfg.SyndicationURL,
		disableEnrich:  cfg.DisableEnrichment,
		health:         make(map[string]instanceHealth),
		proxyFromEnv:   http.ProxyFromEnvironment,
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = c.dialContext
	transport.Proxy = c.proxy
	c.http = &http.Client{
		Transport: transport,
		Timeout:   cfg.Timeout,
		Jar:       jar,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("too many redirects")
			}
			// Nitter instances are untrusted; never let one redirect us to a
			// different host (which would turn the fetcher into an SSRF proxy).
			if len(via) > 0 && !strings.EqualFold(via[0].URL.Host, req.URL.Host) {
				return fmt.Errorf("refusing cross-host redirect to %s", req.URL.Host)
			}
			return nil
		},
	}
	return c
}

// trustedHosts lists hosts whose operator explicitly configured them. Directory
// results are not included, so their resolved addresses are checked at dial
// time. Proxies come from the environment and are trusted infrastructure.
func trustedHosts(statusURL string, instances []string) map[string]struct{} {
	out := make(map[string]struct{}, len(instances)+2)
	add := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return
		}
		if !strings.Contains(raw, "://") {
			raw = "http://" + raw
		}
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" {
			return
		}
		out[normalizeHost(u.Hostname())] = struct{}{}
	}
	add(statusURL)
	for _, inst := range instances {
		add(inst)
	}
	for _, name := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		add(os.Getenv(name))
	}
	return out
}

func normalizeHost(host string) string {
	return strings.ToLower(strings.TrimRight(strings.TrimSpace(host), "."))
}

// dialContext blocks directory-provided hosts from resolving to loopback,
// private, link-local or other non-public addresses. Checking the resolved IP
// at dial time also covers DNS names that point at internal services and DNS
// rebinding between validation and use. When an egress proxy is configured,
// this dialer only ever sees the proxy address; proxy checks the origin
// before the request is handed over.
func (c *Client) dialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	host = normalizeHost(host)
	if _, ok := c.trusted[host]; ok {
		return c.dialer.DialContext(ctx, network, addr)
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("resolve %s: %w", host, err)
	}
	var lastErr error
	for _, ip := range ips {
		if !isPublicIP(ip.IP) {
			continue
		}
		conn, derr := c.dialer.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
		if derr == nil {
			return conn, nil
		}
		lastErr = derr
	}
	if lastErr != nil {
		return nil, fmt.Errorf("connect to %s: %w", host, lastErr)
	}
	return nil, fmt.Errorf("%w %q", ErrNonPublicHost, host)
}

// proxy returns the egress proxy for req. A proxy dials the origin itself, so
// the dial-time check above only sees the trusted proxy and a directory host
// pointing at a private address would pass: the origin is resolved and checked
// here instead, and every address has to be public because the proxy may pick
// any of them. The proxy resolves again, so an egress firewall remains the
// recommended backstop against DNS rebinding.
func (c *Client) proxy(req *http.Request) (*url.URL, error) {
	proxyURL, err := c.proxyFromEnv(req)
	if err != nil || proxyURL == nil {
		return proxyURL, err
	}
	host := normalizeHost(req.URL.Hostname())
	if _, ok := c.trusted[host]; ok {
		return proxyURL, nil
	}
	ips, err := net.DefaultResolver.LookupIPAddr(req.Context(), host)
	if err != nil {
		return nil, fmt.Errorf("resolve %s: %w", host, err)
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("resolve %s: no addresses", host)
	}
	for _, ip := range ips {
		if !isPublicIP(ip.IP) {
			return nil, fmt.Errorf("%w %q", ErrNonPublicHost, host)
		}
	}
	return proxyURL, nil
}

// nonPublicIPv6Prefixes are IPv6 transition and reserved ranges that
// net.IP considers global unicast. NAT64 can embed a private IPv4 target
// (64:ff9b::169.254.169.254), so treat these prefixes as non-public too.
var nonPublicIPv6Prefixes = func() []*net.IPNet {
	cidrs := []string{
		"64:ff9b::/96",   // well-known NAT64
		"64:ff9b:1::/48", // local-use NAT64
		"2002::/16",      // 6to4
		"2001::/32",      // Teredo
		"100::/64",       // discard-only
		"2001:db8::/32",  // documentation
		"3fff::/20",      // documentation
	}
	out := make([]*net.IPNet, 0, len(cidrs))
	for _, cidr := range cidrs {
		_, network, err := net.ParseCIDR(cidr)
		if err == nil {
			out = append(out, network)
		}
	}
	return out
}()

// isPublicIP rejects addresses that a directory-poisoning attacker could use to
// reach the host or its private network.
func isPublicIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return false
	}
	if ip.To4() == nil {
		for _, network := range nonPublicIPv6Prefixes {
			if network.Contains(ip) {
				return false
			}
		}
	}
	if ip4 := ip.To4(); ip4 != nil {
		switch {
		case ip4[0] == 0:
			return false // 0.0.0.0/8
		case ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127:
			return false // 100.64.0.0/10, carrier-grade NAT
		case ip4[0] == 192 && ip4[1] == 0 && ip4[2] == 0:
			return false // 192.0.0.0/24, IETF protocol assignments
		case ip4[0] == 192 && ip4[1] == 0 && ip4[2] == 2:
			return false // 192.0.2.0/24, TEST-NET-1
		case ip4[0] == 198 && (ip4[1] == 18 || ip4[1] == 19):
			return false // 198.18.0.0/15, benchmarking
		case ip4[0] == 198 && ip4[1] == 51 && ip4[2] == 100:
			return false // 198.51.100.0/24, TEST-NET-2
		case ip4[0] == 203 && ip4[1] == 0 && ip4[2] == 113:
			return false // 203.0.113.0/24, TEST-NET-3
		case ip4[0] >= 240:
			return false // 240.0.0.0/4, reserved and broadcast
		}
	}
	return true
}

var handleRe = regexp.MustCompile(`^[A-Za-z0-9_]{1,15}$`)

// NormalizeHandle strips a leading @ and validates the name.
func NormalizeHandle(raw string) (string, error) {
	h := strings.TrimPrefix(strings.TrimSpace(raw), "@")
	if !handleRe.MatchString(h) {
		return "", fmt.Errorf("invalid X handle %q (letters, digits and _, 1-15 chars)", raw)
	}
	return h, nil
}

// Timeline returns the newest tweets for handle, newest first.
func (c *Client) Timeline(ctx context.Context, handle string) ([]Tweet, error) {
	handle, err := NormalizeHandle(handle)
	if err != nil {
		return nil, err
	}
	// One budget for the whole sweep: a failed pool plus a failed fallback list
	// must not hold an HTTP request for six full per-instance attempts.
	sweepCtx, cancel := context.WithTimeout(ctx, sweepBudget)
	defer cancel()

	var failures []string
	try := func(base string) ([]Tweet, bool) {
		attemptCtx, attemptCancel := context.WithTimeout(sweepCtx, c.attemptTimeout)
		defer attemptCancel()
		tweets, ferr := c.timelineFrom(attemptCtx, base, handle)
		if ferr == nil && len(tweets) > 0 {
			c.markSuccess(base)
			return tweets, true
		}
		if ferr == nil {
			ferr = fmt.Errorf("returned no tweets")
		}
		c.markFailure(base)
		host := hostOf(base)
		failures = append(failures, host+": "+ferr.Error())
		// The HTTP error stays generic on purpose; the operator detail belongs
		// in the journal, where it cannot be used to map the mirror pool.
		c.log.Warn("nitter instance failed", "handle", handle, "instance", host, "error", ferr.Error())
		return nil, false
	}

	tried := make(map[string]bool)
	poolBudget := 0
	for _, base := range c.attemptOrder(sweepCtx) {
		if sweepCtx.Err() != nil {
			break
		}
		if tried[base] {
			continue
		}
		// Operator-configured instances are the last resort and do not spend
		// the directory budget; everything else is capped so one request never
		// dials the whole pool.
		if _, isFallback := c.fallbackSet[base]; !isFallback {
			if poolBudget >= maxPoolAttempts {
				continue
			}
			poolBudget++
		}
		tried[base] = true
		if tweets, ok := try(base); ok {
			c.enrich(ctx, handle, tweets)
			return tweets, nil
		}
	}
	if len(failures) == 0 {
		if sweepCtx.Err() != nil {
			return nil, fmt.Errorf("xnitter: timeline budget exhausted before any attempt")
		}
		return nil, fmt.Errorf("xnitter: no instance available")
	}
	c.log.Error("nitter timeline unavailable", "handle", handle,
		"tried", len(failures), "sweep_exhausted", sweepCtx.Err() != nil)
	// Do not echo every mirror URL into an HTTP error response.
	if sweepCtx.Err() != nil {
		return nil, fmt.Errorf("xnitter: %w (%d tried, timeline budget exhausted)", ErrAllInstances, len(failures))
	}
	return nil, fmt.Errorf("xnitter: %w (%d tried)", ErrAllInstances, len(failures))
}

// attemptOrder merges the directory pool with the operator fallbacks and ranks
// recently failing hosts last. Only the order changes: no candidate is ever
// removed, so a fully cooling pool is still tried in its original order.
func (c *Client) attemptOrder(ctx context.Context) []string {
	pool := c.instances(ctx)
	seen := make(map[string]bool, len(pool)+len(c.fallback))
	seq := make([]string, 0, len(pool)+len(c.fallback))
	for _, base := range append(append([]string(nil), pool...), c.fallback...) {
		if base == "" || seen[base] {
			continue
		}
		seen[base] = true
		seq = append(seq, base)
	}
	return c.orderByHealth(seq)
}

// orderByHealth is a stable partition: instances that failed within
// instanceCooldown go behind the healthy ones.
func (c *Client) orderByHealth(seq []string) []string {
	now := c.now()
	c.mu.Lock()
	cooling := make(map[string]bool, len(c.health))
	for host, h := range c.health {
		age := now.Sub(h.lastFail)
		if age > instanceHealthRetention {
			delete(c.health, host)
			continue
		}
		if age < instanceCooldown {
			cooling[host] = true
		}
	}
	c.mu.Unlock()

	out := make([]string, 0, len(seq))
	for _, base := range seq {
		if !cooling[hostOf(base)] {
			out = append(out, base)
		}
	}
	for _, base := range seq {
		if cooling[hostOf(base)] {
			out = append(out, base)
		}
	}
	return out
}

func (c *Client) markFailure(base string) {
	host := hostOf(base)
	c.mu.Lock()
	defer c.mu.Unlock()
	h := c.health[host]
	h.fails++
	h.lastFail = c.now()
	c.health[host] = h
}

func (c *Client) markSuccess(base string) {
	host := hostOf(base)
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.health, host)
}

// hostOf returns the instance host:port for logs and health records. The port
// stays in the key because two mirrors can share a host, and the full URL adds
// nothing (instances are bare origins).
func hostOf(base string) string {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return base
	}
	return strings.ToLower(u.Host)
}

func (c *Client) timelineFrom(ctx context.Context, base, handle string) ([]Tweet, error) {
	target := strings.TrimRight(base, "/") + "/" + handle + "/rss"
	body, err := c.get(ctx, target)
	if err != nil {
		return nil, err
	}
	if ch := parseChallenge(body); ch != nil {
		if err := c.solve(ctx, base, ch, target); err != nil {
			return nil, fmt.Errorf("anubis: %w", err)
		}
		if body, err = c.get(ctx, target); err != nil {
			return nil, err
		}
	}
	return parseRSS(body, base, handle)
}

// instances returns the current candidate list, best first.
func (c *Client) instances(ctx context.Context) []string {
	if pool, ok := c.cachedPool(); ok {
		return pool
	}

	// Only one goroutine refreshes the directory. Other callers wait here and
	// then re-check the cache, so a slow status endpoint cannot create a
	// stampede against every X request.
	c.fetchMu.Lock()
	defer c.fetchMu.Unlock()
	if pool, ok := c.cachedPool(); ok {
		return pool
	}

	c.mu.Lock()
	failedRecently := !c.poolFailedAt.IsZero() && c.now().Sub(c.poolFailedAt) < poolFailureTTL
	c.mu.Unlock()
	if failedRecently {
		return c.fallbackWithPool()
	}

	statusCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	pool, err := c.fetchPool(statusCtx)
	cancel()
	c.mu.Lock()
	if err == nil && len(pool) > 0 {
		c.pool, c.pooledAt = pool, c.now()
		c.poolFailedAt = time.Time{}
		c.mu.Unlock()
		return c.fallbackWithPool()
	}
	c.poolFailedAt = c.now()
	c.mu.Unlock()
	// Log the failure: without a trace, a 429 from the directory shows up later
	// as a random outage while the stale pool stays in use.
	if err != nil {
		c.log.Warn("nitter instance directory unavailable, keeping the cached pool",
			"status_url", c.statusURL, "error", err.Error())
	} else {
		c.log.Warn("nitter instance directory returned no usable instances, keeping the cached pool")
	}
	return c.fallbackWithPool()
}

func (c *Client) cachedPool() ([]string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.pool) > 0 && c.now().Sub(c.pooledAt) < poolTTL {
		return append([]string(nil), c.pool...), true
	}
	return nil, false
}

// fallbackWithPool merges the baked-in hosts after the directory results, so a
// directory full of dead nodes still leaves a working fallback.
func (c *Client) fallbackWithPool() []string {
	c.mu.Lock()
	pool := append([]string(nil), c.pool...)
	c.mu.Unlock()
	seen := make(map[string]bool, len(pool)+len(c.fallback))
	out := make([]string, 0, len(pool)+len(c.fallback))
	for _, u := range append(pool, c.fallback...) {
		if u == "" || seen[u] {
			continue
		}
		seen[u] = true
		out = append(out, u)
	}
	return out
}

type statusDoc struct {
	Hosts []struct {
		URL      string  `json:"url"`
		Points   float64 `json:"points"`
		RSS      bool    `json:"rss"`
		BadHost  bool    `json:"is_bad_host"`
		Healthy  bool    `json:"healthy"`
		Upstream bool    `json:"is_upstream"`
	} `json:"hosts"`
}

func (c *Client) fetchPool(ctx context.Context) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.statusURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		upstream.Drain(resp.Body)
		return nil, fmt.Errorf("status directory returned HTTP %d", resp.StatusCode)
	}
	var doc statusDoc
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&doc); err != nil {
		return nil, err
	}
	type cand struct {
		url    string
		points float64
	}
	var cands []cand
	for _, h := range doc.Hosts {
		if !h.RSS || h.BadHost || h.Points < 60 {
			continue
		}
		host, err := publicInstanceURL(h.URL)
		if err != nil {
			continue
		}
		cands = append(cands, cand{url: host, points: h.Points})
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].points > cands[j].points })
	out := make([]string, 0, len(cands))
	for _, cd := range cands {
		if len(out) >= maxPoolInstances {
			break
		}
		out = append(out, cd.url)
	}
	return out, nil
}

// publicInstanceURL accepts only https URLs with a public-looking hostname.
// IP literals and obvious local names are rejected here; the client also
// verifies resolved addresses at dial time so DNS names and alternate IP
// spellings cannot point the fetcher at loopback or private services.
func publicInstanceURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid instance URL")
	}
	if !strings.EqualFold(u.Scheme, "https") || u.User != nil || u.Host == "" {
		return "", fmt.Errorf("instance must be an https URL without userinfo")
	}
	host := normalizeHost(u.Hostname())
	if host == "" || host == "localhost" || strings.ContainsAny(host, " \t\r\n") {
		return "", fmt.Errorf("invalid instance host")
	}
	if net.ParseIP(host) != nil {
		return "", fmt.Errorf("instance host must not be an IP literal")
	}
	if !strings.Contains(host, ".") {
		return "", fmt.Errorf("instance host must be a qualified name")
	}
	for _, suffix := range []string{
		".local", ".localhost", ".internal", ".lan", ".home.arpa",
		".nip.io", ".sslip.io", ".xip.io", ".localtest.me", ".lvh.me", ".vcap.me", ".traefik.me",
	} {
		if strings.HasSuffix(host, suffix) {
			return "", fmt.Errorf("instance host looks private")
		}
	}
	// Refuse hostnames whose first label parses as a number in any base; this
	// catches decimal, octal and hexadecimal spellings of IPv4 addresses.
	if first := strings.Split(host, ".")[0]; first != "" {
		if _, err := strconv.ParseUint(first, 0, 64); err == nil {
			return "", fmt.Errorf("instance host looks like an address")
		}
	}
	if port := u.Port(); port != "" {
		u.Host = net.JoinHostPort(host, port)
	} else {
		u.Host = host
	}
	u.Scheme = "https"
	u.Path = ""
	u.RawPath = ""
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	u.RawFragment = ""
	return strings.TrimRight(u.String(), "/"), nil
}

func (c *Client) get(ctx context.Context, target string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Accept", "application/rss+xml, application/xml;q=0.9, */*;q=0.8")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := upstream.ReadBody(resp.Body, maxBody)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return body, nil
}

// ---- Anubis proof-of-work gate -------------------------------------------

type challenge struct {
	kind       string // "fast" or "preact"
	randomData string
	diff       int
	id         string
	redir      string
	result     string // preact: sha256(challenge)
}

var (
	anonChallenge = regexp.MustCompile(`(?s)<script id="anubis_challenge"[^>]*>(.*?)</script>`)
	preactInfo    = regexp.MustCompile(`(?s)<script id="preact_info"[^>]*>(.*?)</script>`)
)

func parseChallenge(body []byte) *challenge {
	if m := anonChallenge.FindSubmatch(body); m != nil {
		var doc struct {
			Challenge struct {
				RandomData string `json:"randomData"`
				Difficulty int    `json:"difficulty"`
				ID         string `json:"id"`
			} `json:"challenge"`
		}
		if err := json.Unmarshal(m[1], &doc); err == nil && doc.Challenge.RandomData != "" {
			return &challenge{kind: "fast", randomData: doc.Challenge.RandomData,
				diff: doc.Challenge.Difficulty, id: doc.Challenge.ID}
		}
	}
	if m := preactInfo.FindSubmatch(body); m != nil {
		var doc struct {
			Challenge string `json:"challenge"`
			Redir     string `json:"redir"`
		}
		if err := json.Unmarshal(m[1], &doc); err == nil && doc.Challenge != "" {
			sum := sha256.Sum256([]byte(doc.Challenge))
			return &challenge{kind: "preact", redir: doc.Redir, result: hex.EncodeToString(sum[:])}
		}
	}
	return nil
}

func (c *Client) solve(ctx context.Context, base string, ch *challenge, path string) error {
	baseURL, err := url.Parse(base)
	if err != nil || baseURL.Host == "" {
		return fmt.Errorf("invalid Nitter base URL")
	}
	var target *url.URL
	switch ch.kind {
	case "fast":
		nonce, digest, err := solvePoW(ctx, ch.randomData, ch.diff)
		if err != nil {
			return err
		}
		target = baseURL.ResolveReference(&url.URL{Path: "/.within.website/x/cmd/anubis/api/pass-challenge"})
		q := target.Query()
		q.Set("id", ch.id)
		q.Set("response", digest)
		q.Set("nonce", strconv.Itoa(nonce))
		q.Set("redir", path)
		q.Set("elapsedTime", "3000")
		target.RawQuery = q.Encode()
	case "preact":
		redir, err := url.Parse(ch.redir)
		if err != nil || redir.IsAbs() || redir.Host != "" ||
			!strings.HasPrefix(ch.redir, "/") || strings.HasPrefix(ch.redir, "//") {
			return fmt.Errorf("%w: unsafe Anubis redirect", ErrUnsafeRedirect)
		}
		target = baseURL.ResolveReference(redir)
		q := target.Query()
		q.Set("result", ch.result)
		target.RawQuery = q.Encode()
	default:
		return fmt.Errorf("unknown challenge kind %q", ch.kind)
	}
	if !strings.EqualFold(target.Host, baseURL.Host) {
		return fmt.Errorf("refusing cross-host challenge URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", c.ua)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	// The gate answers 200 (or a redirect); 429/403 still often sets the
	// session cookie, so treat those as solved and let the retry decide.
	if resp.StatusCode >= 500 {
		return fmt.Errorf("gate returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func solvePoW(ctx context.Context, data string, diff int) (int, string, error) {
	if diff < 1 {
		diff = 1
	}
	if diff > maxDifficulty {
		return 0, "", fmt.Errorf("challenge difficulty %d exceeds limit %d", diff, maxDifficulty)
	}
	if len(data) > maxRandomData {
		return 0, "", fmt.Errorf("challenge data too large")
	}
	prefix := strings.Repeat("0", diff)
	for nonce := 0; nonce < maxNonce; nonce++ {
		if nonce%4096 == 0 {
			if err := ctx.Err(); err != nil {
				return 0, "", err
			}
		}
		sum := sha256.Sum256([]byte(data + strconv.Itoa(nonce)))
		h := hex.EncodeToString(sum[:])
		if strings.HasPrefix(h, prefix) {
			return nonce, h, nil
		}
	}
	return 0, "", fmt.Errorf("no solution after %d attempts", maxNonce)
}

// ---- RSS parsing ----------------------------------------------------------

type rssDoc struct {
	Channel struct {
		Title string    `xml:"title"`
		Items []rssItem `xml:"item"`
	} `xml:"channel"`
}

type rssItem struct {
	Title       string `xml:"title"`
	Creator     string `xml:"creator"`
	Description string `xml:"description"`
	PubDate     string `xml:"pubDate"`
	GUID        string `xml:"guid"`
	Link        string `xml:"link"`
}

func parseRSS(body []byte, base, handle string) ([]Tweet, error) {
	var doc rssDoc
	if err := xml.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("nitter rss parse: %w", err)
	}
	if len(doc.Channel.Items) == 0 {
		return nil, fmt.Errorf("nitter rss carried no items")
	}
	out := make([]Tweet, 0, len(doc.Channel.Items))
	for _, it := range doc.Channel.Items {
		// Nitter only emits a numeric <guid> for recent statuses. Older items
		// carry the full mirror URL, sometimes with a trailing "#m", so prefer
		// the status id from <link> and use <guid> only when it is itself
		// numeric.
		guid := strings.TrimSpace(it.GUID)
		id := statusID(it.Link)
		if id == "" && numericIDRe.MatchString(guid) {
			id = guid
		}
		if id == "" {
			continue
		}
		author := strings.TrimPrefix(strings.TrimSpace(it.Creator), "@")
		html := rewriteLinks(strings.TrimSpace(it.Description), base)
		own, quotedHTML := splitQuoted(html)
		images, poster, card := classifyImages(own)
		quoted := parseQuoted(quotedHTML)
		tweet := Tweet{
			ID:        id,
			URL:       "https://x.com/" + handle + "/status/" + id,
			Author:    author,
			Title:     strings.TrimSpace(it.Title),
			HTML:      html,
			Text:      htmlToText(html),
			Images:    images,
			CardImage: card,
			Quoted:    quoted,
			Published: parseTime(it.PubDate),
			IsRetweet: strings.HasPrefix(strings.TrimSpace(it.Title), "RT by @"),
		}
		if poster != "" {
			tweet.Video = &Video{Thumbnail: poster}
		}
		out = append(out, tweet)
		if len(out) >= MaxLimit {
			break
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("nitter rss had no usable items")
	}
	return out, nil
}

var statusRe = regexp.MustCompile(`/status/(\d+)`)

var numericIDRe = regexp.MustCompile(`^\d+$`)

func statusID(link string) string {
	if m := statusRe.FindStringSubmatch(link); m != nil {
		return m[1]
	}
	return ""
}

var (
	imgRe     = regexp.MustCompile(`(?i)<img[^>]+src="([^"]+)"`)
	tagRe     = regexp.MustCompile(`(?s)<[^>]+>`)
	spaceRe   = regexp.MustCompile(`\s+`)
	paragraph = regexp.MustCompile(`(?i)</p>|<br\s*/?>|<hr\s*/?>`)

	blockquoteRe   = regexp.MustCompile(`(?is)<blockquote[^>]*>(.*?)</blockquote>`)
	quotedAuthorRe = regexp.MustCompile(`(?i)<b>(.*?)</b>`)
	quotedHandleRe = regexp.MustCompile(`\(@([A-Za-z0-9_]{1,15})\)`)
	footerRe       = regexp.MustCompile(`(?is)<footer.*?</footer>`)
)

// splitQuoted separates the post's own HTML from a quoted post. Nitter renders
// a quote as a blockquote; its images belong to the quoted tweet, not to the
// timeline entry, so they must not be counted as the entry's media.
func splitQuoted(html string) (string, string) {
	m := blockquoteRe.FindStringSubmatch(html)
	if m == nil {
		return html, ""
	}
	return blockquoteRe.ReplaceAllString(html, ""), m[1]
}

// classifyImages walks the images of one post and separates real photos from
// video posters and link-card banners. Only photos belong in Images.
func classifyImages(html string) (photos []string, poster, card string) {
	seen := map[string]bool{}
	for _, m := range imgRe.FindAllStringSubmatch(html, -1) {
		src := strings.TrimSpace(m[1])
		if src == "" || strings.HasPrefix(src, "data:") || seen[src] {
			continue
		}
		seen[src] = true
		switch {
		case isVideoThumb(src):
			if poster == "" {
				poster = upgradeMediaURL(src)
			}
		case strings.Contains(src, "/card_img/"):
			if card == "" {
				card = src
			}
		default:
			photos = append(photos, upgradeMediaURL(src))
		}
	}
	return photos, poster, card
}

func isVideoThumb(src string) bool {
	for _, marker := range []string{"/amplify_video_thumb/", "/ext_tw_video_thumb/", "/tweet_video_thumb/", "/amplify_video/"} {
		if strings.Contains(src, marker) {
			return true
		}
	}
	return false
}

// upgradeMediaURL asks the Twitter CDN for the uploaded file. Nitter's RSS src
// attributes carry no size parameter and the CDN then serves a ~1200 px
// rendition; the bare URL is roughly a third of the bytes and half the
// resolution of the original. Card images keep their own size parameter and
// video posters are already served at full size.
func upgradeMediaURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Hostname(), "pbs.twimg.com") {
		return raw
	}
	if !strings.HasPrefix(u.Path, "/media/") && !strings.HasPrefix(u.Path, "/profile_images/") {
		return raw
	}
	q := u.Query()
	if q.Get("name") != "" {
		return raw
	}
	q.Set("name", "orig")
	u.RawQuery = q.Encode()
	return u.String()
}

// parseQuoted reads the blockquote body into a quoted post.
func parseQuoted(html string) *Quoted {
	inner := strings.TrimSpace(html)
	if inner == "" {
		return nil
	}
	// A quote inside a quote is noise; only the outer one is reported.
	inner, _ = splitQuoted(inner)
	q := &Quoted{}
	if m := quotedAuthorRe.FindStringSubmatch(inner); m != nil {
		label := htmlToText(m[1])
		if h := quotedHandleRe.FindStringSubmatch(label); h != nil {
			q.Author = h[1]
			q.AuthorName = strings.TrimSpace(quotedHandleRe.ReplaceAllString(label, ""))
		} else {
			q.AuthorName = label
		}
	}
	if m := statusRe.FindStringSubmatch(inner); m != nil {
		q.ID = m[1]
	}
	if q.ID != "" {
		if q.Author != "" {
			q.URL = "https://x.com/" + q.Author + "/status/" + q.ID
		} else {
			q.URL = "https://x.com/i/status/" + q.ID
		}
	}
	body := footerRe.ReplaceAllString(inner, "")
	text := htmlToText(body)
	if q.AuthorName != "" {
		text = strings.ReplaceAll(text, q.AuthorName, "")
	}
	if q.Author != "" {
		text = strings.ReplaceAll(text, "(@"+q.Author+")", "")
	}
	q.Text = cleanQuotedText(text)
	q.Images, _, _ = classifyImages(inner)
	if poster := videoPoster(inner); poster != "" {
		q.Video = &Video{Thumbnail: poster}
	}
	if q.ID == "" && q.Text == "" && len(q.Images) == 0 && q.Video == nil {
		return nil
	}
	return q
}

func videoPoster(html string) string {
	_, poster, _ := classifyImages(html)
	return poster
}

// cleanQuotedText drops the labels Nitter adds for attachments; they describe
// the quote's media, not its words.
func cleanQuotedText(text string) string {
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		switch line {
		case "", "Video", "Photo", "GIF":
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func htmlToText(html string) string {
	s := paragraph.ReplaceAllString(html, "\n")
	s = tagRe.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "&amp;", "&")
	s = strings.ReplaceAll(s, "&lt;", "<")
	s = strings.ReplaceAll(s, "&gt;", ">")
	s = strings.ReplaceAll(s, "&quot;", `"`)
	s = strings.ReplaceAll(s, "&#39;", "'")
	s = strings.ReplaceAll(s, "&nbsp;", " ")
	var lines []string
	for _, line := range strings.Split(s, "\n") {
		if line = spaceRe.ReplaceAllString(strings.TrimSpace(line), " "); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

func parseTime(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	for _, layout := range []string{time.RFC1123Z, time.RFC1123, time.RFC822Z, time.RFC822} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

// rewriteLinks turns instance-local links into x.com links so the feed does
// not leak the mirror that happened to answer. Query strings are preserved,
// relative links are absolutised, and Nitter's proxied /pic/ URLs are mapped
// back to the public pbs.twimg.com host.
func rewriteLinks(html, base string) string {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return html
	}
	html = linkAttrRe.ReplaceAllStringFunc(html, func(attr string) string {
		m := linkAttrRe.FindStringSubmatch(attr)
		if len(m) != 3 {
			return attr
		}
		raw := strings.TrimSpace(stdhtml.UnescapeString(m[2]))
		if raw == "" || strings.HasPrefix(raw, "#") {
			return attr
		}
		p, perr := url.Parse(raw)
		if perr != nil {
			return attr
		}
		if p.Scheme != "" && p.Scheme != "http" && p.Scheme != "https" {
			return attr
		}
		if strings.EqualFold(m[1], "src") {
			if up := upgradeMediaURL(raw); up != raw {
				return m[1] + `="` + stdhtml.EscapeString(up) + `"`
			}
		}
		mirror := p.Host == "" || strings.EqualFold(p.Host, u.Host)
		if !mirror {
			return attr
		}
		if strings.HasPrefix(p.Path, "/pic/") {
			if rewritten := nitterMediaURL(p.Path); rewritten != "" {
				return m[1] + `="` + stdhtml.EscapeString(upgradeMediaURL(rewritten)) + `"`
			}
		}
		p.Scheme = "https"
		p.Host = "x.com"
		p.Fragment = ""
		return m[1] + `="` + stdhtml.EscapeString(p.String()) + `"`
	})
	// Visible URL text in Nitter's <cite> blocks also names the mirror. Only
	// the scheme and host change, so a plain replacement is enough and avoids
	// compiling a regexp per item.
	return strings.NewReplacer("https://"+u.Host, "https://x.com", "http://"+u.Host, "https://x.com").Replace(html)
}

// linkAttrRe matches an href or src attribute in Nitter's item HTML.
var linkAttrRe = regexp.MustCompile(`(?i)(href|src)="([^"]*)"`)

// nitterMediaURL decodes Nitter's /pic/ proxy path back to pbs.twimg.com.
func nitterMediaURL(path string) string {
	rest := strings.TrimPrefix(path, "/pic/")
	if rest == "" {
		return ""
	}
	if decoded, err := url.PathUnescape(rest); err == nil {
		rest = decoded
	}
	if u, err := url.Parse(rest); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
		return u.String()
	}
	return "https://pbs.twimg.com/" + strings.TrimLeft(rest, "/")
}
