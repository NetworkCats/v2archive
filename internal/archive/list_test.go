// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package archive

import (
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"v2archive/internal/v2ex"
)

func TestListCache(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache.db")
	synctest.Test(t, func(t *testing.T) {
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		save := func(page, total int) {
			t.Helper()
			list := v2ex.TopicList{Page: page, Total: total, Topics: []v2ex.ListTopic{{ID: 42, Active: 1}}}
			if err := s.CacheTopicList(t.Context(), list, s.StartRequest()); err != nil {
				t.Fatal(err)
			}
		}
		check := func(page int, hit bool) {
			t.Helper()
			got, err := s.TopicList(t.Context(), page)
			if err != nil || (got.Page == page) != hit {
				t.Fatal(page, hit, got, err)
			}
		}
		save(1, 100)
		save(5, 100)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		s, err = Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()
		check(1, true)
		time.Sleep(10 * time.Minute)
		check(1, false)
		check(5, false)
		save(5, 100)
		save(1, 101)
		check(5, false)
		check(1, true)
	})
}

func TestListDetectsNewRepliesToOldTopic(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	ctx := t.Context()
	for n := 1; n <= 3; n++ {
		thread := v2ex.Thread{
			Page: n, Pages: 3, First: n,
			Topic:   v2ex.Topic{Post: v2ex.Post{ID: 42, Created: 1}, Count: 3},
			Replies: []v2ex.Reply{{TopicID: 42, Post: v2ex.Post{ID: int64(n)}}},
		}
		if err := s.Save(ctx, thread, s.StartRequest()); err != nil {
			t.Fatal(err)
		}
	}
	for _, count := range []int{3, 4} {
		list := v2ex.TopicList{Page: 1, Total: 1, Topics: []v2ex.ListTopic{{ID: 42, Replies: count}}}
		if err := s.CacheTopicList(ctx, list, s.StartRequest()); err != nil {
			t.Fatal(err)
		}
		for n := 1; n <= 3; n++ {
			p, err := s.Read(ctx, 42, n)
			shouldExpire := count > 3 && n != 2
			if err != nil || len(p.Replies) != 1 || (p.Expires == 0) != shouldExpire {
				t.Fatalf("count %d page %d: %v %v", count, n, p, err)
			}
		}
	}
}

func TestListInvalidationSurvivesLateTopic(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	ctx := t.Context()
	thread := v2ex.Thread{Page: 1, Pages: 1, First: 1, Topic: v2ex.Topic{Post: v2ex.Post{ID: 42, Created: 1}}}
	save := func(id int64) {
		t.Helper()
		if err := s.Save(ctx, thread, id); err != nil {
			t.Fatal(err)
		}
	}
	check := func(expired bool) {
		t.Helper()
		got, err := s.Read(ctx, 42, 1)
		if err != nil || got.Page != 1 || (got.Expires == 0) != expired {
			t.Fatalf("expected expired=%t: %+v %v", expired, got, err)
		}
	}
	for _, cold := range []bool{true, false} {
		started, listing := s.StartRequest(), s.StartRequest()
		if cold {
			started, listing = listing, started
		}
		list := v2ex.TopicList{Page: 1, Total: 1, Topics: []v2ex.ListTopic{{ID: 42, Replies: thread.Topic.Count + 1}}}
		if err := s.CacheTopicList(ctx, list, listing); err != nil {
			t.Fatal(err)
		}
		if !cold {
			check(true)
			if err := s.DeferRetry(ctx, 42, 1, MissingRetry, started, thread.Topic.Count); err != nil {
				t.Fatal(err)
			}
			check(true)
		}
		// Shifting the node pages must not erase the notice of a new reply.
		if err := s.CacheTopicList(ctx, v2ex.TopicList{Page: 2, Total: 21}, s.StartRequest()); err != nil {
			t.Fatal(err)
		}
		save(started)
		check(true)
		thread.Topic.Count++
		thread.Replies = append(thread.Replies, v2ex.Reply{TopicID: 42, Post: v2ex.Post{ID: int64(thread.Topic.Count)}})
		save(s.StartRequest())
		check(false)
	}
}
