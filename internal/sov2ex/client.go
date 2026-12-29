// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package sov2ex searches the Flamewar node through the public SOV2EX API.
package sov2ex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"v2archive/internal/upstream"
)

const (
	PageSize = 10
	MaxPage  = 10000 / PageSize
	nodeID   = 314
)

type Topic struct {
	ID                     int64
	Title, Member, Excerpt string
	Created                int64
	Replies                int
}

type Results struct {
	Total  int
	Topics []Topic
}

type Client struct{ api *upstream.Client }

func New() *Client {
	api := upstream.NewSerial()
	api.Budget.Fallback = time.Minute
	return &Client{api: api}
}

func (c *Client) Available() error { return c.api.Available() }

func (c *Client) Search(ctx context.Context, query string, page int) (Results, error) {
	if page < 1 || page > MaxPage {
		return Results{}, errors.New("invalid search page")
	}
	// The API silently ignores numeric node filters. It requires the node slug.
	params := url.Values{
		"q": {query}, "node": {"flamewar"},
		"size": {strconv.Itoa(PageSize)}, "from": {strconv.Itoa((page - 1) * PageSize)},
	}
	ctx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	resp, err := c.api.Get(ctx, "https://www.sov2ex.com/api/search?"+params.Encode())
	if err != nil {
		return Results{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return Results{}, fmt.Errorf("SOV2EX status %d", resp.StatusCode)
	}
	return decode(resp.Body)
}

func decode(body io.Reader) (Results, error) {
	var result struct {
		TimedOut bool `json:"timed_out"`
		Total    *int
		Hits     []struct {
			Source struct {
				Node, Replies                   int
				ID                              int64
				Created, Member, Title, Content string
			} `json:"_source"`
			Highlight map[string][]string
		}
	}
	if err := json.NewDecoder(io.LimitReader(body, 4<<20)).Decode(&result); err != nil {
		return Results{}, err
	}
	if result.TimedOut || result.Total == nil || *result.Total < 0 || len(result.Hits) > PageSize || (*result.Total > 0 && result.Hits == nil) {
		return Results{}, errors.New("invalid SOV2EX response")
	}
	out := Results{Total: *result.Total}
	for _, hit := range result.Hits {
		s := hit.Source
		if s.Node != nodeID || s.ID <= 0 || s.Member == "" || s.Title == "" || s.Replies < 0 {
			continue
		}
		created, err := time.Parse("2006-01-02T15:04:05", s.Created)
		if err != nil {
			created, err = time.Parse(time.RFC3339, s.Created)
			if err != nil {
				continue
			}
		}
		text := s.Content
		for _, key := range []string{"content", "postscript_list.content", "reply_list.content"} {
			if fragments := hit.Highlight[key]; len(fragments) > 0 && (key == "content" || strings.TrimSpace(text) == "") {
				text = emphasis.Replace(fragments[0])
				break
			}
		}
		out.Topics = append(out.Topics, Topic{
			ID: s.ID, Created: created.Unix(), Replies: s.Replies,
			Title: truncate(s.Title, 180), Member: truncate(s.Member, 64), Excerpt: truncate(text, 120),
		})
	}
	return out, nil
}

// Treat snippets as plain text, including any markup supplied by members.
var emphasis = strings.NewReplacer("<em>", "", "</em>", "")

func truncate(text string, n int) string {
	text = strings.Join(strings.Fields(text), " ")
	for i := range text {
		if n == 0 {
			return text[:i] + "…"
		}
		n--
	}
	return text
}
