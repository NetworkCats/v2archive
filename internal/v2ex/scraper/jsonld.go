// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package scraper

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"v2archive/internal/v2ex"
)

type ldPost struct {
	Type                 string `json:"@type"`
	Text                 string
	Author               struct{ Name string }
	DatePublished        string
	InteractionStatistic json.RawMessage
}

type ldTopic struct {
	ldPost
	URL, MainEntityOfPage  string
	Headline, DateModified string
	IsPartOf               struct{ URL string }
	CommentCount           *int
	Comment                json.RawMessage
	Graph                  json.RawMessage `json:"@graph"`
}

// Accept a single object or an array. Ignore malformed entries individually
// so one broken counter or comment cannot discard its siblings.
func ldList[T any](raw json.RawMessage) []T {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil
	}
	var items []json.RawMessage
	if raw[0] == '{' {
		items = append(items, raw)
	} else if json.Unmarshal(raw, &items) != nil {
		return nil
	}
	list := make([]T, 0, len(items))
	for _, item := range items {
		var v T
		if json.Unmarshal(item, &v) == nil {
			list = append(list, v)
		}
	}
	return list
}

func discussion(doc *goquery.Document, id int64) ldTopic {
	for _, script := range doc.Find(`script[type="application/ld+json"]`).EachIter() {
		if script.ParentsFiltered(".topic_content, .reply_content").Length() != 0 {
			continue
		}
		for _, root := range ldList[ldTopic]([]byte(script.Text())) {
			for _, t := range append(ldList[ldTopic](root.Graph), root) {
				if t.Type != "DiscussionForumPosting" {
					continue
				}
				if t.URL == "" && t.MainEntityOfPage == "" {
					continue
				}
				if t.URL != "" && !matchesTopic(t.URL, id) || t.MainEntityOfPage != "" && !matchesTopic(t.MainEntityOfPage, id) {
					continue
				}
				return t
			}
		}
	}
	return ldTopic{}
}

func topicID(raw string) (int64, bool) {
	if strings.HasPrefix(raw, "/t/") {
		raw = "https://www.v2ex.com" + raw
	}
	return v2ex.TopicID(raw)
}

func matchesTopic(raw string, id int64) bool {
	got, ok := topicID(raw)
	return ok && got == id
}

func ldTime(raw string) int64 {
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil || t.Unix() <= 0 {
		return 0
	}
	return t.Unix()
}

func (p ldPost) count(action string) (int, bool) {
	type counter struct {
		InteractionType      string
		UserInteractionCount *int
	}
	for _, c := range ldList[counter](p.InteractionStatistic) {
		switch c.InteractionType {
		case "https://schema.org/" + action, "http://schema.org/" + action, action:
			if n := c.UserInteractionCount; n != nil && *n >= 0 {
				return *n, true
			}
		}
	}
	return 0, false
}

func (t ldTopic) replyCount() (int, bool) {
	if t.CommentCount != nil && *t.CommentCount >= 0 {
		return *t.CommentCount, true
	}
	return t.count("ReplyAction")
}

// Comments lack IDs and may cover a single page or the entire topic. Require
// a unique match on both sides, independent of the DOM's threaded order.
func (t ldTopic) mergeComments(rows []replyRow) {
	type key struct {
		author  string
		created int64
	}
	comments := ldList[ldPost](t.Comment)
	if len(comments) == 0 {
		return
	}
	byKey := make(map[key]*v2ex.Reply, len(rows))
	for i := range rows {
		r := &rows[i].reply
		k := key{strings.ToLower(r.Member.Username), r.Created}
		if _, exists := byKey[k]; exists {
			byKey[k] = nil
		} else {
			byKey[k] = r
		}
	}
	matches := make(map[*v2ex.Reply]*ldPost)
	for i := range comments {
		c := &comments[i]
		if c.Type != "" && c.Type != "Comment" {
			continue
		}
		r := byKey[key{strings.ToLower(strings.TrimSpace(c.Author.Name)), ldTime(c.DatePublished)}]
		if r == nil {
			continue
		}
		if _, exists := matches[r]; exists {
			matches[r] = nil
		} else {
			matches[r] = c
		}
	}
	for r, c := range matches {
		if c == nil {
			continue
		}
		r.Member.Username = strings.TrimSpace(c.Author.Name)
		if strings.TrimSpace(c.Text) != "" {
			r.Content = c.Text
		}
		if n, ok := c.count("LikeAction"); ok {
			r.Thanks = n
			r.ThanksMissing = false
		}
	}
}
