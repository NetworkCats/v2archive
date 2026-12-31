// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package scraper

import (
	"cmp"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"go.uber.org/zap"
	"golang.org/x/net/html"

	"v2archive/internal/v2ex"
)

type topicPage struct {
	topic v2ex.Topic
	pages int
	rows  []replyRow
}

var (
	viewCount     = regexp.MustCompile(`(?i)([0-9,]+)\s*(?:次点击|views?)`)
	favoriteCount = regexp.MustCompile(`(?i)([0-9,]+)\s*(?:人收藏|favorites?)`)
	thanksCount   = regexp.MustCompile(`(?i)([0-9,]+)\s*(?:人感谢|次感谢|thanks)`)
)

func number(text string) int {
	n, _ := strconv.Atoi(strings.ReplaceAll(strings.TrimSpace(text), ",", ""))
	return n
}

func readCounter(pattern *regexp.Regexp, text string) (int, bool) {
	match := pattern.FindStringSubmatch(text)
	if match == nil {
		return 0, false
	}
	n, err := strconv.Atoi(strings.ReplaceAll(match[1], ",", ""))
	return n, err == nil
}

func timestamp(el *goquery.Selection) int64 {
	v := el.AttrOr("title", "")
	t, err := time.Parse("2006-01-02 15:04:05 -07:00", v)
	if err != nil {
		return 0
	}
	return t.Unix()
}

func member(el, author *goquery.Selection) v2ex.Member {
	src := el.Find("img.avatar").First().AttrOr("src", "")
	return v2ex.Member{Username: strings.TrimSpace(author.First().Text()), Avatar: src}
}

func nodeName(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || !strings.HasPrefix(u.Path, "/go/") {
		return ""
	}
	if host := strings.ToLower(u.Hostname()); host != "" && host != "v2ex.com" && !strings.HasSuffix(host, ".v2ex.com") {
		return ""
	}
	return strings.TrimSuffix(strings.TrimPrefix(u.Path, "/go/"), "/")
}

// Keep line boundaries and image URLs when the plain-text field is missing.
func plainText(el *goquery.Selection) string {
	var b strings.Builder
	var visit func(*html.Node)
	visit = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
			return
		}
		if n.Type != html.ElementNode {
			return
		}
		switch n.Data {
		case "script", "style", "template", "noscript":
			return
		case "img":
			for _, a := range n.Attr {
				if a.Key == "src" {
					b.WriteString(a.Val)
				}
			}
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			visit(child)
		}
		switch n.Data {
		case "br", "p", "li", "div", "pre", "blockquote", "h1", "h2", "h3", "h4", "h5", "h6":
			b.WriteByte('\n')
		}
	}
	for _, n := range el.Nodes {
		visit(n)
	}
	return strings.TrimSpace(b.String())
}

// Field names are fixed by the parser. Never include page text or URLs in errors.
func incomplete(field string, details ...zap.Field) *v2ex.ParseError {
	return &v2ex.ParseError{Field: field, Details: details}
}

func parsePage(doc *goquery.Document, id int64, page int) (topicPage, error) {
	var p topicPage
	ld := discussion(doc, id)
	header := doc.Find("#Main .header").Has("h1, .votes").First()
	if header.Length() == 0 {
		return p, incomplete("topic.header")
	}
	box := header.Parent()
	canonical := doc.Find("link[rel='canonical']").AttrOr("href", "")
	voteID := header.Find(".votes[id^='topic_']").First().AttrOr("id", "")
	if canonical != "" && !matchesTopic(canonical, id) ||
		voteID != "" && voteID != "topic_"+strconv.FormatInt(id, 10)+"_votes" ||
		canonical == "" && voteID == "" && ld.Type == "" {
		return p, incomplete("topic.id")
	}
	if err := parseHeader(&p.topic, header, &ld, id); err != nil {
		return p, err
	}
	if err := parseBody(&p.topic, box, ld.Text); err != nil {
		return p, err
	}
	parseCounters(&p.topic.Details, header, box, &ld)
	if err := p.parseReplies(doc.Find("#topic-replies"), &ld, page); err != nil {
		return p, err
	}
	return p, nil
}

func parseHeader(t *v2ex.Topic, header *goquery.Selection, ld *ldTopic, id int64) error {
	node := nodeName(header.Find("a[href*='/go/']").First().AttrOr("href", ""))
	t.Node = cmp.Or(nodeName(ld.IsPartOf.URL), node)
	if t.Node == "" {
		return incomplete("topic.node")
	}
	if t.Node != "flamewar" || node != "" && node != t.Node {
		return v2ex.ErrNode
	}
	t.ID = id
	t.Title = cmp.Or(strings.TrimSpace(ld.Headline), strings.TrimSpace(header.Find("h1").First().Text()))
	t.Member = member(header, header.Find("small a[href*='/member/']"))
	t.Member.Username = cmp.Or(strings.TrimSpace(ld.Author.Name), t.Member.Username)
	t.Created = ldTime(ld.DatePublished)
	if t.Created == 0 {
		t.Created = timestamp(header.Find("small span[title]").First())
	}
	switch {
	case t.Created <= 0:
		return incomplete("topic.created")
	case t.Member.Username == "":
		return incomplete("topic.author")
	case t.Title == "":
		return incomplete("topic.title")
	}
	if modified := ldTime(ld.DateModified); modified >= t.Created {
		t.Details.Modified = modified
	}
	return nil
}

func parseBody(t *v2ex.Topic, box *goquery.Selection, text string) error {
	body := box.ChildrenFiltered(".cell").Find(".topic_content").First()
	t.Content = text
	if body.Length() == 0 {
		// A title-only topic can still contain an ad or a statistics row.
		for _, cell := range box.ChildrenFiltered(".cell").EachIter() {
			if cell.Find("script, .topic_stats").Length() == 0 && (strings.TrimSpace(cell.Text()) != "" || cell.Find("img").Length() != 0) {
				return incomplete("unrecognized topic body")
			}
		}
	} else {
		rendered, err := body.Html()
		if err != nil || strings.TrimSpace(rendered) == "" && strings.TrimSpace(text) != "" {
			return incomplete("topic.html")
		}
		t.HTML = rendered
		if strings.TrimSpace(t.Content) == "" {
			t.Content = plainText(body)
		}
	}
	for _, sub := range box.ChildrenFiltered(".subtle").EachIter() {
		created := timestamp(sub.Find(".fade span[title]").First())
		html, err := sub.Find(".topic_content").First().Html()
		if err != nil || created <= 0 || strings.TrimSpace(html) == "" {
			return incomplete("topic.appendix")
		}
		t.Details.Appendices = append(t.Details.Appendices, v2ex.Post{Created: created, HTML: html})
	}
	return nil
}

func parseCounters(d *v2ex.Details, header, box *goquery.Selection, ld *ldTopic) {
	votes := header.Find(".votes").First()
	// Only the up arrow carries the public count. The other vote and
	// JSON-LD interaction counters represent different actions.
	up := votes.Find(".fa-chevron-up").First().Closest(".vote")
	if up.Length() == 0 {
		up = votes.Find(".vote").Not(":has(.fa-chevron-down)").First()
	}
	raw := votes.AttrOr("data-upvotes", up.AttrOr("data-upvotes", up.Text()))
	if n, err := strconv.Atoi(strings.ReplaceAll(strings.TrimSpace(raw), ",", "")); err == nil && n >= 0 {
		d.Upvotes = &n
	} else {
		d.Missing.Upvotes = true
	}
	stats := strings.Join(strings.Fields(box.Find(".topic_stats").Text()+" "+header.Find("small").Text()), " ")
	views, known := ld.count("ViewAction")
	if !known {
		views, known = readCounter(viewCount, stats)
	}
	d.Views, d.Missing.Views = views, !known
	d.Favorites, known = readCounter(favoriteCount, stats)
	d.Missing.Favorites = !known
	d.Thanks, known = readCounter(thanksCount, stats)
	d.Missing.Thanks = !known
}
