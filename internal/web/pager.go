// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package web

type pager struct {
	Page, Pages   int
	Label, Action string
	Replies       bool
	Numbers       []int
}

// Replies show every page. The node has hundreds of pages, so keep the
// endpoints and a moving window, using zero for a gap.
func pagination(page, pages int, replies bool) pager {
	p := pager{Page: page, Pages: pages, Label: "帖子分页", Action: "/go/flamewar"}
	first, last := 1, pages
	if replies {
		p.Label, p.Action, p.Replies = "回复分页", "#replies", true
	} else if pages > 11 {
		first = max(1, min(page-4, pages-9))
		last = first + 9
	}
	if first > 1 {
		p.Numbers = append(p.Numbers, 1)
		if first > 2 {
			p.Numbers = append(p.Numbers, 0)
		}
	}
	for i := first; i <= last; i++ {
		p.Numbers = append(p.Numbers, i)
	}
	if last < pages {
		if last < pages-1 {
			p.Numbers = append(p.Numbers, 0)
		}
		p.Numbers = append(p.Numbers, pages)
	}
	return p
}
