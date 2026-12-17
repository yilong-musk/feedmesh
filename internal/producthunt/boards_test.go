package producthunt

import (
	"strings"
	"testing"
	"time"
)

func TestHistory(t *testing.T) {
	const page = `<script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"postsByDate":{"2026-12-16":[["https:/www.producthunt.com/products/kea","kea","2026-12-16",1,1,"0","Second",0,0,"Kea",0,355,43,"123","/image.jpg",0,"2026-12-16",0,"r/id"],["https:/www.producthunt.com/products/g-mos","g-mos","2026-12-16",1,0,"0.00","First",0,0,"G-MOS",0,354,106,"1322958","/image.gif?auto=format",0,"2026-12-16",0,"r/url"]]}}}}</script>`
	q, _ := Resolve("yesterday", "", time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC))
	ps, e := parseHistory([]byte(page), q)
	if e != nil || len(ps) != 2 || ps[0].Name != "G-MOS" || ps[0].Rank != 1 || *ps[0].Votes != 354 || ps[1].ID != "123" {
		t.Fatal(ps, e)
	}
	for _, bad := range []string{strings.ReplaceAll(page, "12-16", "12-15"), strings.Replace(page, ",1,1,", ",1,0,", 1), strings.Replace(page, ",1,1,", ",1,null,", 1), `<html/>`} {
		if _, err := parseHistory([]byte(bad), q); err == nil {
			t.Fatal("accepted malformed history")
		}
	}
}

func TestOfficial(t *testing.T) {
	q, _ := Resolve("monthly", "", time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC))
	const doc = `# Best of Product Hunt: November 2026
- Canonical URL: https://www.producthunt.com/leaderboard/monthly/2026/11
## Top launches
1. Alsona - Agents that book calls
   - Description: Test
   - Score: 565
   - Comments: 134
   - Product Hunt page: https://www.producthunt.com/products/alsona
2. beacon.sh - Memory for coding agents Description: Test Score: 600 Comments: 0 Product Hunt page: https://www.producthunt.com/products/asymptotelabs
## Quick navigation`
	ps, e := parseOfficial([]byte(doc), q)
	if e != nil || len(ps) != 2 || ps[0].Name != "Alsona" || *ps[1].Score != 600 || ps[1].Rank != 2 {
		t.Fatal(ps, e)
	}
	for _, bad := range []string{strings.Replace(doc, "2026/11", "2026/10", 1), strings.Replace(doc, "2. beacon", "3. beacon", 1), strings.Replace(doc, "Score: 600", "", 1), strings.Replace(doc, "www.producthunt.com/products", "evil.invalid/products", 1), `<html/>`} {
		if _, e := parseOfficial([]byte(bad), q); e == nil {
			t.Fatal("accepted bad official board")
		}
	}
}
