// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package v2ex defines the topic data and errors shared by the scraper and archive.
package v2ex

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
)

var (
	ErrMissing    = errors.New("topic unavailable")
	ErrForbidden  = errors.New("V2EX denied access (HTTP 403)")
	ErrNode       = errors.New("not a flamewar topic")
	ErrIncomplete = errors.New("incomplete V2EX response")
)

type Member struct {
	Username string
	Avatar   string
}

type Post struct {
	ID      int64
	Member  Member
	Created int64
	Content string
	HTML    string
}

type Details struct {
	Appendices               []Post
	Tags                     []string
	Views, Favorites, Thanks int
	Modified                 int64
	Native                   bool
	Upvotes                  *int
	// Preserve unknown counters across partial and out-of-order responses.
	Missing struct{ Views, Favorites, Thanks, Upvotes bool }
}

type Topic struct {
	Post
	Details Details
	Title   string
	Node    string
	Count   int
}

type Reply struct {
	Post
	TopicID       int64
	ParentID      int64
	Via           string
	Thanks        int
	ThanksMissing bool
}

type Thread struct {
	Page, Pages, First int
	Topic              Topic
	Replies            []Reply
}

func ParseID(s string) (int64, bool) {
	id, err := strconv.ParseInt(s, 10, 64)
	return id, err == nil && id > 0 && strconv.FormatInt(id, 10) == s
}

// TopicID extracts the ID only. The client never fetches a user-supplied URL.
func TopicID(raw string) (int64, bool) {
	raw = strings.TrimSpace(raw)
	scheme, _, _ := strings.Cut(raw, "://")
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	} else if !strings.EqualFold(scheme, "https") && !strings.EqualFold(scheme, "http") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return 0, false
	}
	host := strings.ToLower(u.Host)
	if host != "v2ex.com" && !strings.HasSuffix(host, ".v2ex.com") {
		return 0, false
	}
	s, ok := strings.CutPrefix(u.Path, "/t/")
	if !ok {
		return 0, false
	}
	return ParseID(strings.TrimSuffix(s, "/"))
}
