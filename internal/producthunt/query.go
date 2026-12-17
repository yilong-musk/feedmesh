// Package producthunt reads public launches and completed leaderboards.
package producthunt

import (
	"fmt"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/yilong-musk/feedmesh/internal/apperr"
)

const Official = "https://www.producthunt.com"
const History = "https://hunted.space"

// Unknown category names silently return the unfiltered list upstream.
var categories = strings.Fields(`artificial-intelligence developer-tools productivity open-source design-tools marketing saas analytics writing video mac ios android chrome-extensions privacy education games health-fitness fintech`)

func IsCategory(s string) bool { return slices.Contains(categories, s) }

type Query struct {
	Kind, Category, Period string
	Source, Path           string
	Start                  time.Time
}

func Resolve(kind, category string, now time.Time) (Query, error) {
	invalid := apperr.New(apperr.CodeBadRequest, 0, "invalid product hunt feed or category")
	if kind == "" {
		kind = "new"
	}
	q := Query{Kind: kind, Category: category, Source: "producthunt"}
	if category != "" && (kind != "new" || !IsCategory(category)) {
		return Query{}, invalid
	}
	if kind == "new" {
		// The bare path can return a cached feed labelled with another category.
		q.Path = "/feed?category=" + category
		return q, nil
	}
	loc, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		return Query{}, err
	}
	d := now.In(loc)
	y, m, day := d.Date()
	today := time.Date(y, m, day, 0, 0, 0, 0, loc)
	switch kind {
	case "yesterday":
		q.Start = today.AddDate(0, 0, -1)
		q.Period = q.Start.Format(time.DateOnly)
		q.Path = "/history?date=" + q.Period
		q.Source = "hunted.space"
		return q, nil
	case "weekly":
		q.Start = today.AddDate(0, 0, -7-(int(today.Weekday())+6)%7)
		year, week := q.Start.ISOWeek()
		q.Period = fmt.Sprintf("%d/%d", year, week)
	case "monthly":
		q.Start = time.Date(y, m-1, 1, 0, 0, 0, 0, loc)
		q.Period = q.Start.Format("2006/1")
	case "yearly":
		q.Start = time.Date(y-1, 1, 1, 0, 0, 0, 0, loc)
		q.Period = q.Start.Format("2006")
	default:
		return Query{}, invalid
	}
	q.Path = "/leaderboard/" + kind + "/" + q.Period + ".md"
	return q, nil
}
