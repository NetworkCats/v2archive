// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"v2archive/internal/archive"
	"v2archive/internal/v2ex"
)

type replyView struct {
	v2ex.Reply
	Floor, Depth, Descendants int
	Parent                    *replyView
	ParentPage                int
	Lines                     []int
	Continuation              bool
	children                  []*replyView
}

var (
	address        = regexp.MustCompile(`^[@＠]([a-zA-Z0-9_]+)\b`)
	floorRef       = regexp.MustCompile(`^[#＃]([0-9]+)\b`)
	anotherAddress = regexp.MustCompile(`^[,，]?\s*[@＠]`)
)

// Mentions may span several inline tags. Ignore quotations, code, and
// addresses after the first line, just as for a plain-text reply.
func opening(post v2ex.Post) string {
	if post.HTML == "" {
		line, _, _ := strings.Cut(strings.TrimSpace(post.Content), "\n")
		return line
	}
	z := html.NewTokenizer(strings.NewReader(post.HTML))
	var b strings.Builder
	for b.Len() < 256 {
		switch z.Next() {
		case html.TextToken:
			b.Write(z.Text())
		case html.StartTagToken, html.SelfClosingTagToken:
			name, _ := z.TagName()
			switch string(name) {
			case "p", "div":
				if strings.TrimSpace(b.String()) != "" {
					return strings.TrimSpace(b.String())
				}
			case "br", "blockquote", "code", "pre", "script", "style":
				return strings.TrimSpace(b.String())
			}
		case html.ErrorToken:
			return strings.TrimSpace(b.String())
		}
	}
	return strings.TrimSpace(b.String())
}

func inferredParent(post v2ex.Post, floors map[int]*replyView, latest map[string]*replyView) *replyView {
	text, _, _ := strings.Cut(opening(post), "\n")
	name := ""
	if m := address.FindStringSubmatch(text); m != nil {
		name = strings.ToLower(m[1])
		text = strings.TrimSpace(text[len(m[0]):])
		if strings.HasPrefix(text, "-") {
			return nil
		}
	}
	if m := floorRef.FindStringSubmatch(text); m != nil {
		n, _ := strconv.Atoi(m[1])
		parent := floors[n]
		if name == "" || (parent != nil && strings.EqualFold(parent.Member.Username, name)) {
			return parent
		}
		return nil
	}
	if name != "" && !anotherAddress.MatchString(text) {
		return latest[name]
	}
	return nil
}

func threadRows(s archive.Page, threaded bool) []*replyView {
	if !threaded {
		rows := make([]*replyView, len(s.Replies))
		for i, reply := range s.Replies {
			rows[i] = &replyView{Reply: reply, Floor: s.Floor(i)}
		}
		return rows
	}
	floors := make(map[int]*replyView)
	latest := make(map[string]*replyView)
	ids := make(map[int64]*replyView)
	add := func(row *replyView) {
		floors[row.Floor] = row
		latest[strings.ToLower(row.Member.Username)] = row
		ids[row.ID] = row
	}
	for _, ref := range s.Earlier {
		add(&replyView{Floor: ref.Floor, ParentPage: ref.Page, Reply: v2ex.Reply{Post: v2ex.Post{ID: ref.ID, Member: v2ex.Member{Username: ref.Username}}}})
	}
	var roots []*replyView
	for i, reply := range s.Replies {
		row := &replyView{Reply: reply, Floor: s.Floor(i)}
		if s.Topic.Details.Native {
			row.Parent = ids[reply.ParentID]
		} else {
			row.Parent = inferredParent(reply.Post, floors, latest)
		}
		// Only earlier floors can be parents, so cycles are impossible.
		if parent := row.Parent; parent != nil && parent.Floor >= s.Floor(0) {
			row.Depth = min(parent.Depth+1, 4)
			row.Continuation = row.Depth == parent.Depth && len(parent.children) == 0
			parent.children = append(parent.children, row)
		} else {
			if parent != nil {
				row.ParentPage = parent.ParentPage
			}
			roots = append(roots, row)
		}
		add(row)
	}
	out := make([]*replyView, 0, len(s.Replies))
	var visit func(*replyView, []int)
	visit = func(row *replyView, lines []int) {
		out = append(out, row)
		row.Lines = lines
		start := len(out)
		for i, child := range row.children {
			next := lines
			if i < len(row.children)-1 && row.Depth < 4 {
				next = append(lines[:len(lines):len(lines)], row.Depth)
			}
			visit(child, next)
		}
		row.Descendants = len(out) - start
	}
	for _, root := range roots {
		visit(root, nil)
	}
	return out
}
