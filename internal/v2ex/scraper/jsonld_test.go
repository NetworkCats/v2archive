// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package scraper

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/PuerkitoBio/goquery"

	"v2archive/internal/v2ex"
)

const ldFixture = `{
 "@type":"DiscussionForumPosting",
 "mainEntityOfPage":"https://www.v2ex.com/t/7",
 "url":"https://edge.v2ex.com/t/7?p=1",
 "isPartOf":{"url":"https://www.v2ex.com/go/flamewar"},
 "headline":"Structured title","author":{"name":"OP"},
 "datePublished":"2026-12-24T23:23:05Z","dateModified":"2026-12-25T01:56:36Z",
 "text":"plain body","commentCount":3,
 "interactionStatistic":[
   {"interactionType":"https://schema.org/LikeAction","userInteractionCount":999},
   {"interactionType":"https://schema.org/ViewAction","userInteractionCount":418},
   {"interactionType":"https://schema.org/ReplyAction","userInteractionCount":3}
 ],
 "comment":[
   {"@type":"Comment","author":{"name":"alice"},"datePublished":"2026-12-25T02:00:00Z","text":"first",
    "interactionStatistic":{"interactionType":"https://schema.org/LikeAction","userInteractionCount":10}},
   {"@type":"Comment","author":{"name":"bob"},"datePublished":"2026-12-25T10:00:00+08:00","text":"second",
    "interactionStatistic":[{"interactionType":"ViewAction","userInteractionCount":88},{"interactionType":"LikeAction","userInteractionCount":0}]},
   {"@type":"Comment","author":{"name":"bob"},"datePublished":"2026-12-25T02:00:01Z","text":"third"}
 ]
}`

func withDiscussion(raw, body string) string {
	return `<script type="application/ld+json">` + raw + `</script>` + body
}

func dualPage(page int) string {
	body := testPage(page)
	if page == 2 {
		return strings.Replace(body, "10:00:00", "10:00:01", 1)
	}
	// The DOM visits floor 2 before floor 1.
	return strings.Replace(body, `id="r_101" class="cell"><strong><a href="/member/bob">bob`, `id="r_101" class="cell"><strong><a href="/member/alice">alice`, 1)
}

func parseFixture(t *testing.T, body string, page int) (topicPage, error) {
	t.Helper()
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	return parsePage(doc, 7, page)
}

func TestDualSource(t *testing.T) {
	body := strings.NewReplacer(
		`<a href="/go/flamewar">水深火热</a>`, "",
		`<a href="/member/OP">OP</a>`, `<img class="avatar" src="avatar.png">`,
		"2026-12-25 07:23:05 +08:00", "invalid",
		"3 条回复", "localized summary",
		"&nbsp;12</a>", "&nbsp;1,234</a>",
		">body</div>", "><strong>body</strong></div>",
	).Replace(dualPage(1))
	raw := `{"@graph":[{"@type":"BreadcrumbList"},` + ldFixture + `]}`
	p, err := parseFixture(t, withDiscussion("{broken", withDiscussion(raw, body)), 1)
	if err != nil {
		t.Fatal(err)
	}
	post := p.topic
	if post.Title != "Structured title" || post.Node != "flamewar" || post.Member.Username != "OP" ||
		post.Member.Avatar != "avatar.png" || post.Created != time.Date(2026, 12, 24, 23, 23, 5, 0, time.UTC).Unix() ||
		post.Details.Modified != time.Date(2026, 12, 25, 1, 56, 36, 0, time.UTC).Unix() || post.Count != 3 || p.pages != 2 ||
		post.Content != "plain body" || post.HTML != "<strong>body</strong>" {
		t.Fatal(post)
	}
	d := post.Details
	if d.Views != 418 || d.Upvotes == nil || *d.Upvotes != 1234 || d.Favorites != 1 || d.Thanks != 2 || len(d.Appendices) != 1 || d.Appendices[0].HTML != "extra" || len(d.Tags) != 1 || d.Tags[0] != "tag" {
		t.Fatal(d)
	}
	one, two := p.rows[0].reply, p.rows[1].reply
	if one.ID != 101 || one.Content != "first" || one.Thanks != 10 || two.ID != 102 || two.Content != "second" ||
		two.Thanks != 0 || two.ParentID != one.ID || two.Via != "iPhone" || two.HTML != "<p>reply</p>" {
		t.Fatal(one, two)
	}
	second, err := parseFixture(t, withDiscussion(ldFixture, dualPage(2)), 2)
	if err != nil || len(second.rows) != 1 || second.rows[0].floor != 3 || second.rows[0].reply.Content != "third" || second.rows[0].reply.Thanks != 69 {
		t.Fatal("failed to match second page", err)
	}
}

func TestDiscussionFallback(t *testing.T) {
	body := strings.Replace(dualPage(1), ">body</div>", ">line<br>next<script>ignored</script></div>", 1)
	for _, raw := range []string{
		"", "bad JSON", `{"@type":"BreadcrumbList"}`,
		strings.Replace(ldFixture, "www.v2ex.com/t/7", "www.v2ex.com/t/8", 1),
		strings.Replace(ldFixture, "edge.v2ex.com", "v2ex.com.invalid", 1),
		`{"@type":"DiscussionForumPosting","url":"/t/7","datePublished":"invalid","interactionStatistic":{"interactionType":"ViewAction","userInteractionCount":-1}}`,
	} {
		p, err := parseFixture(t, withDiscussion(raw, body), 1)
		if err != nil || p.topic.Title != "Test" || p.topic.Content != "line\nnext" || p.topic.Details.Views != 417 ||
			p.topic.Count != 3 || p.rows[0].reply.Content != "reply" || p.rows[0].reply.Thanks != 69 {
			t.Fatal("HTML fallback failed", err, p)
		}
	}
	raw := strings.Replace(ldFixture, `"commentCount":3,`, "", 1)
	body = strings.Replace(body, "3 条回复", "localized summary", 1)
	body = strings.Replace(body, `<div class="reply_content"><p>reply</p></div>`, "", 1)
	p, err := parseFixture(t, withDiscussion(raw, body), 1)
	if err != nil || p.topic.Count != 3 || p.rows[1].reply.HTML != "" || p.rows[1].reply.Content != "second" {
		t.Fatal("missing ReplyAction or plain-text fallback", err)
	}
}

func TestAmbiguousCommentsStayInHTML(t *testing.T) {
	for _, tc := range []struct{ raw, body string }{
		{ldFixture, testPage(1)},
		{strings.Replace(ldFixture, "02:00:01Z", "02:00:00Z", 1), dualPage(1)},
		{strings.Replace(ldFixture, "10:00:00+08:00", "10:01:00+08:00", 1), dualPage(1)},
		{strings.ReplaceAll(ldFixture, "bob", "someone"), dualPage(1)},
	} {
		p, err := parseFixture(t, withDiscussion(tc.raw, tc.body), 1)
		if err != nil || p.rows[1].reply.Content != "reply" || p.rows[1].reply.Thanks != 69 {
			t.Fatal("ambiguous comment attached to a reply", err, p)
		}
	}
}

func TestDiscussionConflicts(t *testing.T) {
	for _, tc := range []struct {
		raw, body string
		want      error
	}{
		{ldFixture, strings.Replace(dualPage(1), "/go/flamewar", "/go/other", 1), v2ex.ErrNode},
		{strings.Replace(ldFixture, "/go/flamewar", "/go/other", 1), dualPage(1), v2ex.ErrNode},
		{ldFixture, strings.Replace(dualPage(1), "/t/7", "/t/8", 1), v2ex.ErrIncomplete},
		{ldFixture, strings.Replace(dualPage(1), "3 条回复", "4 条回复", 1), v2ex.ErrIncomplete},
	} {
		if _, err := parseFixture(t, withDiscussion(tc.raw, tc.body), 1); !errors.Is(err, tc.want) {
			t.Errorf("got %v, want %v", err, tc.want)
		}
	}
}

func TestUpvotesIgnoreOtherCounters(t *testing.T) {
	body := strings.Replace(dualPage(1), `fa-chevron-down"></li></a>`, `fa-chevron-down"></li> 9</a>`, 1)
	for _, html := range []string{
		strings.Replace(body, `<a class="vote"><li class="fa fa-chevron-up"></li> &nbsp;12</a>`, "", 1),
		strings.Replace(body, "&nbsp;12</a>", "&nbsp;invalid</a>", 1),
	} {
		p, err := parseFixture(t, withDiscussion(ldFixture, html), 1)
		if err != nil || p.topic.Details.Upvotes != nil || !p.topic.Details.Missing.Upvotes {
			t.Fatal("inferred missing upvotes from a downvote or topic LikeAction", err)
		}
	}
}
