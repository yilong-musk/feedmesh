package producthunt

import (
	"encoding/xml"
	"errors"
	"html"
	"regexp"
	"strings"
	"time"
)

type Post struct {
	ID, Name, Tagline, Author, URL, Image, Website string
	Published                                      time.Time
	Rank                                           int
	Votes, Score, Comments                         *int
}

var errBadData = errors.New("invalid or empty product hunt response")
var productURL = regexp.MustCompile(`^https://www\.producthunt\.com/(?:products|posts)/[a-zA-Z0-9_-]+(?:/launches/[a-zA-Z0-9_-]+)?/?$`)
var postID = regexp.MustCompile(`^[0-9]+$`)
var websiteLink = regexp.MustCompile(`href="(https://www\.producthunt\.com/r/p/([0-9]+)(?:\?app_id=[0-9]+)?)"`)
var tags = regexp.MustCompile(`<[^>]*>`)

func parseAtom(data []byte, category string) ([]Post, error) {
	var doc struct {
		XMLName xml.Name `xml:"feed"`
		ID      string   `xml:"id"`
		Entries []struct {
			ID        string    `xml:"id"`
			Title     string    `xml:"title"`
			Published time.Time `xml:"published"`
			Link      struct {
				Href string `xml:"href,attr"`
			} `xml:"link"`
			Content string `xml:"content"`
			Author  string `xml:"author>name"`
		} `xml:"entry"`
	}
	const root = "tag:www.producthunt.com,2005:/feed"
	if xml.Unmarshal(data, &doc) != nil {
		return nil, errBadData
	}
	if doc.ID != root+"?category="+category && !(category == "" && doc.ID == root) {
		return nil, errBadData
	}
	var posts []Post
	for _, e := range doc.Entries {
		id, ok := strings.CutPrefix(e.ID, "tag:www.producthunt.com,2005:Post/")
		link, _, _ := strings.Cut(e.Link.Href, "?")
		if !ok || !postID.MatchString(id) || !productURL.MatchString(link) || strings.TrimSpace(e.Title) == "" || e.Published.IsZero() {
			continue
		}
		intro, links, _ := strings.Cut(e.Content, "</p>")
		text := strings.TrimSpace(html.UnescapeString(tags.ReplaceAllString(intro, "")))
		var website string
		if m := websiteLink.FindStringSubmatch(links); m != nil && m[2] == id {
			website = m[1]
		}
		posts = append(posts, Post{ID: id, Website: website, Name: e.Title, Tagline: text, Author: e.Author, Published: e.Published.UTC(), URL: link})
	}
	if len(posts) == 0 {
		return nil, errBadData
	}
	return posts, nil
}
