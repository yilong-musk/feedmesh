package steam

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const newsJSON = `{"appnews":{"appid":730,"newsitems":[
{"gid":"1851095567592272","title":"Playoffs at the PGL Singapore Major","url":"https://steamstore-a.akamaihd.net/news/externalpost/steam_community_announcements/1851095567592272","contents":"<img src=\"https://clan.fastly.steamstatic.com/images/1.png\"> The Playoffs are upon us.","date":1796750502,"feedlabel":"Community Announcements","author":"COMPLEX","feedname":"steam_community_announcements"},
{"gid":"1851095567592273","title":"Update notes","url":"https://example.com/notes","contents":"Fixed things.","date":1796750000,"feedlabel":"Patch Notes","author":"Valve","feedname":"steam_community_announcements"}
]}}`

const appJSON = `{"730":{"success":true,"data":{"type":"game","name":"Counter-Strike 2","steam_appid":730,"header_image":"https://shared.akamai.steamstatic.com/store_item_assets/steam/apps/730/header.jpg","short_description":"For over two decades, Counter-Strike has offered an elite competitive experience.","developers":["Valve"],"publishers":["Valve"],"genres":[{"id":"1","description":"Action"},{"id":"37","description":"Free To Play"}],"recommendations":{"total":9123456},"release_date":{"coming_soon":false,"date":"21 Aug, 2012"},"is_free":true,"price_overview":{"currency":"USD","initial":0,"final":0,"discount_percent":0,"final_formatted":"Free"}}}}`

const featuredJSON = `{"specials":{"items":[
{"id":1091500,"name":"Cyberpunk 2077","header_image":"https://shared.akamai.steamstatic.com/store_item_assets/steam/apps/1091500/header.jpg","large_capsule_image":"https://shared.akamai.steamstatic.com/store_item_assets/steam/apps/1091500/capsule.jpg","discounted":true,"discount_percent":70,"original_price":5999,"final_price":1799,"currency":"USD","discount_expiration":1796900000}
]},"new_releases":{"items":[
{"id":5616970,"name":"Deepfold: One Day Deep","header_image":"https://shared.akamai.steamstatic.com/store_item_assets/steam/apps/5616970/header.jpg","discounted":false,"discount_percent":0,"original_price":599,"final_price":599,"currency":"USD"}
]},"top_sellers":{"items":[]},"coming_soon":{"items":[]}}`

const playersJSON = `{"response":{"result":1,"player_count":410586}}`

func newTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return New(Config{APIBase: srv.URL, StoreBase: srv.URL, Timeout: 2 * time.Second})
}

func TestNewsParses(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ISteamNews/GetNewsForApp/v2/" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if r.URL.Query().Get("appid") != "730" || r.URL.Query().Get("format") != "json" {
			t.Errorf("query = %q", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(newsJSON))
	})
	items, err := c.News(context.Background(), "730", 2, 500)
	if err != nil {
		t.Fatalf("News: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("items = %d", len(items))
	}
	first := items[0]
	if first.GID != "1851095567592272" || first.Title != "Playoffs at the PGL Singapore Major" {
		t.Fatalf("first = %+v", first)
	}
	if first.Author != "COMPLEX" || first.FeedLabel != "Community Announcements" {
		t.Fatalf("first = %+v", first)
	}
	if got := first.Date.UTC().Format(time.RFC3339); got != "2026-12-08T17:21:42Z" {
		t.Fatalf("date = %q", got)
	}
	if !strings.Contains(first.Contents, "Playoffs") {
		t.Fatalf("contents = %q", first.Contents)
	}
}

func TestAppParses(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/appdetails" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if r.URL.Query().Get("cc") != "us" || r.URL.Query().Get("l") != "english" {
			t.Errorf("query = %q", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(appJSON))
	})
	app, err := c.App(context.Background(), "730")
	if err != nil {
		t.Fatalf("App: %v", err)
	}
	if app.ID != 730 || app.Name != "Counter-Strike 2" || app.Type != "game" {
		t.Fatalf("app = %+v", app)
	}
	if len(app.Developers) != 1 || app.Developers[0] != "Valve" || len(app.Genres) != 2 {
		t.Fatalf("app = %+v", app)
	}
	if app.Recommendations != 9123456 || app.ReleaseDate != "21 Aug, 2012" || !app.IsFree {
		t.Fatalf("app = %+v", app)
	}
}

func TestFeaturedParses(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/featuredcategories" {
			t.Errorf("path = %q", r.URL.Path)
		}
		_, _ = w.Write([]byte(featuredJSON))
	})
	f, err := c.Featured(context.Background())
	if err != nil {
		t.Fatalf("Featured: %v", err)
	}
	if len(f.Specials) != 1 || len(f.NewReleases) != 1 {
		t.Fatalf("featured = %+v", f)
	}
	s := f.Specials[0]
	if s.ID != 1091500 || s.Name != "Cyberpunk 2077" || s.DiscountPercent != 70 {
		t.Fatalf("special = %+v", s)
	}
	if s.OriginalPrice != 5999 || s.FinalPrice != 1799 || s.Currency != "USD" {
		t.Fatalf("special = %+v", s)
	}
	if got := s.DiscountExpiration.UTC().Format(time.RFC3339); got != "2026-12-10T10:53:20Z" {
		t.Fatalf("expiration = %q", got)
	}
}

func TestPlayersParses(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ISteamUserStats/GetNumberOfCurrentPlayers/v1/" {
			t.Errorf("path = %q", r.URL.Path)
		}
		_, _ = w.Write([]byte(playersJSON))
	})
	n, err := c.Players(context.Background(), "730")
	if err != nil {
		t.Fatalf("Players: %v", err)
	}
	if n != 410586 {
		t.Fatalf("players = %d", n)
	}
}

func TestErrors(t *testing.T) {
	cases := []struct {
		status int
		want   error
	}{
		{http.StatusNotFound, ErrNotFound},
		{http.StatusTooManyRequests, ErrRateLimited},
		{http.StatusBadGateway, ErrUpstream},
	}
	for _, tc := range cases {
		c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
		})
		_, err := c.News(context.Background(), "730", 1, 100)
		if !errors.Is(err, tc.want) {
			t.Errorf("status %d: err = %v, want %v", tc.status, err, tc.want)
		}
	}
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"730":{"success":false}}`))
	})
	if _, err := c.App(context.Background(), "999"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing app: err = %v", err)
	}
}

func TestNormalize(t *testing.T) {
	for _, raw := range []string{"730", " 1091500 "} {
		if _, err := NormalizeAppID(raw); err != nil {
			t.Errorf("appid %q rejected", raw)
		}
	}
	for _, bad := range []string{"", "abc", "-1", "0", "12345678901"} {
		if _, err := NormalizeAppID(bad); !errors.Is(err, ErrInvalidAppID) {
			t.Errorf("appid %q accepted", bad)
		}
	}
	for raw, want := range map[string]string{"": "us", "CN": "cn", "us": "us"} {
		got, err := NormalizeCC(raw)
		if err != nil || got != want {
			t.Errorf("cc %q = %q, %v", raw, got, err)
		}
	}
	if _, err := NormalizeCC("usa"); !errors.Is(err, ErrInvalidCC) {
		t.Error("cc usa accepted")
	}
}
