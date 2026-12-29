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
		if r.URL.RequestURI() != "/t/7?p=2" || r.Referer() != edge+"/t/7" {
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
