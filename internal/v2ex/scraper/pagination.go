// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package scraper

import (
	"github.com/PuerkitoBio/goquery"

	"v2archive/internal/v2ex"
)

func parsePagination(container *goquery.Selection, page, total int) (int, error) {
	pages := 1
	if input := container.Find(".page_input").First(); input.Length() > 0 {
		pages = number(input.AttrOr("max", ""))
		if number(input.AttrOr("value", "")) != page {
			return 0, incomplete("pagination.input")
		}
	} else {
		for _, el := range container.Find(".page_normal,.page_current").EachIter() {
			pages = max(pages, number(el.Text()))
		}
	}
	if current := container.Find(".page_current").First(); current.Length() > 0 && number(current.Text()) != page {
		return 0, incomplete("pagination.current")
	}
	if pages < page || pages > max(total, 1) {
		return 0, incomplete("pagination.pages")
	}
	return pages, nil
}

func (p topicPage) thread(number int) (v2ex.Thread, error) {
	t := v2ex.Thread{Topic: p.topic, Page: number, Pages: p.pages, First: 1}
	if number > 1 && len(p.rows) > 0 {
		t.First = p.rows[0].floor
	}
	size := len(p.rows)
	if number > 1 {
		size = (t.First - 1) / (number - 1)
	}
	if number < 1 || t.First != 1+(number-1)*size || (p.topic.Count > 0 && size == 0) ||
		(number < p.pages && len(p.rows) != size) || (number == p.pages && t.First-1+len(p.rows) != p.topic.Count) ||
		(size > 0 && (p.topic.Count-1)/size+1 != p.pages) {
		return v2ex.Thread{}, incomplete("page bounds")
	}
	floors := make(map[int64]int, len(p.rows))
	for i, row := range p.rows {
		if row.floor != t.First+i || floors[row.reply.ID] != 0 {
			return v2ex.Thread{}, incomplete("floor sequence or duplicate reply")
		}
		floors[row.reply.ID] = row.floor
	}
	for _, row := range p.rows {
		if parent := row.reply.ParentID; parent != 0 {
			// Only later pages can reference a parent outside this page.
			floor, onPage := floors[parent]
			if floor >= row.floor || (!onPage && number == 1) {
				return v2ex.Thread{}, incomplete("reply parent")
			}
			t.Topic.Details.Native = true
		}
		t.Replies = append(t.Replies, row.reply)
	}
	return t, nil
}
