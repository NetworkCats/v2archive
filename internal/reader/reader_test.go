// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package reader

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"v2archive/internal/archive"
	"v2archive/internal/v2ex"
)

type stubSource struct {
	calls int
	err   error
}

func (s *stubSource) Fetch(_ context.Context, id int64, number int) (v2ex.Thread, error) {
	s.calls++
	return v2ex.Thread{
		Page: number, Pages: 1, First: 1,
		Topic: v2ex.Topic{Post: v2ex.Post{ID: id, Created: time.Now().Unix()}},
	}, s.err
}

func (s *stubSource) List(_ context.Context, number int) (v2ex.TopicList, error) {
	s.calls++
	return v2ex.TopicList{Page: number, Pages: 1, Total: 1}, s.err
}

func TestRefreshRechecksCacheAfterWaitingForWorker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store, err := archive.Open(":memory:")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = store.Close() }()
		src := &stubSource{}
		r := New(store, src, 1)
		ctx := t.Context()

		// Occupy the only worker until another writer has filled both caches.
		r.fetches.slots <- struct{}{}
		go func() {
			if p, err := r.RefreshTopic(ctx, 42, 1); err != nil || !p.Fresh() || p.Topic.Title != "cached" {
				t.Error(p, err)
			}
		}()
		go func() {
			if l, err := r.RefreshList(ctx, 1); err != nil || l.Total != 17 {
				t.Error(l, err)
			}
		}()
		synctest.Wait()
		thread := v2ex.Thread{Page: 1, Pages: 1, First: 1, Topic: v2ex.Topic{Post: v2ex.Post{ID: 42, Created: 1}, Title: "cached"}}
		if err := store.Save(ctx, thread, store.StartRequest()); err != nil {
			t.Fatal(err)
		}
		if err := store.CacheTopicList(ctx, v2ex.TopicList{Page: 1, Total: 17}, store.StartRequest()); err != nil {
			t.Fatal(err)
		}
		<-r.fetches.slots
		synctest.Wait()
		if src.calls != 0 {
			t.Fatalf("queued refreshes made %d redundant fetches", src.calls)
		}
	})
}

func TestMissingPageExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store, err := archive.Open(":memory:")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = store.Close() }()
		src := &stubSource{err: v2ex.ErrMissing}
		r := New(store, src, 1)
		for range 2 {
			if _, err := r.RefreshTopic(t.Context(), 42, 1); !errors.Is(err, v2ex.ErrMissing) {
				t.Fatal(err)
			}
		}
		time.Sleep(5 * time.Minute)
		src.err = nil
		p, err := r.RefreshTopic(t.Context(), 42, 1)
		if err != nil || !p.Fresh() || src.calls != 2 {
			t.Fatal(p, err, src.calls)
		}
	})
}

func TestCacheWriteErrors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache.db")
	store, err := archive.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = archive.Open("file:" + path + "?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	src := &stubSource{}
	r := New(store, src, 1)
	if _, err := r.RefreshTopic(t.Context(), 42, 1); !errors.Is(err, ErrCache) {
		t.Errorf("topic write: %v", err)
	}
	if _, err := r.RefreshList(t.Context(), 1); !errors.Is(err, ErrCache) {
		t.Errorf("list write: %v", err)
	}
	if src.calls != 2 {
		t.Fatalf("expected both reads to reach the source, got %d", src.calls)
	}
}
