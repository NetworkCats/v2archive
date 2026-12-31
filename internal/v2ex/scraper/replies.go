// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package scraper

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"go.uber.org/zap"

	"v2archive/internal/v2ex"
)

type replyRow struct {
	floor int
	reply v2ex.Reply
}

const replyCell = ".cell[id^='r_']"

var (
	replyCount = regexp.MustCompile(`(?i)^([0-9,]+)\s*(?:条回复|repl(?:y|ies))`)
	noReplies  = regexp.MustCompile(`(?i)目前尚无回复|暂无回复|no (?:comments|replies) yet`)
)

func (p *topicPage) parseReplies(replies *goquery.Selection, ld *ldTopic, page int) error {
	t := &p.topic
	if replies.Length() == 0 {
		return incomplete("replies.container")
	}
	for _, tag := range replies.Find("a.tag").EachIter() {
		t.Details.Tags = append(t.Details.Tags, strings.TrimSpace(tag.Text()))
	}
	summary := strings.Join(strings.Fields(replies.Find(".cell > .gray").First().Text()), " ")
	total, known := ld.replyCount()
	if visible, ok := readCounter(replyCount, summary); ok {
		if known && visible != total {
			return incomplete("replies.total conflict", zap.Int("visible_total", visible), zap.Int("structured_total", total))
		}
		total = visible
	} else if !known && !noReplies.MatchString(replies.Text()) {
		return incomplete("replies.total")
	}
	t.Count = total
	pages, err := parsePagination(replies, page, total)
	if err != nil {
		return err
	}
	p.pages = pages
	cells := replies.Find(replyCell)
	for i, el := range cells.EachIter() {
		row, failure := parseReply(el, t.ID)
		if failure != nil {
			failure.Details = append(failure.Details, zap.Int("reply_row", i+1),
				zap.Int("rows", cells.Length()), zap.Int("total", total), zap.Int("pages", pages))
			return fmt.Errorf("reply row %d: %w", i+1, failure)
		}
		p.rows = append(p.rows, row)
	}
	if len(p.rows) > t.Count || (len(p.rows) == 0 && t.Count > 0) {
		return incomplete("replies.rows", zap.Int("rows", len(p.rows)), zap.Int("total", total), zap.Int("pages", pages))
	}
	// Native threads are rendered depth-first, not in floor order.
	slices.SortFunc(p.rows, func(a, b replyRow) int { return cmp.Compare(a.floor, b.floor) })
	ld.mergeComments(p.rows)
	for _, row := range p.rows {
		if strings.TrimSpace(row.reply.HTML) == "" && strings.TrimSpace(row.reply.Content) == "" {
			return incomplete("reply.body", zap.Int64("reply_id", row.reply.ID), zap.Int("floor", row.floor))
		}
	}
	return nil
}

func parseReply(el *goquery.Selection, topic int64) (replyRow, *v2ex.ParseError) {
	id, ok := v2ex.ParseID(strings.TrimPrefix(el.AttrOr("id", ""), "r_"))
	floor := number(el.Find(".no").First().Text())
	ago := el.Find(".ago").First()
	r := v2ex.Reply{TopicID: topic, Post: v2ex.Post{ID: id, Member: member(el, el.Find("strong a[href*='/member/']")), Created: timestamp(ago)}}
	content := el.Find(".reply_content").First()
	parent, hasParentAttr := el.Attr("data-parent-id")
	// Allow wrappers, but ignore markers in reply bodies or nested replies.
	join := el.Find(".reply-tree-join").FilterFunction(func(_ int, marker *goquery.Selection) bool {
		return marker.Closest(".reply_content, " + replyCell).IsSelection(el)
	})
	depth := number(el.AttrOr("data-depth", ""))
	failure := func(field string) *v2ex.ParseError {
		return incomplete(field, zap.Int64("reply_id", id), zap.Int("floor", floor),
			zap.Int("depth", depth), zap.Bool("has_parent_attr", hasParentAttr), zap.Int("join_count", join.Length()))
	}
	switch {
	case !ok:
		return replyRow{}, failure("reply.id")
	case floor < 1:
		return replyRow{}, failure("reply.floor")
	case r.Member.Username == "":
		return replyRow{}, failure("reply.author")
	case r.Created <= 0:
		return replyRow{}, failure("reply.created")
	}
	if content.Length() > 0 {
		body, err := content.Html()
		if err != nil {
			return replyRow{}, failure("reply.html")
		}
		r.HTML = body
		r.Content = plainText(content)
	}
	if _, via, ok := strings.Cut(ago.Text(), " via "); ok {
		r.Via = strings.TrimSpace(via)
	}
	heart := ago.Parent().Find("img[alt^='❤'],img[src*='/heart_']").First()
	raw := strings.TrimSpace(heart.Parent().Text())
	thanks, err := strconv.Atoi(strings.ReplaceAll(raw, ",", ""))
	if err == nil && thanks >= 0 {
		r.Thanks = thanks
	} else {
		r.ThanksMissing = true
	}
	if join.Length() != 0 {
		ref := join.AttrOr("data-for", "")
		if join.Length() != 1 || hasParentAttr && parent != ref {
			return replyRow{}, failure("reply.parent conflict")
		}
		parent = ref
	}
	if hasParentAttr || join.Length() != 0 {
		r.ParentID, ok = v2ex.ParseID(parent)
		if !ok {
			return replyRow{}, failure("reply.parent id")
		}
	} else if depth > 0 {
		return replyRow{}, failure("reply.parent missing")
	}
	return replyRow{floor, r}, nil
}
