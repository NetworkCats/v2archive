// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"strings"
	"testing"

	"v2archive/internal/v2ex"
)

func TestServerThreads(t *testing.T) {
	h, f := setup(t, testOptions{})
	f.replies = 5
	thread := f.fixture(42)
	for i, name := range []string{"alice", "bob", "charlie", "david", "eve"} {
		thread.Replies[i].Member.Username = name
	}
	thread.Topic.Member.Avatar = "//cdn.v2ex.com/op.png"
	thread.Replies[0].Member.Avatar = "//cdn.v2ex.com/alice.png"
	thread.Replies[2].HTML = `<p><span class="reply-at" onclick="secret()">@<a href="/member/alice">Alice</a></span> #1 hello</p>`
	thread.Replies[3].Content = "@bob #1 mismatch"
	thread.Replies[4].Content = "＠charlie hi"
	requireSave(t, h.store, thread)
	read := func(path string) string { return request(t, h, "GET", path, nil, 200).Body.String() }
	check := func(s string, pieces ...string) {
		t.Helper()
		for _, piece := range pieces {
			_, rest, ok := strings.Cut(s, piece)
			if !ok {
				t.Fatalf("missing/out of order: %q", piece)
			}
			s = rest
		}
	}
	inferred := read("/t/42")
	check(inferred,
		`src="https://cdn.v2ex.com/op.png"`,
		`id="r_12" data-floor="1" data-depth="0" data-descendants="2"`,
		`src="https://cdn.v2ex.com/alice.png"`,
		`id="r_14" data-floor="3" data-depth="1"`,
		`id="r_16" data-floor="5" data-depth="2"`,
		`id="r_13"`, `id="r_15" data-floor="4" data-depth="0"`,
	)
	votes := 12
	thread.Topic.Details = v2ex.Details{Views: 417, Favorites: 1, Thanks: 2, Upvotes: &votes, Native: true, Tags: []string{"tag"}, Appendices: []v2ex.Post{{Created: 10, HTML: "<script>secret()</script><p>extra</p>"}}}
	thread.Replies[2].ParentID = 13
	thread.Replies[2].Thanks = 69
	thread.Replies[2].Via = "Android"
	requireSave(t, h.store, thread)
	got := read("/t/42")
	check(got, `aria-label="赞同，12 票"`, "<p>extra</p>",
		`id="r_12"`, `id="r_13"`, `id="r_14" data-floor="3" data-depth="1"`,
		"via Android", `alt="感谢">69`, `id="r_16" data-floor="5" data-depth="0"`,
	)
	if strings.Contains(got, "secret()") {
		t.Fatal("unsafe appendix")
	}
	for _, page := range []string{inferred, got, read("/replies/42")} {
		for _, hidden := range []string{"人收藏", "人感谢"} {
			if strings.Contains(page, hidden) {
				t.Errorf("exposed private metadata: %s", hidden)
			}
		}
	}
	votes = 0
	requireSave(t, h.store, thread)
	check(read("/t/42"), `aria-label="赞同，0 票"`)
	thread.Topic.Details.Upvotes = nil
	requireSave(t, h.store, thread)
	check(read("/t/42"), `aria-label="赞同"`)
	thread.Topic.Details.Views++
	requireSave(t, h.store, thread)
	thread.Topic.Details.Appendices[0].HTML = "amended"
	requireSave(t, h.store, thread)
	check(read("/t/42"), "418 次点击", "amended")
}

func TestCrossPageParent(t *testing.T) {
	h, f := setup(t, testOptions{})
	f.replies = 102
	thread := f.fixture(42)
	thread.Replies[35].Member.Username = "alice"
	thread.Replies[100].Content = "@Alice hi"
	thread.Replies[101].Content = "#101"
	requireSave(t, h.store, thread)
	for _, path := range []string{"/t/42?p=2", "/replies/42?p=2"} {
		out := request(t, h, "GET", path, nil, 200).Body.String()
		if !strings.Contains(out, `href="?p=1#r_47"`) || !strings.Contains(out, `data-floor="102" data-depth="1"`) {
			t.Fatal("missing parent on", path)
		}
	}
}
