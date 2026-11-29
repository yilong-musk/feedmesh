package threads

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const samplePage = `<!DOCTYPE html><html><head><title>Mark Zuckerberg (@zuck)</title></head><body>
<script data-sjs type="application/json">{"require":[{"thread_items":[{"post":{
  "code":"ABC123",
  "taken_at":1795500007,
  "like_count":12,
  "permalink":"https://www.threads.com/@zuck/post/ABC123",
  "caption":{"text":"Hello from Threads"},
  "user":{"username":"zuck","full_name":"Mark Zuckerberg"},
  "image_versions2":{"candidates":[
    {"url":"https://cdn.example/small.jpg","width":320},
    {"url":"https://cdn.example/large.jpg","width":1080}
  ]},
  "text_post_app_info":{"share_info":{"quoted_post":{"caption":{"text":"Earlier note"},"user":{"username":"meta"}}}}
}},{"post":{
  "code":"OTHER",
  "taken_at":1795400000,
  "caption":{"text":"Not this user"},
  "user":{"username":"someone","full_name":"Someone"}
}}],"biography":"Mostly notes","username":"zuck","full_name":"Mark Zuckerberg"}]}</script>
</body></html>`

func TestProfileParsesEmbeddedPosts(t *testing.T) {
	var dest string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dest = r.Header.Get("Sec-Fetch-Dest")
		if !strings.HasPrefix(r.URL.Path, "/@zuck") {
			t.Errorf("path = %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(samplePage))
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL, Timeout: 2 * time.Second})
	res, err := c.Profile(context.Background(), "https://www.threads.com/@Zuck", 10)
	if err != nil {
		t.Fatal(err)
	}
	if dest != "document" {
		t.Fatalf("sec-fetch-dest = %q", dest)
	}
	if res.Username != "zuck" || res.FullName != "Mark Zuckerberg" || res.Biography != "Mostly notes" {
		t.Fatalf("profile = %+v", res)
	}
	if len(res.Posts) != 1 {
		t.Fatalf("posts = %d", len(res.Posts))
	}
	p := res.Posts[0]
	if p.ID != "ABC123" || p.Images[0] != "https://cdn.example/large.jpg" || !strings.Contains(p.Text, "Hello from Threads") || !strings.Contains(p.Text, "Quoted @meta: Earlier note") {
		t.Fatalf("post = %+v", p)
	}
	if p.Likes != 12 || p.Published.Unix() != 1795500007 {
		t.Fatalf("meta likes=%d time=%s", p.Likes, p.Published)
	}
}

func TestProfileRejectsShell(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html><title>Threads</title><script data-sjs>{"require":[]}</script></html>`))
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL, Timeout: 2 * time.Second})
	_, err := c.Profile(context.Background(), "zuck", 5)
	if err != ErrUnexpectedPage {
		t.Fatalf("err = %v", err)
	}
}

func TestProfileLoginRedirectIsNotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "@") || strings.Contains(r.URL.RawPath, "@") || strings.HasPrefix(r.URL.Path, "/@") {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte(`<html><title>Log in</title></html>`))
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL, Timeout: 2 * time.Second})
	_, err := c.Profile(context.Background(), "@missing", 5)
	if err != ErrUserNotFound {
		t.Fatalf("err = %v", err)
	}
}

func TestParseUser(t *testing.T) {
	got, err := ParseUser("https://www.threads.net/@Zuck/")
	if err != nil || got != "zuck" {
		t.Fatalf("got %q err %v", got, err)
	}
	if _, err := ParseUser("bad handle"); err != ErrInvalidUser {
		t.Fatalf("err = %v", err)
	}
}
