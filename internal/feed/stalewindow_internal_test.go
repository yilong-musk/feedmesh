package feed

import (
	"testing"
	"time"

	"github.com/yilong-musk/feedmesh/internal/cachekey"
)

func TestGitHubDiscoveryKeepsAWeekOfLastGood(t *testing.T) {
	for _, kind := range []string{"new", "rising"} {
		if got := staleWindowFor(cachekey.GitHub.Key(kind), 30*time.Minute); got != githubDiscoveryStaleWindow {
			t.Fatalf("%s stale window = %v, want %v", kind, got, githubDiscoveryStaleWindow)
		}
	}
	// The other GitHub feeds keep the six-hour default: their readers poll
	// often enough to refresh the entry before it expires.
	if got := staleWindowFor(cachekey.GitHub.Key("releases", "owner/repo"), 10*time.Minute); got != staleWindow {
		t.Fatalf("releases stale window = %v, want %v", got, staleWindow)
	}
}
