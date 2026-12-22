package httpapi_test

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yilong-musk/feedmesh/internal/artificialanalysis"
	"github.com/yilong-musk/feedmesh/internal/cache"
	"github.com/yilong-musk/feedmesh/internal/cachekey"
	"github.com/yilong-musk/feedmesh/internal/feed"
	"github.com/yilong-musk/feedmesh/internal/httpapi"
	"github.com/yilong-musk/feedmesh/internal/logx"
)

func TestArtificialAnalysisInput(t *testing.T) {
	h := newTestServer(t)
	for _, path := range []string{"/rss/artificialanalysis/unknown", "/rss/artificialanalysis/speed?board=coding", "/api/v1/artificialanalysis?board=math", "/api/v1/artificialanalysis?creator=%00", "/api/v1/artificialanalysis?open_weights=invalid"} {
		r := get(t, h, path)
		if r.Code != 400 || !strings.Contains(r.Body.String(), "invalid artificial analysis") {
			t.Errorf("%s: %d", path, r.Code)
		}
	}
}

func TestArtificialAnalysisRSSFreshness(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, err := cache.New(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		client := artificialanalysis.New(artificialanalysis.Config{BaseURL: ":invalid"})
		svc := feed.NewService(feed.Clients{ArtificialAnalysis: client}, c, logx.Discard(), feed.DefaultTTLs())
		h := httpapi.New(httpapi.Config{Service: svc, Cache: c, Log: logx.Discard()}).Handler()
		now := time.Now()
		time.Sleep(now.Truncate(24 * time.Hour).Add(24 * time.Hour).Sub(now))
		seed := func() {
			snapshot := map[string]any{"at": time.Now(), "models": []artificialanalysis.Model{{ID: "a", Name: "A", Metrics: map[string]float64{"speed": 1}}}}
			if err := c.Set(cachekey.ArtificialAnalysis.Key("language"), map[string]any{"current": snapshot}, 72*time.Hour); err != nil {
				t.Fatal(err)
			}
		}
		check := func(seconds int, degraded string) {
			t.Helper()
			r := get(t, h, "/rss/artificialanalysis/speed")
			if r.Code != 200 || r.Header().Get("Cache-Control") != fmt.Sprintf("public, max-age=%d", seconds) || r.Header().Get("X-Feedmesh-Degraded") != degraded {
				t.Errorf("want %d seconds, degraded %q: %d %v", seconds, degraded, r.Code, r.Header())
			}
		}
		seed()
		time.Sleep(6*time.Hour - 10500*time.Millisecond)
		check(10, "")
		time.Sleep(10500 * time.Millisecond)
		check(0, "1")
		time.Sleep(9 * time.Hour)
		seed()
		time.Sleep(time.Hour - 20*time.Second)
		check(20, "")
		time.Sleep(20 * time.Second)
		check(0, "1")
	})
}

func TestArtificialAnalysisRoutes(t *testing.T) {
	var hits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if !strings.HasSuffix(r.URL.Path, "/leaderboards/models") || r.Header.Get("x-api-key") != "" {
			t.Error("unexpected request")
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<script>self.__next_f.push([1,"{\"initialModels\":[{\"id\":\"a\",\"name\":\"GLM-5.3 (Max)\",\"modelCreatorName\":\"Z.ai\",\"intelligenceIndex\":32,\"outputSpeed\":62,\"isOpenWeights\":true},{\"id\":\"b\",\"name\":\"Closed\",\"intelligenceIndex\":40,\"outputSpeed\":70,\"isOpenWeights\":false}]}"])</script>`)

	}))
	defer upstream.Close()
	c, err := cache.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := feed.NewService(feed.Clients{ArtificialAnalysis: artificialanalysis.New(artificialanalysis.Config{BaseURL: upstream.URL, Timeout: time.Second * 5})}, c, logx.Discard(), feed.DefaultTTLs())
	h := httpapi.New(httpapi.Config{Service: svc, Cache: c, Log: logx.Discard()}).Handler()
	rss := get(t, h, "/rss/artificialanalysis/intelligence.xml?limit=1&open_weights=true")
	var doc struct {
		Titles []string `xml:"channel>item>title"`
	}
	if rss.Code != 200 || xml.Unmarshal(rss.Body.Bytes(), &doc) != nil || len(doc.Titles) != 1 || !strings.Contains(doc.Titles[0], "GLM-5.3") || strings.Contains(rss.Body.String(), "(new)") {
		t.Fatal(rss.Body.String())
	}
	r := get(t, h, "/api/v1/artificialanalysis?board=speed&creator=Z.ai")
	var out struct {
		Provider string
		Cached   bool
		Items    []struct{ Extra map[string]any }
	}
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &out) != nil || out.Provider != "artificialanalysis" || !out.Cached || len(out.Items) != 1 || out.Items[0].Extra["rank"] != float64(1) || hits.Load() != 1 {
		t.Fatal(r.Body.String(), hits.Load())
	}
}
