package onlyfans

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/yilong-musk/feedmesh/internal/apperr"
)

func TestRules(t *testing.T) {
	r := signingRules{AppToken: "public", Static: "abc", Prefix: "1", Suffix: "test", Indexes: []int{0, 1}, Constant: 1}
	if !r.valid() || r.sign("/api2/v2/users/sports", "123") != "1:040ec511f5f002d0f8db849814c4b949beafc7b3:65:test" {
		t.Fatal("signature mismatch")
	}
	for _, idx := range [][]int{nil, {-1}, {40}} {
		r.Indexes = idx
		if r.valid() {
			t.Fatal(idx)
		}
	}
}

func TestCurrentRulesChecksumFields(t *testing.T) {
	const base = `{"app-token":"public","static_param":"abc","prefix":"1","suffix":"test",`
	previous := signingRules{AppToken: "previous", Static: "abc", Prefix: "1", Suffix: "test", Constant: 7, Indexes: []int{1}}
	for _, tc := range []struct {
		name, fields string
		valid        bool
	}{
		{"missing constant", `"checksum_indexes":[0]`, false},
		{"null constant", `"checksum_constant":null,"checksum_indexes":[0]`, false},
		{"null index", `"checksum_constant":0,"checksum_indexes":[1,null]`, false},
		{"explicit zeros", `"checksum_constant":0,"checksum_indexes":[0]`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, base+tc.fields+"}")
			}))
			defer u.Close()
			for _, cached := range []signingRules{{}, previous} {
				c := New(Config{RulesURL: u.URL})
				c.rules = cached
				want := fallback
				if tc.valid {
					want = signingRules{AppToken: "public", Static: "abc", Prefix: "1", Suffix: "test", Constant: 0, Indexes: []int{0}}
				} else if cached.valid() {
					want = previous
				}
				got, err := c.currentRules(t.Context())
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Errorf("cached=%q: got %+v, %v; want %+v", cached.AppToken, got, err, want)
				}
			}
		})
	}
}

func TestFallbackAndErrors(t *testing.T) {
	for status, code := range map[int]string{401: apperr.CodeUpstreamBlocked, 403: apperr.CodeUpstreamBlocked, 429: apperr.CodeRateLimited, 404: apperr.CodeUserNotFound, 503: apperr.CodeUpstreamUnavailable} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			u := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/rules" {
					fmt.Fprint(w, `{"checksum_indexes":[40]}`)
					return
				}
				if !fallback.valid() || r.Header.Get("App-Token") != fallback.AppToken || r.Header.Get("Sign") != fallback.sign(r.URL.RequestURI(), r.Header.Get("Time")) {
					t.Error("not using bundled rules")
				}
				w.WriteHeader(status)
			}))
			defer u.Close()
			c := New(Config{BaseURL: u.URL, RulesURL: u.URL + "/rules"})
			_, err := c.Posts(t.Context(), "sports", 1)
			var ae *apperr.Error
			if !errors.As(err, &ae) || ae.Code != code {
				t.Fatalf("%v, want %s", err, code)
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := New(Config{}).Posts(ctx, "sports", 1); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
func TestMediaVisibility(t *testing.T) {
	u := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rules":
			http.NotFound(w, r)
		case "/api2/v2/users/sports":
			fmt.Fprint(w, `{"id":556796037,"username":"sports"}`)
		default:
			fmt.Fprint(w, `{"list":[
   {"id":1,"postedAt":"2026-12-16T17:45:02+00:00","media":[{}]},
   {"id":2,"postedAt":"2026-12-16T17:45:01+00:00","media":[{"canView":false}]},
   {"id":3,"postedAt":"2026-12-16T17:45:00+00:00","canViewMedia":true,"media":[{"canView":true}]},
   {"id":4,"postedAt":"2026-12-16T17:44:59+00:00","canViewMedia":false}
  ]}`)
		}
	}))
	defer u.Close()
	c := New(Config{BaseURL: u.URL, RulesURL: u.URL + "/rules"})
	p, err := c.Posts(t.Context(), "sports", 4)
	if err != nil || len(p) != 4 || p[0].Locked || !p[1].Locked || p[2].Locked {
		t.Fatalf("missing visibility is not an explicit lock: %+v, %v", p, err)
	}
	if !p[3].Locked || p[3].MediaCount != 0 {
		t.Fatalf("expected locked media without a count: %+v", p[3])
	}
}
