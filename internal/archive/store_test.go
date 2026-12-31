// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package archive

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"v2archive/internal/v2ex"
)

func TestPageExpiryByTopicAge(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, err := Open(":memory:")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()
		// Use weekday peak hours for both sides of each age threshold.
		now := time.Now().In(beijing)
		monday := time.Date(now.Year(), now.Month(), now.Day()+8-int(now.Weekday()), 10, 0, 0, 0, beijing)
		time.Sleep(time.Until(monday))
		const day = 24 * time.Hour
		for i, tc := range []struct{ age, before, after time.Duration }{
			{time.Hour, 3 * time.Minute, 5 * time.Minute},
			{6 * time.Hour, 5 * time.Minute, 10 * time.Minute},
			{day, 10 * time.Minute, 15 * time.Minute},
			{3 * day, 15 * time.Minute, 30 * time.Minute},
			{7 * day, 30 * time.Minute, 2 * time.Hour},
			{30 * day, 2 * time.Hour, 12 * time.Hour},
			{90 * day, 12 * time.Hour, day},
			{365 * day, day, 30 * day},
			{5 * 365 * day, 30 * day, 90 * day},
			{10 * 365 * day, 90 * day, 365 * day},
		} {
			id := int64(i + 1)
			start := time.Now()
			topic := v2ex.Topic{Post: v2ex.Post{ID: id, Created: start.Add(time.Second - tc.age).Unix()}, Count: 2}
			for page := 1; page <= 2; page++ {
				if page == 2 {
					time.Sleep(time.Second)
				}
				thread := v2ex.Thread{Page: page, Pages: 2, First: page, Topic: topic,
					Replies: []v2ex.Reply{{TopicID: id, Post: v2ex.Post{ID: int64(page), Created: topic.Created}}}}
				if err := s.Save(t.Context(), thread, s.StartRequest()); err != nil {
					t.Fatal(err)
				}
			}
			for page, want := range []time.Time{start.Add(tc.before), time.Now().Add(tc.after)} {
				got, err := s.Read(t.Context(), id, page+1)
				if err != nil || got.Expires != want.Unix() {
					t.Fatalf("threshold %v page %d: expires=%d, want %d, err=%v", tc.age, page+1, got.Expires, want.Unix(), err)
				}
			}
		}
	})
}

func TestReplacePageAndRollback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache.db")
	open := func() *Store {
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	p := v2ex.Thread{Page: 1, Pages: 1, First: 1, Topic: v2ex.Topic{Post: v2ex.Post{ID: 7, Created: 1, HTML: "original"}, Count: 1}, Replies: []v2ex.Reply{{TopicID: 7, Post: v2ex.Post{ID: 41, Content: "reply"}, Thanks: 12}}}
	if err := s.Save(t.Context(), p, s.StartRequest()); err != nil {
		t.Fatal(err)
	}
	p.Topic.HTML = "updated"
	p.Replies[0].ThanksMissing = true
	p.Replies[0].Thanks = 0
	if err := s.Save(t.Context(), p, s.StartRequest()); err != nil {
		t.Fatal(err)
	}
	p.Topic.HTML = "invalid"
	p.Replies[0].TopicID = 8
	if err := s.Save(t.Context(), p, s.StartRequest()); !errors.Is(err, v2ex.ErrIncomplete) {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open()
	defer func() { _ = s.Close() }()
	got, err := s.Read(t.Context(), 7, 1)
	if err != nil || got.Topic.HTML != "updated" || len(got.Replies) != 1 || got.Replies[0].Thanks != 12 {
		t.Fatal(got, err)
	}
	for _, table := range []string{"cached_topics", "cached_pages", "cached_replies"} {
		var n int
		if err := s.reader.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil || n != 1 {
			t.Fatal(table, n, err)
		}
	}
}

func TestPartialAndLateTopicHeaders(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	ctx := t.Context()
	save := func(page int, topic v2ex.Topic, id int64) {
		t.Helper()
		thread := v2ex.Thread{
			Page: page, Pages: 2, First: page, Topic: topic,
			Replies: []v2ex.Reply{{TopicID: topic.ID, Post: v2ex.Post{ID: int64(page)}}},
		}
		if err := s.Save(ctx, thread, id); err != nil {
			t.Fatal(err)
		}
	}
	read := func() v2ex.Topic {
		t.Helper()
		p, err := s.Read(ctx, 42, 1)
		if err != nil {
			t.Fatal(err)
		}
		return p.Topic
	}
	votes := 5
	first := v2ex.Topic{
		Post:  v2ex.Post{ID: 42, Created: 1, Content: "body", HTML: "<b>body</b>"},
		Count: 2, Title: "initial", Details: v2ex.Details{
			Views: 9, Upvotes: &votes, Appendices: []v2ex.Post{{HTML: "appendix"}, {HTML: "second"}},
		},
	}
	save(1, first, s.StartRequest())
	partial := v2ex.Topic{Post: v2ex.Post{ID: 42, Created: 1}, Count: 2, Title: "changed"}
	partial.Details.Missing.Views = true
	partial.Details.Missing.Upvotes = true
	save(2, partial, s.StartRequest())
	got := read()
	if got.Title != "changed" || got.HTML != first.HTML || len(got.Details.Appendices) != 2 ||
		got.Details.Views != 9 || got.Details.Upvotes == nil || *got.Details.Upvotes != 5 {
		t.Fatal("partial update lost cached fields", got)
	}
	late := s.StartRequest()
	zero := 0
	partial.Content = "new plain text"
	partial.Details = v2ex.Details{Upvotes: &zero, Appendices: []v2ex.Post{{HTML: "edited appendix"}}}
	save(2, partial, s.StartRequest())
	save(1, first, late)
	got = read()
	if got.Title != "changed" || got.Content != partial.Content || got.HTML != "" ||
		got.Details.Views != 0 || got.Details.Upvotes == nil || *got.Details.Upvotes != 0 ||
		len(got.Details.Appendices) != 2 || got.Details.Appendices[0].HTML != "edited appendix" || got.Details.Appendices[1].HTML != "second" {
		t.Fatal("late response overwrote new fields", got)
	}
}

func TestFormerLastPageCoverage(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	ctx := t.Context()
	// Two replies per page. Floor three was the last until floors four
	// and five arrived, turning page two into a middle page.
	page := func(n, count int) v2ex.Thread {
		first := 2*n - 1
		return v2ex.Thread{
			Page: n, Pages: (count + 1) / 2, First: first,
			Topic:   v2ex.Topic{Post: v2ex.Post{ID: 42, Created: 1}, Count: count},
			Replies: []v2ex.Reply{{TopicID: 42, Post: v2ex.Post{ID: int64(first)}}},
		}
	}
	late := s.StartRequest()
	if err := s.Save(ctx, page(3, 5), s.StartRequest()); err != nil {
		t.Fatal(err)
	}
	short := page(2, 3)
	if gap, ok := errors.AsType[*PageGap](s.Save(ctx, short, late)); !ok || gap.Count != 5 {
		t.Fatal("missing gap signal", gap)
	}
	if got, err := s.Read(ctx, 42, 2); err != nil || got.Page != 0 {
		t.Fatal("published partial data before retry", got, err)
	}
	if err := s.KeepFallback(ctx, short, time.Minute); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Read(ctx, 42, 2); err != nil || !got.Incomplete || len(got.Replies) != 1 || got.Topic.Count != 5 {
		t.Fatal("incorrect fallback", got, err)
	}
	full := page(2, 5)
	full.Replies = append(full.Replies, v2ex.Reply{TopicID: 42, Post: v2ex.Post{ID: 4}})
	if err := s.Save(ctx, full, s.StartRequest()); err != nil {
		t.Fatal(err)
	}
	if err := s.KeepFallback(ctx, short, time.Minute); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Read(ctx, 42, 2); err != nil || got.Incomplete || len(got.Replies) != 2 {
		t.Fatal("fallback replaced complete data", got, err)
	}
}

func TestRetryRespectsNewEvidence(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	ctx := t.Context()
	first := v2ex.Thread{Page: 1, Pages: 1, First: 1, Topic: v2ex.Topic{Post: v2ex.Post{ID: 42, Created: 1}, Count: 1}, Replies: []v2ex.Reply{{TopicID: 42, Post: v2ex.Post{ID: 1}}}}
	if err := s.Save(ctx, first, s.StartRequest()); err != nil {
		t.Fatal(err)
	}
	earlier := s.StartRequest()
	second := first
	second.Topic.Count = 2
	second.Page, second.Pages, second.First = 2, 2, 2
	second.Replies = []v2ex.Reply{{TopicID: 42, Post: v2ex.Post{ID: 2}}}
	if err := s.Save(ctx, second, s.StartRequest()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		delay time.Duration
		count int
	}{{time.Minute, 1}, {MissingRetry, 2}} {
		if err := s.DeferRetry(ctx, 42, 1, tc.delay, earlier, tc.count); err != nil {
			t.Fatal(err)
		}
		if got, err := s.Read(ctx, 42, 1); err != nil || got.Expires != 0 {
			t.Fatal("older failure suppressed a newer update", got, err)
		}
	}
}

func TestConcurrentArchiveSnapshots(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "cache.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if n := s.writer.Stats().MaxOpenConnections; n != 1 {
		t.Fatalf("writer connection limit = %d, want 1", n)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	thread := v2ex.Thread{Page: 1, Pages: 1, First: 1, Topic: v2ex.Topic{Post: v2ex.Post{ID: 42, Created: 1}}}
	if err := s.Save(ctx, thread, s.StartRequest()); err != nil {
		t.Fatal(err)
	}

	// Keep one snapshot open across the commit while other reads use the pool.
	snapshot, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = snapshot.Rollback() }()
	checkSnapshot := func() {
		t.Helper()
		var expires int64
		if err := snapshot.QueryRowContext(ctx, "SELECT expires FROM cached_pages").Scan(&expires); err != nil || expires == 0 {
			t.Fatal("lost original snapshot", expires, err)
		}
	}
	checkSnapshot()
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, "UPDATE cached_pages SET expires=0"); err != nil {
		t.Fatal(err)
	}
	if p, err := s.Read(ctx, 42, 1); err != nil || !p.Fresh() {
		t.Fatal("read during write", p, err)
	}
	if page, err := s.FirstCachedPage(ctx, 42); err != nil || page != 1 {
		t.Fatal("first cached page during write", page, err)
	}
	if changed, err := s.Superseded(ctx, 42, 1, 0); err != nil || !changed {
		t.Fatal("confirmation during write", changed, err)
	}
	if _, err := s.TopicList(ctx, 1); err != nil {
		t.Fatal("list during write", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	checkSnapshot()
	if p, err := s.Read(ctx, 42, 1); err != nil || p.Page != 1 || p.Expires != 0 {
		t.Fatal("read after commit", p, err)
	}
}

func TestConnectionSettingsSurviveReconnect(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "cache.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	for _, tc := range []struct {
		db        *sql.DB
		queryOnly int
	}{{s.writer, 0}, {s.reader, 1}} {
		tc.db.SetMaxIdleConns(0)
		for pragma, want := range map[string]int{"foreign_keys": 1, "busy_timeout": 5000, "query_only": tc.queryOnly} {
			var got int
			if err := tc.db.QueryRow("PRAGMA " + pragma).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Errorf("%s after reconnect = %d, want %d", pragma, got, want)
			}
		}
	}
}
