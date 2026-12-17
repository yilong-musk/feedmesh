package producthunt

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

var historyData = regexp.MustCompile(`(?s)<script\b[^>]*\bid="__NEXT_DATA__"[^>]*>(.*?)</script>`)

// The daily history is a date-indexed map of packed rows. Column 4 is
// zero-based rank; neither row order nor raw vote count is the ranking.
func parseHistory(data []byte, q Query) ([]Post, error) {
	m := historyData.FindSubmatch(data)
	var doc struct {
		Props struct {
			PageProps struct{ PostsByDate map[string]json.RawMessage }
		}
	}
	if len(m) != 2 || json.Unmarshal(m[1], &doc) != nil {
		return nil, errBadData
	}
	var rows [][]json.RawMessage
	if json.Unmarshal(doc.Props.PageProps.PostsByDate[q.Period], &rows) != nil || len(rows) == 0 {
		return nil, errBadData
	}
	posts := make([]Post, len(rows))
	for _, row := range rows {
		if len(row) < 15 {
			return nil, errBadData
		}
		var p Post
		var date, image string
		var index *int
		fields := []struct {
			col int
			dst any
		}{{0, &p.URL}, {2, &date}, {4, &index}, {6, &p.Tagline}, {9, &p.Name}, {11, &p.Votes}, {12, &p.Comments}, {13, &p.ID}, {14, &image}}
		for _, f := range fields {
			if json.Unmarshal(row[f.col], f.dst) != nil {
				return nil, errBadData
			}
		}
		if strings.HasPrefix(p.URL, "https:/www.producthunt.com/") {
			p.URL = strings.Replace(p.URL, "https:/", "https://", 1)
		}
		p.URL, _, _ = strings.Cut(p.URL, "?")
		if date != q.Period || index == nil || *index < 0 || *index >= len(posts) || posts[*index].Rank != 0 || !postID.MatchString(p.ID) || !productURL.MatchString(p.URL) || strings.TrimSpace(p.Name) == "" || p.Votes == nil || *p.Votes < 0 || p.Comments == nil || *p.Comments < 0 {
			return nil, errBadData
		}
		if strings.HasPrefix(image, "/") {
			p.Image = "https://ph-files.imgix.net" + image
		}
		p.Rank = *index + 1
		p.Published = q.Start.UTC()
		posts[*index] = p
	}
	return posts, nil
}

var launchHeader = regexp.MustCompile(`(?m)^([0-9]+)\. +`)
var launchFields = regexp.MustCompile(`(?s)^([^\n]+?) - (.*?)\s+(?:- )?Description: .*?Score: ([0-9]+)\s+(?:- )?Comments: ([0-9]+)\s+(?:- )?Product Hunt page: (\S+)`)

// Only accept the official document for the requested period. Scores can
// change after close, so preserve the published rank even when scores cross.
func parseOfficial(data []byte, q Query) ([]Post, error) {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	head, body, ok := strings.Cut(text, "## Top launches\n")
	if !ok || !strings.Contains(head, "\n- Canonical URL: "+Official+strings.TrimSuffix(q.Path, ".md")+"\n") {
		return nil, errBadData
	}
	body, _, _ = strings.Cut(body, "\n## ")
	matches := launchHeader.FindAllStringSubmatchIndex(body, 11)
	if len(matches) == 0 || len(matches) > 10 {
		return nil, errBadData
	}
	var posts []Post
	for i, m := range matches {
		end := len(body)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		fields := launchFields.FindStringSubmatch(body[m[1]:end])
		if fields == nil || !productURL.MatchString(fields[5]) || body[m[2]:m[3]] != strconv.Itoa(i+1) {
			return nil, errBadData
		}
		score, e1 := strconv.Atoi(fields[3])
		comments, e2 := strconv.Atoi(fields[4])
		if e1 != nil || e2 != nil {
			return nil, errBadData
		}
		posts = append(posts, Post{ID: strings.TrimPrefix(fields[5], Official+"/"), Name: fields[1], Tagline: fields[2], URL: fields[5], Published: q.Start.UTC(), Rank: i + 1, Score: &score, Comments: &comments})
	}
	return posts, nil
}
