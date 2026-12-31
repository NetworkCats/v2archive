// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package scraper

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"v2archive/internal/v2ex"
)

func TestMissingAndZeroCounters(t *testing.T) {
	raw := strings.NewReplacer("topic_stats", "unknown_stats", "次点击", "unknown", "votes", "unknown_votes", "❤️", "unknown").Replace(testPage(2))
	page, err := parseFixture(t, raw, 2)
	if err != nil {
		t.Fatal(err)
	}
	m := page.topic.Details.Missing
	if !m.Views || !m.Favorites || !m.Thanks || !m.Upvotes || !page.rows[0].reply.ThanksMissing {
		t.Fatal("unrecognized counters must not be recorded as zero")
	}
	raw = strings.NewReplacer("417 次点击", "0 次点击", "1 人收藏", "0 人收藏", "2 人感谢", "0 人感谢", "&nbsp;12", "&nbsp;0", ">69<", ">0<").Replace(testPage(2))
	page, err = parseFixture(t, raw, 2)
	if err != nil {
		t.Fatal(err)
	}
	m = page.topic.Details.Missing
	d, reply := page.topic.Details, page.rows[0].reply
	if m.Views || m.Favorites || m.Thanks || m.Upvotes || reply.ThanksMissing ||
		d.Views != 0 || d.Favorites != 0 || d.Thanks != 0 || d.Upvotes == nil || *d.Upvotes != 0 || reply.Thanks != 0 {
		t.Fatal("lost explicit zeros")
	}
}

func TestSinglePageIntegrity(t *testing.T) {
	for _, bad := range []string{
		strings.Replace(testPage(1), "topic_content", "renamed", 1),
		strings.Replace(testPage(1), `class="topic_content">extra`, `class="renamed">extra`, 1),
		strings.Replace(testPage(1), `data-for="101"`, `data-for=""`, 1),
	} {
		if _, err := parseFixture(t, bad, 1); !errors.Is(err, v2ex.ErrIncomplete) {
			t.Fatal("accepted unrecognized markup", err)
		}
	}

	c := signedInClient(t)
	body := strings.Replace(testPage(2), `id="r_103"`, `id="r_103" data-parent-id="101"`, 1)
	calls := 0
	c.upstream.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.RequestURI() != "/t/7?p=2" || r.Referer() != edge+"/t/7?p=1" {
			t.Fatal("unexpected page or referrer", r.URL, r.Referer())
		}
		return webResponse(body), nil
	})
	got, err := c.Fetch(t.Context(), 7, 2)
	if err != nil || calls != 1 || got.First != 3 || len(got.Replies) != 1 || got.Replies[0].ParentID != 101 {
		t.Fatal(got, calls, err)
	}
	valid := body
	for from, to := range map[string]string{`data-parent-id="101"`: `data-parent-id="103"`, `value="2"`: `value="1"`, "3 条回复": "4 条回复", ">3</span>": ">4</span>"} {
		body = strings.Replace(valid, from, to, 1)
		if _, err := c.Fetch(t.Context(), 7, 2); !errors.Is(err, v2ex.ErrIncomplete) {
			t.Fatal(from, err)
		}
	}
}

func TestReplyParentMarkup(t *testing.T) {
	const join = `<i class="reply-tree-join" data-for="101"></i>`
	const wrapped = `<div class="branch">` + join + `</div>`
	const depth = `data-depth="1"`
	for _, tc := range []struct {
		name, attrs, marker, content string
		want                         int64
		invalid                      bool
	}{
		{name: "wrapped", attrs: depth, marker: wrapped, want: 101},
		{name: "wrapped without depth", marker: wrapped, want: 101},
		{name: "matching sources", attrs: `data-parent-id="101"`, marker: wrapped, want: 101},
		{name: "body only", content: join},
		{name: "body alongside marker", marker: wrapped, content: join, want: 101},
		{name: "missing parent", attrs: depth, content: join, invalid: true},
		{name: "conflicting sources", attrs: `data-parent-id="100"`, marker: wrapped, invalid: true},
		{name: "duplicate markers", marker: join + wrapped, invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := strings.NewReplacer(
				`id="r_102"`, `id="r_102" `+tc.attrs,
				join, tc.marker,
				`<p>reply</p>`, `<p>reply</p>`+tc.content,
			).Replace(testPage(1))
			p, err := parseFixture(t, body, 1)
			if tc.invalid {
				if !errors.Is(err, v2ex.ErrIncomplete) {
					t.Fatalf("expected incomplete reply, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(p.rows) != 2 || p.rows[0].reply.ParentID != 0 || p.rows[1].reply.ParentID != tc.want {
				t.Fatalf("unexpected parent IDs: %+v", p.rows)
			}
		})
	}
}

func TestReplyParentOrder(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		page                      int
		firstParent, secondParent int64
		invalid                   bool
	}{
		{"unknown on first page", 1, 99, 0, true},
		{"previous page and earlier floor", 2, 99, 101, false},
		{"self", 2, 101, 0, true},
		{"later floor", 2, 102, 0, true},
		{"cycle", 2, 102, 101, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := (tc.page-1)*2 + 1
			p := topicPage{topic: v2ex.Topic{Count: 4}, pages: 2, rows: []replyRow{
				{floor: first, reply: v2ex.Reply{Post: v2ex.Post{ID: 101}, ParentID: tc.firstParent}},
				{floor: first + 1, reply: v2ex.Reply{Post: v2ex.Post{ID: 102}, ParentID: tc.secondParent}},
			}}
			got, err := p.thread(tc.page)
			if tc.invalid {
				if !errors.Is(err, v2ex.ErrIncomplete) {
					t.Fatalf("expected invalid parent, got %v", err)
				}
			} else if err != nil || !got.Topic.Details.Native || len(got.Replies) != 2 ||
				got.Replies[0].ParentID != tc.firstParent || got.Replies[1].ParentID != tc.secondParent {
				t.Fatal(got, err)
			}
		})
	}
}
