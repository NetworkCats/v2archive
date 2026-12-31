// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package scraper

import (
	"github.com/PuerkitoBio/goquery"
	"go.uber.org/zap"

	"v2archive/internal/v2ex"
)

func parsePagination(container *goquery.Selection, page, total int) (int, error) {
	pages := 1
	if input := container.Find(".page_input").First(); input.Length() > 0 {
		pages = number(input.AttrOr("max", ""))
		if actual := number(input.AttrOr("value", "")); actual != page {
			return 0, incomplete("pagination.input", zap.Int("actual_page", actual), zap.Int("pages", pages))
		}
	} else {
		for _, el := range container.Find(".page_normal,.page_current").EachIter() {
			pages = max(pages, number(el.Text()))
		}
	}
	if current := container.Find(".page_current").First(); current.Length() > 0 && number(current.Text()) != page {
		return 0, incomplete("pagination.current", zap.Int("actual_page", number(current.Text())), zap.Int("pages", pages))
	}
	if pages < page || pages > max(total, 1) {
		return 0, incomplete("pagination.pages", zap.Int("pages", pages), zap.Int("total", total))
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
		first, last := 0, 0
		if len(p.rows) > 0 {
			first, last = p.rows[0].floor, p.rows[len(p.rows)-1].floor
		}
		return v2ex.Thread{}, incomplete("page bounds", zap.Int("total", p.topic.Count), zap.Int("pages", p.pages),
			zap.Int("rows", len(p.rows)), zap.Int("first_floor", first), zap.Int("last_floor", last), zap.Int("inferred_page_size", size))
	}
	floors := make(map[int64]int, len(p.rows))
	for i, row := range p.rows {
		if row.floor != t.First+i || floors[row.reply.ID] != 0 {
			return v2ex.Thread{}, incomplete("floor sequence or duplicate reply", zap.Int64("reply_id", row.reply.ID),
				zap.Int("floor", row.floor), zap.Int("expected_floor", t.First+i), zap.Int("previous_floor", floors[row.reply.ID]))
		}
		floors[row.reply.ID] = row.floor
	}
	for _, row := range p.rows {
		if parent := row.reply.ParentID; parent != 0 {
			// Only later pages can reference a parent outside this page.
			floor, onPage := floors[parent]
			if floor >= row.floor || (!onPage && number == 1) {
				return v2ex.Thread{}, incomplete("reply parent", zap.Int64("reply_id", row.reply.ID), zap.Int("floor", row.floor),
					zap.Int64("parent_id", parent), zap.Int("parent_floor", floor))
			}
			t.Topic.Details.Native = true
		}
		t.Replies = append(t.Replies, row.reply)
	}
	return t, nil
}
