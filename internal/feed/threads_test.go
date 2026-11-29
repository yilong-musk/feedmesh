package feed

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/yilong-musk/feedmesh/internal/apperr"
	"github.com/yilong-musk/feedmesh/internal/cache"
	"github.com/yilong-musk/feedmesh/internal/logx"
	"github.com/yilong-musk/feedmesh/internal/threads"
)

type fakeThreads struct {
	res   *threads.Result
	err   error
	calls int
	limit int
}

func (f *fakeThreads) Profile(_ context.Context, _ string, limit int) (*threads.Result, error) {
	f.calls++
	f.limit = limit
	if f.err != nil {
		return nil, f.err
	}
	return f.res, nil
}

func testThreadsService(t *testing.T, client *fakeThreads) *Service {
	t.Helper()
	c, err := cache.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return NewService(Clients{Threads: client}, c, logx.Discard(), DefaultTTLs())
}

func TestGetThreadsBuildsFeed(t *testing.T) {
	when := time.Unix(1795500007, 0).UTC()
	client := &fakeThreads{res: &threads.Result{
		Username: "zuck", FullName: "Mark Zuckerberg", Biography: "Notes",
		Link: "https://www.threads.com/@zuck", FetchedAt: when,
		Posts: []threads.Post{{
			ID: "ABC123", Author: "Mark Zuckerberg", Username: "zuck",
			Text: "Hello", URL: "https://www.threads.com/@zuck/post/ABC123",
			Images: []string{"https://cdn.example/a.jpg"}, Published: when, Likes: 4,
		}, {
			ID: "skip", URL: "javascript:alert(1)", Text: "nope",
		}},
	}}
	svc := testThreadsService(t, client)
	f, err := svc.GetThreads(context.Background(), "@Zuck", 10, false)
	if err != nil {
		t.Fatal(err)
	}
	if client.limit != threads.MaxLimit {
		t.Fatalf("upstream limit = %d", client.limit)
	}
	if f.Title() != "Mark Zuckerberg on Threads" || len(f.Items) != 1 {
		t.Fatalf("feed %q items %d", f.Title(), len(f.Items))
	}
	it := f.Items[0]
	if it.URL != "https://www.threads.com/@zuck/post/ABC123" || it.Images[0] != "https://cdn.example/a.jpg" {
		t.Fatalf("item %+v", it)
	}
	extra, ok := it.Extra.(*ThreadsExtra)
	if !ok || extra.Likes != 4 {
		t.Fatalf("extra %#v", it.Extra)
	}
	again, err := svc.GetThreads(context.Background(), "zuck", 1, false)
	if err != nil {
		t.Fatal(err)
	}
	if !again.Cached || client.calls != 1 || len(again.Items) != 1 {
		t.Fatalf("cached=%v calls=%d items=%d", again.Cached, client.calls, len(again.Items))
	}
}

func TestGetThreadsErrors(t *testing.T) {
	svc := testThreadsService(t, &fakeThreads{err: threads.ErrUserNotFound})
	_, err := svc.GetThreads(context.Background(), "missing", 5, false)
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != apperr.CodeUserNotFound {
		t.Fatalf("err = %v", err)
	}
	_, err = svc.GetThreads(context.Background(), "bad handle", 5, false)
	if !errors.As(err, &ae) || ae.Code != apperr.CodeBadRequest {
		t.Fatalf("bad user err = %v", err)
	}
}
