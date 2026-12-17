package feed

import (
	"strings"
	"testing"

	"github.com/yilong-musk/feedmesh/internal/onlyfans"
)

func TestOnlyFansLockedMediaWithoutCount(t *testing.T) {
	item := onlyFansItem(onlyfans.Post{ID: 1, Locked: true}, "sports", "Sports")
	if item.Title != "Locked media" || !strings.Contains(item.HTML, "<p>Locked media</p>") {
		t.Fatalf("expected a lock without a count, got title %q and HTML %q", item.Title, item.HTML)
	}
}
