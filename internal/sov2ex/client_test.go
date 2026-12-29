// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package sov2ex

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"v2archive/internal/limit"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSearchNodeAndPage(t *testing.T) {
	const query = "工作&node=go"
	c := New()
	c.api.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query()
		if r.URL.Host != "www.sov2ex.com" || r.URL.Path != "/api/search" || len(q["node"]) != 1 || q.Get("node") != "flamewar" || q.Get("q") != query || q.Get("from") != "10" || q.Get("size") != "10" {
			t.Fatalf("unexpected request: %s", r.URL)
		}
		const response = `{"total":42,"hits":[
			{"_source":{"node":314,"id":123,"member":"user","title":"a","content":"intro","created":"2020-01-02T03:04:05","replies":6},"highlight":{"content":["<em>工作</em>   好"]}},
			{"_source":{"node":770,"id":456,"member":"user","title":"b","created":"2020-01-02T03:04:05","replies":0}}
		]}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response))}, nil
	})
	results, err := c.Search(t.Context(), query, 2)
	if err != nil || len(results.Topics) != 1 || results.Total != 42 {
		t.Fatal(results, err)
	}
	want := Topic{ID: 123, Member: "user", Title: "a", Excerpt: "工作 好", Created: time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC).Unix(), Replies: 6}
	if results.Topics[0] != want {
		t.Fatal(results.Topics[0])
	}
}

func TestSearchCooldown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := New()
		calls := 0
		c.api.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": {"21"}}, Body: http.NoBody}, nil
			}
			h := http.Header{}
			h.Set("X-RateLimit-Remaining", "0")
			h.Set("RateLimit-Reset", "45")
			return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader(`{"total":0,"hits":[]}`))}, nil
		})
		for _, step := range []struct{ remaining, advance time.Duration }{
			{21 * time.Second, 20 * time.Second}, {time.Second, time.Second},
		} {
			_, err := c.Search(t.Context(), "a", 1)
			var rate *limit.RateLimit
			if !errors.As(err, &rate) || rate.Wait != step.remaining || calls != 1 {
				t.Fatal(calls, err)
			}
			time.Sleep(step.advance)
		}
		if _, err := c.Search(t.Context(), "b", 1); err != nil || calls != 2 || c.Available() == nil {
			t.Fatal(calls, err)
		}
		time.Sleep(45 * time.Second)
		if err := c.Available(); err != nil {
			t.Fatal(err)
		}
	})
}
