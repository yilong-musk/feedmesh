package httpapi_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yilong-musk/feedmesh/internal/cache"
	"github.com/yilong-musk/feedmesh/internal/feed"
	"github.com/yilong-musk/feedmesh/internal/httpapi"
	"github.com/yilong-musk/feedmesh/internal/logx"
	"github.com/yilong-musk/feedmesh/internal/onlyfans"
)

func TestOnlyFansInput(t *testing.T) {
	h := newTestServer(t)
	for _, path := range []string{"/api/v1/onlyfans", "/api/v1/onlyfans?user=someone%2Felse", "/rss/onlyfans/bad%20handle"} {
		r := get(t, h, path)
		if r.Code != 400 || !strings.Contains(r.Body.String(), "invalid onlyfans user") {
			t.Errorf("%s: %d %s", path, r.Code, r.Body.String())
		}
	}
}

func TestOnlyFansRoutes(t *testing.T) {
	var width, rules atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/rules" {
			rules.Add(1)
			fmt.Fprint(w, `{"app-token":"public","static_param":"abc","prefix":"1","suffix":"test","checksum_constant":1,"checksum_indexes":[0,1]}`)
			return
		}
		if r.Header.Get("Cookie") != "" || r.Header.Get("App-Token") != "public" || !strings.HasPrefix(r.Header.Get("Sign"), "1:") {
			t.Error("unexpected request headers")
		}
		switch r.URL.Path {
		case "/api2/v2/users/sports":
			fmt.Fprint(w, `{"id":556796037,"username":"sports","name":"OnlyFans Sports"}`)
		case "/api2/v2/users/556796037/posts":
			switch r.URL.Query().Get("limit") {
			case "1":
				width.Add(1)
			case "50":
				width.Add(50)
			default:
				t.Errorf("wrong width %s", r.URL)
			}
			if width.Load() > 51 {
				fmt.Fprint(w, `{"list":[]}`)
				return
			}
			fmt.Fprint(w, `{"list":[{"id":2971951960,"postedAt":"2026-12-16T17:45:02+00:00","text":"<p><a href='/francety'>@francety</a> &amp; sports</p><iframe src='https://bad.invalid'></iframe>","favoritesCount":5,"reactions":{"like":5},"mediaCount":1,"canViewMedia":false,"media":[{"canView":false,"files":{"full":{"url":"https://bad.invalid"}}}]}]}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	c, err := cache.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	client := onlyfans.New(onlyfans.Config{BaseURL: upstream.URL, RulesURL: upstream.URL + "/rules"})
	svc := feed.NewService(feed.Clients{OnlyFans: client}, c, logx.Discard(), feed.DefaultTTLs())
	h := httpapi.New(httpapi.Config{Service: svc, Cache: c, Log: logx.Discard()}).Handler()
	for _, path := range []string{"/rss/onlyfans/@Sports?limit=1", "/rss/onlyfans/sports.xml?limit=1"} {
		r := get(t, h, path)
		body := r.Body.String()
		if r.Code != 200 || r.Header().Get("Cache-Control") != "public, max-age=900" || strings.Contains(body, "bad.invalid") {
			t.Fatal(r.Code, body)
		}
		for _, v := range []string{"@francety &amp; sports", "https://onlyfans.com/2971951960/sports", "Locked media: 1", "Favorites: 5", "<ttl>15</ttl>"} {
			if !strings.Contains(body, v) {
				t.Fatal(v, body)
			}
		}
	}
	path := "/api/v1/onlyfans?user=sports&limit=500"
	r := get(t, h, path)
	body := r.Body.String()
	for _, v := range []string{`"provider":"onlyfans"`, `"user":"sports"`, `"media_count":1`, `"media_locked":true`, `"favorites_count":5`, `"reactions":{"like":5}`, `"created_at":"2026-12-16T17:45:02Z"`, `"images":[]`} {
		if !strings.Contains(body, v) {
			t.Fatal(v, body)
		}
	}
	if width.Load() != 51 || rules.Load() != 1 || strings.Contains(body, "bad.invalid") {
		t.Fatal(width.Load(), rules.Load(), body)
	}
	if r = get(t, h, path); !strings.Contains(r.Body.String(), `"cached":true`) {
		t.Fatal(r.Body.String())
	}
	r = get(t, h, "/rss/onlyfans/sports?limit=1&refresh=1")
	if width.Load() != 101 || r.Header().Get("X-Feedmesh-Degraded") != "1" || r.Header().Get("Cache-Control") != "public, max-age=60" || !strings.Contains(r.Body.String(), "2971951960") {
		t.Fatal(width.Load(), r.Header(), r.Body.String())
	}
}
