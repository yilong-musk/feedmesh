package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yilong-musk/feedmesh/internal/cache"
	"github.com/yilong-musk/feedmesh/internal/feed"
	"github.com/yilong-musk/feedmesh/internal/httpapi"
	"github.com/yilong-musk/feedmesh/internal/logx"
	"github.com/yilong-musk/feedmesh/internal/steam"
)

const steamApp = `{"730":{"success":true,"data":{"type":"game","name":"Counter-Strike 2","steam_appid":730,"header_image":"https://shared.akamai.steamstatic.com/store_item_assets/steam/apps/730/header.jpg","short_description":"Elite competitive experience.","developers":["Valve"],"publishers":["Valve"],"genres":[{"description":"Action"},{"description":"Free To Play"}],"recommendations":{"total":9123456},"release_date":{"date":"21 Aug, 2012"},"is_free":true}}}`

const steamNews = `{"appnews":{"appid":730,"newsitems":[
{"gid":"1851095567592272","title":"Playoffs at the PGL Singapore Major","url":"https://steamstore-a.akamaihd.net/news/externalpost/steam_community_announcements/1851095567592272","contents":"<img src=\"https://clan.fastly.steamstatic.com/images/1.png\"> The Playoffs are upon us.","date":1796750502,"feedlabel":"Community Announcements","author":"COMPLEX"},
{"gid":"2","title":"Patch notes","url":"https://example.com/notes","contents":"Fixed things.","date":1796750000,"feedlabel":"Patch Notes","author":"Valve"}
]}}`

const steamFeatured = `{"specials":{"items":[
{"id":1091500,"name":"Cyberpunk 2077","header_image":"https://shared.akamai.steamstatic.com/store_item_assets/steam/apps/1091500/header.jpg","discounted":true,"discount_percent":70,"original_price":5999,"final_price":1799,"currency":"USD","discount_expiration":1796900000}
]},"new_releases":{"items":[
{"id":5616970,"name":"Deepfold: One Day Deep","header_image":"https://shared.akamai.steamstatic.com/store_item_assets/steam/apps/5616970/header.jpg","discounted":false,"original_price":599,"final_price":599,"currency":"USD"}
]},"top_sellers":{"items":[]},"coming_soon":{"items":[]}}`

const steamPlayers = `{"response":{"result":1,"player_count":410586}}`

func newSteamServer(t *testing.T) http.Handler {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/ISteamNews/GetNewsForApp/v2/":
			_, _ = w.Write([]byte(steamNews))
		case r.URL.Path == "/api/appdetails":
			_, _ = w.Write([]byte(steamApp))
		case r.URL.Path == "/api/featuredcategories":
			_, _ = w.Write([]byte(steamFeatured))
		case r.URL.Path == "/ISteamUserStats/GetNumberOfCurrentPlayers/v1/":
			_, _ = w.Write([]byte(steamPlayers))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(upstream.Close)

	c, err := cache.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := feed.NewService(feed.Clients{
		Steam: steam.New(steam.Config{APIBase: upstream.URL, StoreBase: upstream.URL, Timeout: 2 * time.Second}),
	}, c, logx.Discard(), feed.DefaultTTLs())
	api := httpapi.New(httpapi.Config{Version: "test", Service: svc, Cache: c, Log: logx.Discard()})
	return api.Handler()
}

func TestSteamRSSRoutes(t *testing.T) {
	h := newSteamServer(t)
	cases := []struct {
		path string
		want []string
		ttl  string
	}{
		{"/rss/steam/news/730", []string{
			"<title>Counter-Strike 2 — Steam news</title>",
			"<title>Playoffs at the PGL Singapore Major</title>",
			"COMPLEX",
			"<ttl>10</ttl>",
		}, "public, max-age=600"},
		{"/rss/steam/news/730.xml", []string{"Steam news"}, "public, max-age=600"},
		{"/rss/steam/specials", []string{
			"<title>Steam specials</title>",
			"<title>Cyberpunk 2077 -70%</title>",
			"59.99 USD",
			"<ttl>30</ttl>",
		}, "public, max-age=1800"},
		{"/rss/steam/new-releases", []string{
			"<title>Steam new releases</title>",
			"<title>Deepfold: One Day Deep</title>",
		}, "public, max-age=1800"},
		{"/rss/steam/players/730", []string{
			"<title>Counter-Strike 2 — Steam players</title>",
			"410,586 players online",
			"(baseline)",
		}, "public, max-age=1800"},
	}
	for _, tc := range cases {
		rec := get(t, h, tc.path)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d body=%s", tc.path, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/rss+xml") {
			t.Fatalf("%s content-type = %q", tc.path, ct)
		}
		if got := rec.Header().Get("Cache-Control"); got != tc.ttl {
			t.Fatalf("%s cache-control = %q, want %q", tc.path, got, tc.ttl)
		}
		for _, want := range tc.want {
			if !strings.Contains(rec.Body.String(), want) {
				t.Fatalf("%s missing %q", tc.path, want)
			}
		}
	}
}

func TestSteamJSON(t *testing.T) {
	h := newSteamServer(t)
	rec := get(t, h, "/api/v1/steam?feed=specials")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Provider string `json:"provider"`
		Meta     struct {
			Feed string `json:"feed"`
		} `json:"meta"`
		Items []struct {
			Title  string   `json:"title"`
			Images []string `json:"images"`
			Extra  struct {
				AppID           int    `json:"appid"`
				DiscountPercent int    `json:"discount_percent"`
				OriginalPrice   int    `json:"original_price"`
				FinalPrice      int    `json:"final_price"`
				Currency        string `json:"currency"`
				ExpiresAt       string `json:"expires_at"`
			} `json:"extra"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Provider != "steam" || len(body.Items) != 1 {
		t.Fatalf("body = %+v", body)
	}
	it := body.Items[0]
	if it.Title != "Cyberpunk 2077 -70%" || len(it.Images) != 1 {
		t.Fatalf("item = %+v", it)
	}
	if it.Extra.AppID != 1091500 || it.Extra.DiscountPercent != 70 || it.Extra.FinalPrice != 1799 {
		t.Fatalf("extra = %+v", it.Extra)
	}
	if it.Extra.Currency != "USD" || it.Extra.ExpiresAt == "" {
		t.Fatalf("extra = %+v", it.Extra)
	}
}

func TestSteamErrors(t *testing.T) {
	h := newSteamServer(t)
	rec := get(t, h, "/rss/steam/news/abc")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad appid status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = get(t, h, "/api/v1/steam?feed=nope")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad feed status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = get(t, h, "/rss/steam/news/999999")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing app status = %d body=%s", rec.Code, rec.Body.String())
	}
}
