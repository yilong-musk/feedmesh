package feed

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yilong-musk/feedmesh/internal/apperr"
	"github.com/yilong-musk/feedmesh/internal/artificialanalysis"
	"github.com/yilong-musk/feedmesh/internal/cache"
)

func TestArtificialAnalysisShanghaiDate(t *testing.T) {
	midnight := time.Date(2026, 12, 31, 16, 0, 0, 0, time.UTC)
	if aaDate(midnight) != "2027-01-01" || aaDate(midnight.Add(-time.Second)) != "2026-12-31" {
		t.Fatal("expected the Shanghai calendar boundary")
	}
}

func TestArtificialAnalysisRanking(t *testing.T) {
	model := func(id, creator string, score float64) artificialanalysis.Model {
		return artificialanalysis.Model{ID: id, Name: "<" + id + ">", Creator: creator, Metrics: map[string]float64{"intelligence": score, "input-price": score}}
	}
	at := time.Date(2026, 12, 31, 16, 0, 0, 0, time.UTC)
	before := aaSnapshot{At: at.Add(-time.Minute), Models: []artificialanalysis.Model{model("a", "Lab", 2), model("b", "Lab", 1), model("x", "Other", 5)}}
	current := aaSnapshot{At: at, Models: []artificialanalysis.Model{model("c", "Lab", 3), model("b", "Lab", 3), model("a", "Lab", 0), model("x", "Other", 5), {ID: "missing"}}}
	h := aaHistory{Current: current, Previous: before}
	items := h.items("intelligence", "lab", 1)
	if len(items) != 1 {
		t.Fatal(items)
	}
	e := items[0].Extra.(aaExtra)
	if e.ModelID != "b" || e.Rank != 1 || e.PreviousRank == nil || *e.PreviousRank != 2 || e.RankChange == nil || *e.RankChange != 1 || e.IsNew || e.BaselineDate != "2026-12-31" {
		t.Fatalf("wrong rise: %+v", e)
	}
	items = h.items("intelligence", "Lab", 10)
	if len(items) != 3 || !items[1].Extra.(aaExtra).IsNew || *items[2].Extra.(aaExtra).RankChange != -2 {
		t.Fatal(items)
	}
	items = h.items("input-price", "", 10)
	if len(items) != 4 || items[0].Extra.(aaExtra).ModelID != "a" {
		t.Fatal(items)
	}
	h.Previous = aaSnapshot{}
	for _, it := range h.items("intelligence", "", 10) {
		e := it.Extra.(aaExtra)
		if e.IsNew || e.PreviousRank != nil || e.RankChange != nil || e.BaselineDate != "" {
			t.Fatal(e)
		}
	}
}

func TestArtificialAnalysisStableGUID(t *testing.T) {
	h := aaHistory{Current: aaSnapshot{At: time.Date(2026, 12, 31, 16, 0, 0, 0, time.UTC), Models: []artificialanalysis.Model{{ID: "a", Name: "A", Metrics: map[string]float64{"speed": 1}}}}}
	const guid = `<guid isPermaLink="true">https://artificialanalysis.ai/leaderboards/models#speed%3A2027-01-01%3Aa</guid>`
	for _, slug := range []string{"old", "new&name", ""} {
		h.Current.Models[0].Slug = slug
		items := h.items("speed", "", 1)
		if !strings.Contains(string(RenderRSS(&Feed{Items: items})), guid) {
			t.Errorf("slug %q changed GUID: %s", slug, items[0].URL)
		}
		if slug == "new&name" && !strings.Contains(items[0].HTML, `href="https://artificialanalysis.ai/models/new&amp;name"`) {
			t.Errorf("missing escaped link: %s", items[0].HTML)
		}
	}
}

func TestArtificialAnalysisDailySource(t *testing.T) {
	var calls atomic.Int32
	var score atomic.Int32
	score.Store(5)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		value := score.Load()
		if value < 0 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		fmt.Fprintf(w, `<script>self.__next_f.push([1,"{\"initialModels\":[{\"id\":\"a\",\"name\":\"A\",\"modelCreatorName\":\"Lab\",\"intelligenceIndex\":%d,\"outputSpeed\":7},{\"id\":\"b\",\"name\":\"B\",\"modelCreatorName\":\"Other\",\"intelligenceIndex\":3,\"outputSpeed\":9}]}"])</script>`, value)
	}))
	defer server.Close()
	dir := t.TempDir()
	now := time.Date(2026, 12, 31, 15, 30, 0, 0, time.UTC)
	restart := func() *Service {
		c, err := cache.New(dir)
		if err != nil {
			t.Fatal(err)
		}
		s := NewService(Clients{ArtificialAnalysis: artificialanalysis.New(artificialanalysis.Config{BaseURL: server.URL})}, c, nil, TTLs{})
		s.now = func() time.Time { return now }
		return s
	}
	s := restart()
	get := func(refresh bool) *Feed {
		t.Helper()
		f, err := s.GetArtificialAnalysis(t.Context(), "intelligence", "", 2, refresh, false)
		if err != nil || len(f.Items) != 2 {
			t.Fatalf("feed: %v %v", f, err)
		}
		return f
	}
	first, err := s.GetArtificialAnalysis(t.Context(), "intelligence", "lab", 1, false, false)
	if err != nil || first.Cached || len(first.Items) != 1 {
		t.Fatal(first, err)
	}
	s = restart()
	other, err := s.GetArtificialAnalysis(t.Context(), "speed", "", 2, false, false)
	if err != nil || !other.Cached || len(other.Items) != 2 || other.Items[0].Author != "Other" || calls.Load() != 1 {
		t.Fatal(other, err)
	}
	score.Store(1)
	last := get(true)
	if last.Items[1].URL != first.Items[0].URL || last.Items[1].Extra.(aaExtra).IsNew {
		t.Fatal(last)
	}
	now = now.Add(time.Hour)
	score.Store(-1)
	stale := get(false)
	if !stale.Cached || !stale.Degraded || stale.Items[1].URL != last.Items[1].URL || !stale.FetchedAt.Equal(last.FetchedAt) {
		t.Fatal(stale)
	}
	score.Store(5)
	today := get(false)
	e := today.Items[0].Extra.(aaExtra)
	if today.Cached || today.Items[0].URL == first.Items[0].URL || e.RankChange == nil || *e.RankChange != 1 {
		t.Fatal(today)
	}
	s = restart()
	if got := get(true).Items[0].Extra.(aaExtra); got.PreviousRank == nil || *got.PreviousRank != 2 {
		t.Fatal(got)
	}
	now = now.Add(6 * time.Hour)
	if get(false).Cached {
		t.Fatal("six-hour cache did not expire")
	}
	now = now.Add(48 * time.Hour)
	if got := get(false).Items[0].Extra.(aaExtra); got.BaselineDate != "" || got.IsNew {
		t.Fatal(got)
	}
	now = now.Add(72 * time.Hour)
	score.Store(-1)
	if _, err := s.GetArtificialAnalysis(t.Context(), "intelligence", "", 2, false, false); !apperr.CodeOfError(err, apperr.CodeRateLimited) {
		t.Fatal(err)
	}
}

func TestArtificialAnalysisConcurrentReads(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, `<script>self.__next_f.push([1,"{\"initialModels\":[{\"id\":\"v\",\"name\":\"<Voice>\",\"intelligenceIndex\":90}]}"])</script>`)
	}))
	defer server.Close()
	c, err := cache.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(Clients{ArtificialAnalysis: artificialanalysis.New(artificialanalysis.Config{BaseURL: server.URL})}, c, nil, TTLs{})
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			f, err := s.GetArtificialAnalysis(t.Context(), "intelligence", "", 1, false, false)
			if err != nil || len(f.Items) != 1 {
				t.Errorf("feed %v: %v", f, err)
				return
			}
			it := f.Items[0]
			if strings.Contains(it.HTML, "<Voice>") || !strings.Contains(string(RenderRSS(f)), `<guid isPermaLink="true">`+it.URL+`</guid>`) {
				t.Error(it)
			}
			it.Extra.(aaExtra).Metrics["intelligence"] = 1
		})
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
}
