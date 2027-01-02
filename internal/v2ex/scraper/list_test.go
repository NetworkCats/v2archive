// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package scraper

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"v2archive/internal/v2ex"
)

const listHTML = `<link rel="canonical" href="https://www.v2ex.com/go/flamewar">` + toolbar + `
<div id="Main">
<div class="node-header"><div class="cell page-content-header">
  <span class="topic-count">主题总数 <strong>1,002</strong></span>
  <div class="intro"><span>intro<strong>bold</strong></span></div>
</div><div class="cell_ops"><a href="/favorite/node/314">private</a></div></div>
<div class="box">
<input class="page_input" value="51" max="51">
<div id="TopicsNode">
  <div class="cell">
    <img class="avatar" src="//cdn.v2ex.com/avatar/1.png">
    <span class="item_title"><a href="/t/42#reply7">A &amp; B</a></span>
    <span class="topic_info"><strong><a href="/member/op">op</a></strong>
    <span title="2026-12-29 19:37:58 +08:00">1 小时前</span>
    最后回复来自 <strong><a href="/member/bob">bob</a></strong></span>
    <a class="count_livid" href="https://edge.v2ex.com/t/42#reply7">7</a>
  </div>
  <div class="cell">
    <span class="item_title"><a href="https://edge.v2ex.com/t/52#reply0">second</a></span>
    <span class="topic_info"><strong><a href="/member/alice">alice</a></strong>
    <span title="2026-12-29 17:37:58 +08:00"></span></span>
  </div>
</div></div></div>`

func TestListRowCounts(t *testing.T) {
	const start = `<div id="TopicsNode">`
	header, _, _ := strings.Cut(listHTML, start)
	header = strings.NewReplacer("1,002", "16,034", `value="51"`, `value="25"`, `max="51"`, `max="802"`).Replace(header)
	const row = `<div class="cell">
		<span class="item_title"><a href="/t/ID">topic</a></span>
		<span class="topic_info"><strong><a href="/member/op">op</a></strong>
		<span title="2026-12-29 17:37:58 +08:00"></span></span>
	</div>`
	for _, count := range []int{0, 1, 19, 20, 21} {
		t.Run(strconv.Itoa(count), func(t *testing.T) {
			core, logs := observer.New(zap.WarnLevel)
			t.Cleanup(zap.ReplaceGlobals(zap.New(core)))
			var body strings.Builder
			body.WriteString(header + start)
			for i := range count {
				body.WriteString(strings.Replace(row, "ID", strconv.Itoa(481+i), 1))
			}
			body.WriteString("</div></div></div>")
			c := signedInClient(t)
			c.upstream.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) {
				return webResponse(body.String()), nil
			})
			list, err := c.List(t.Context(), 25)
			if count == 0 || count > 20 {
				parse, ok := errors.AsType[*v2ex.ParseError](err)
				if !ok || parse.Field != "list.rows" {
					t.Fatalf("expected list.rows, got %v", err)
				}
				return
			}
			if err != nil || list.Page != 25 || list.Pages != 802 || list.Total != 16034 || len(list.Topics) != count {
				t.Fatalf("unexpected page: %+v, %v", list, err)
			}
			if count == 20 {
				if logs.Len() != 0 {
					t.Fatal(logs.All())
				}
				return
			}
			if logs.Len() != 1 {
				t.Fatalf("expected one warning, got %d", logs.Len())
			}
			fields := logs.All()[0].ContextMap()
			if fields["page"] != int64(25) || fields["rows"] != int64(count) || fields["expected_rows"] != int64(20) {
				t.Fatal(fields)
			}
		})
	}
}

func TestListPageURLs(t *testing.T) {
	for _, tt := range []struct {
		page                        int
		path, referer, total, pages string
	}{
		{1, "/go/flamewar?p=1", "", "2", "1"},
		{2, "/go/flamewar?p=2", edge + "/go/flamewar?p=1", "22", "2"},
	} {
		c := signedInClient(t)
		body := strings.NewReplacer("1,002", tt.total, `"51"`, `"`+tt.pages+`"`).Replace(listHTML)
		c.upstream.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
			if r.URL.RequestURI() != tt.path || r.Referer() != tt.referer {
				t.Fatalf("unexpected list request: %s, referer %q", r.URL, r.Referer())
			}
			return webResponse(body), nil
		})
		list, err := c.List(t.Context(), tt.page)
		if err != nil || list.Page != tt.page || len(list.Topics) != 2 {
			t.Fatal(list, err)
		}
	}
}

func TestList(t *testing.T) {
	c := signedInClient(t)
	body := listHTML
	c.upstream.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet || r.URL.String() != edge+"/go/flamewar?p=51" ||
			r.Referer() != edge+"/go/flamewar?p=50" || r.Header.Get("Cookie") != "A2=ok" {
			t.Fatal("unexpected list request")
		}
		return webResponse(body), nil
	})
	list, err := c.List(t.Context(), 51)
	if err != nil || list.Page != 51 || list.Pages != 51 || list.Total != 1002 || list.First() != 1001 || list.Last() != 1002 {
		t.Fatal(list, err)
	}
	first, second := list.Topics[0], list.Topics[1]
	if len(list.Intro) != 2 || !list.Intro[1].Bold || first.ID != 42 || first.Title != "A & B" ||
		first.Member.Username != "op" || first.Member.Avatar != "//cdn.v2ex.com/avatar/1.png" ||
		first.Active-second.Active != 7200 || first.Replies != 7 || first.LastReply != "bob" ||
		second.ID != 52 || second.Replies != 0 || second.LastReply != "" {
		t.Fatal(list)
	}
	for from, to := range map[string]string{
		"/go/flamewar": "/go/other", "1,002": "1,003", `value="51"`: `value="50"`,
		"/t/52": "/t/42", "+08:00": "invalid", "edge.v2ex.com": "example.com", ">7</a>": ">5</a>",
	} {
		body = strings.Replace(listHTML, from, to, 1)
		if _, err := c.List(t.Context(), 51); !errors.Is(err, v2ex.ErrIncomplete) {
			t.Errorf("accepted malformed %s: %v", from, err)
		}
	}
}
