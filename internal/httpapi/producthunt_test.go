package httpapi_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yilong-musk/feedmesh/internal/cache"
	"github.com/yilong-musk/feedmesh/internal/feed"
	"github.com/yilong-musk/feedmesh/internal/httpapi"
	"github.com/yilong-musk/feedmesh/internal/logx"
	"github.com/yilong-musk/feedmesh/internal/producthunt"
)

func TestProductHuntInput(t *testing.T) {
	h := newTestServer(t)
	for _, path := range []string{"/rss/producthunt/ai", "/api/v1/producthunt?feed=today", "/api/v1/producthunt?feed=weekly&category=open-source", "/rss/producthunt/bad%2Fslug"} {
		r := get(t, h, path)
		if r.Code != 400 || !strings.Contains(r.Body.String(), "invalid product hunt") {
			t.Errorf("%s: %d %s", path, r.Code, r.Body.String())
		}
	}
}

func TestProductHuntRoutes(t *testing.T) {
	var hits, mirrors atomic.Int32
	ph := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/feed" || hits.Add(1) > 1 {
			w.WriteHeader(403)
			return
		}
		if r.URL.Query().Get("category") != "open-source" {
			t.Error(r.URL)
		}
		fmt.Fprint(w, `<feed xmlns="http://www.w3.org/2005/Atom"><id>tag:www.producthunt.com,2005:/feed?category=open-source</id>`)
		for i := 1; i <= 2; i++ {
			fmt.Fprintf(w, `<entry><id>tag:www.producthunt.com,2005:Post/%d</id><title>Tool %d</title><published>2026-12-15T19:22:52-08:00</published><link href="https://www.producthunt.com/products/tool"/><content>&lt;p&gt;A &amp;amp; B&lt;/p&gt;</content></entry>`, i, i)
		}
		fmt.Fprint(w, "</feed>")
	}))
	defer ph.Close()
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mirrors.Add(1)
		date := r.URL.Query().Get("date")
		if r.URL.Path != "/history" || date == "" {
			t.Error(r.URL)
		}
		fmt.Fprintf(w, `<script id="__NEXT_DATA__">{"props":{"pageProps":{"postsByDate":{"%s":[["https:/www.producthunt.com/products/g-mos","g-mos","%s",1,0,"0.00","First",0,0,"G-MOS",0,354,106,"1322958","/image.gif"]]}}}}</script>`, date, date)
	}))
	defer hs.Close()
	c, e := cache.New(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	svc := feed.NewService(feed.Clients{ProductHunt: producthunt.New(producthunt.Config{BaseURL: ph.URL, HistoryURL: hs.URL, Timeout: time.Second * 5})}, c, logx.Discard(), feed.DefaultTTLs())
	h := httpapi.New(httpapi.Config{Service: svc, Cache: c, Log: logx.Discard()}).Handler()
	r := get(t, h, "/rss/producthunt/open-source.xml?limit=1")
	if r.Code != 200 || strings.Count(r.Body.String(), "<item>") != 1 || !strings.Contains(r.Body.String(), "A &amp; B") {
		t.Fatal(r.Code, r.Body.String())
	}
	path := "/api/v1/producthunt?category=open-source"
	r = get(t, h, path)
	if r.Code != 200 || !strings.Contains(r.Body.String(), `"cached":true`) || !strings.Contains(r.Body.String(), `"title":"Tool 2"`) || hits.Load() != 1 {
		t.Fatal(r.Code, r.Body.String())
	}
	r = get(t, h, path+"&refresh=1")
	if r.Code != 200 || !strings.Contains(r.Body.String(), `"degraded":true`) {
		t.Fatal(r.Code, r.Body.String())
	}
	for _, kind := range []string{"weekly", "monthly", "yearly"} {
		r = get(t, h, "/api/v1/producthunt?feed="+kind)
		if r.Code != 502 || mirrors.Load() != 0 {
			t.Fatal(kind, r.Code, r.Body.String())
		}
	}
	r = get(t, h, "/api/v1/producthunt?feed=yesterday")
	if r.Code != 200 || !strings.Contains(r.Body.String(), `"rank":1`) || !strings.Contains(r.Body.String(), `"source":"hunted.space"`) || mirrors.Load() != 1 {
		t.Fatal(r.Code, r.Body.String())
	}
}
