// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package scraper

import (
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"go.uber.org/zap"

	"v2archive/internal/v2ex"
)

func parseList(doc *goquery.Document, page int) (v2ex.TopicList, error) {
	var list v2ex.TopicList
	if nodeName(doc.Find("link[rel='canonical']").AttrOr("href", "")) != "flamewar" {
		return list, incomplete("list.node")
	}
	header := doc.Find("#Main .node-header .page-content-header")
	list.Total = number(header.Find(".topic-count strong").Text())
	list.Page = page
	rows := doc.Find("#Main #TopicsNode")
	pages, err := parsePagination(rows.Parent(), page, list.Total)
	if err != nil {
		return list, err
	}
	if list.Total <= 0 || page < 1 || pages != 1+(list.Total-1)/v2ex.TopicsPerPage {
		return list, incomplete("list.pagination")
	}
	list.Pages = pages
	// Keep only the public introduction and its emphasis, never the account controls.
	intro := header.Find(".intro")
	if span := intro.ChildrenFiltered("span"); span.Length() == 1 {
		intro = span
	}
	for _, part := range intro.Contents().EachIter() {
		if text := part.Text(); strings.TrimSpace(text) != "" {
			list.Intro = append(list.Intro, v2ex.IntroPart{Text: text, Bold: part.Is("strong")})
		}
	}
	seen := make(map[int64]bool)
	for _, row := range rows.ChildrenFiltered(".cell").EachIter() {
		topic, err := parseListTopic(row)
		if err != nil {
			return list, err
		}
		if seen[topic.ID] {
			return list, incomplete("list.duplicate")
		}
		seen[topic.ID] = true
		list.Topics = append(list.Topics, topic)
	}
	// V2EX can omit topics on an interior page without changing its pagination.
	expected := min(v2ex.TopicsPerPage, list.Total-list.First()+1)
	if count := len(list.Topics); count != expected {
		details := []zap.Field{
			zap.Int("rows", count), zap.Int("expected_rows", expected),
			zap.Int("total", list.Total), zap.Int("pages", pages),
		}
		if count == 0 || count > expected || page == pages {
			return list, incomplete("list.rows", details...)
		}
		zap.L().Warn("V2EX list shorter than expected", append(details, zap.Int("page", page))...)
	}
	return list, nil
}

func parseListTopic(row *goquery.Selection) (v2ex.ListTopic, error) {
	link := row.Find(".item_title a").First()
	href := link.AttrOr("href", "")
	id, ok := topicID(href)
	info := row.Find(".topic_info")
	members := info.Find("strong a[href*='/member/']")
	t := v2ex.ListTopic{
		ID: id, Title: strings.TrimSpace(link.Text()),
		Member: member(row, members), Active: timestamp(info.Find("span[title]").First()),
		LastReply: strings.TrimSpace(members.Eq(1).Text()),
	}
	if !ok || t.Title == "" || t.Member.Username == "" || t.Active <= 0 {
		return t, incomplete("list.topic")
	}
	if badge := row.Find(".count_livid,.count_orange,.count_blue,.count_green"); badge.Length() > 0 {
		t.Replies = number(badge.Text())
		if t.Replies <= 0 || !matchesTopic(badge.AttrOr("href", ""), id) {
			return t, incomplete("list.replies")
		}
	}
	if _, count, found := strings.Cut(href, "#reply"); found && count != strconv.Itoa(t.Replies) {
		return t, incomplete("list.reply count")
	}
	return t, nil
}
