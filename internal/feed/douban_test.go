package feed

import (
	"context"
	"fmt"
	"testing"

	"github.com/yilong-musk/feedmesh/internal/apperr"
	"github.com/yilong-musk/feedmesh/internal/douban"
)

// TestDoubanErrorClassifiesTimeout covers the chain the client now preserves:
// a client deadline wrapped together with ErrUpstream must become TIMEOUT, not
// UPSTREAM_UNAVAILABLE.
func TestDoubanErrorClassifiesTimeout(t *testing.T) {
	err := fmt.Errorf("%w: %w", douban.ErrUpstream, context.DeadlineExceeded)
	got := doubanError(err, "movie/1")
	if code := apperr.CodeOf(got); code != apperr.CodeTimeout {
		t.Fatalf("code = %s, want %s (err = %v)", code, apperr.CodeTimeout, got)
	}
}
