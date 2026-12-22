// Package artificialanalysis reads leaderboard data embedded in public pages.
package artificialanalysis

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

const DefaultBaseURL = "https://artificialanalysis.ai"

var ErrRateLimited = errors.New("artificial analysis rate limited")
var ErrUpstream = errors.New("artificial analysis leaderboard unavailable")
var ErrBlocked = errors.New("artificial analysis blocked")
var Boards = map[string]string{}
var Ascending = map[string]bool{"latency": true, "input-price": true, "output-price": true, "cost-per-task": true, "time-per-task": true}
var fields = map[string]string{"intelligence": "intelligenceIndex", "omniscience": "omniscience", "speed": "outputSpeed", "latency": "timeToFirstToken", "input-price": "price1mInputTokens", "output-price": "price1mOutputTokens", "context": "contextWindowTokens", "cost-per-task": "intelligenceIndexCostPerTask", "time-per-task": "intelligenceIndexTimePerTask"}
var benchmarks = []string{"frontiercode-2-0", "terminalbench-4-1", "scicode", "livecodebench", "aime-2025", "humanitys-last-exam", "gpqa-diamond", "hle-diamond", "frontierphysics", "healthbench", "aa-briefcase", "artificial-analysis-long-context-reasoning"}

func init() {
	for b := range fields {
		Boards[b] = "language"
	}
	for _, b := range benchmarks {
		Boards[b] = "language"
	}
	for b := range mediaPaths {
		Boards[b] = b
		Ascending[b] = mediaAscending[b]
	}
}
func Page(source string) string {
	if source == "language" {
		return "/leaderboards/models"
	}
	return mediaPaths[source]
}

type Config struct {
	Timeout time.Duration
	BaseURL string
}
type Client struct {
	base string
	http *http.Client
}

func New(cfg Config) *Client {
	if cfg.BaseURL == "" {
		cfg.BaseURL = DefaultBaseURL
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	return &Client{strings.TrimRight(cfg.BaseURL, "/"), &http.Client{Timeout: cfg.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

type Model struct {
	ID, Name, Creator, Slug string
	OpenWeights             bool
	Metrics                 map[string]float64
}

func (c *Client) Fetch(ctx context.Context, source string) ([]Model, error) {
	path := Page(source)
	if path == "" {
		return nil, ErrUpstream
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "feedmesh (+https://github.com/yilong-musk/feedmesh)")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 429:
		return nil, ErrRateLimited
	case 401, 403:
		return nil, ErrBlocked
	case 200:
	default:
		return nil, ErrUpstream
	}
	const maxBody = 16 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxBody {
		return nil, ErrUpstream
	}
	if source != "language" {
		return parseMedia(source, body)
	}
	return parseLanguage(body)
}

// Flight strings may split in the middle of a record. Decode as data, never execute scripts.
func flight(html []byte) []byte {
	var out bytes.Buffer
	for _, part := range bytes.Split(html, []byte(`self.__next_f.push([1,`))[1:] {
		var chunk string
		if json.NewDecoder(bytes.NewReader(part)).Decode(&chunk) != nil {
			return nil
		}
		out.WriteString(chunk)
	}
	return out.Bytes()
}
func parseLanguage(body []byte) ([]Model, error) {
	_, data, ok := bytes.Cut(flight(body), []byte(`"initialModels":`))
	if !ok {
		return nil, ErrUpstream
	}
	var rows []json.RawMessage
	if json.NewDecoder(bytes.NewReader(data)).Decode(&rows) != nil {
		return nil, ErrUpstream
	}
	var models []Model
	seen := map[string]bool{}
	scored := false
	for _, raw := range rows {
		var row struct {
			ID, Name, ModelCreatorName string
			Release                    struct{ Slug string }
			IsOpenWeights, Deprecated  bool
			Scores                     map[string]*float64
		}
		var values map[string]json.RawMessage
		if json.Unmarshal(raw, &row) != nil || json.Unmarshal(raw, &values) != nil || row.ID == "" || row.Name == "" || seen[row.ID] {
			return nil, ErrUpstream
		}
		seen[row.ID] = true
		if row.Deprecated {
			continue
		}
		m := Model{ID: row.ID, Name: row.Name, Creator: row.ModelCreatorName, Slug: row.Release.Slug, OpenWeights: row.IsOpenWeights, Metrics: map[string]float64{}}
		for board, key := range fields {
			if v, ok := values[key]; ok && string(v) != "null" {
				var n float64
				if json.Unmarshal(v, &n) != nil {
					return nil, ErrUpstream
				}
				m.Metrics[board] = n
				if board == "intelligence" {
					scored = true
				}
			}
		}
		for _, b := range benchmarks {
			if score := row.Scores[b]; score != nil {
				m.Metrics[b] = *score
			}
		}
		models = append(models, m)
	}
	if !scored {
		return nil, ErrUpstream
	}
	return models, nil
}
