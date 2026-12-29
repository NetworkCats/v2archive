// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package reader coordinates cached and on-demand reads of V2EX pages.
// Cached lookups never contact the source. Callers can authorize a refresh
// after a miss without holding a database transaction or a worker slot.
package reader

import (
	"context"
	"errors"
	"fmt"
	"time"

	"v2archive/internal/archive"
	"v2archive/internal/ttlcache"
	"v2archive/internal/v2ex"
)

const (
	DefaultWorkers = 4
	MaxWorkers     = 16
)

// Source reads one page at a time and must support concurrent requests.
type Source interface {
	Fetch(context.Context, int64, int) (v2ex.Thread, error)
	List(context.Context, int) (v2ex.TopicList, error)
}

// Reader shares one worker pool across topic and list requests.
type Reader struct {
	store   *archive.Store
	source  Source
	fetches *pool
	missing *ttlcache.Cache[pageKey, int64]
}

// New uses DefaultWorkers when workers is zero. The caller owns the store.
func New(store *archive.Store, source Source, workers int) *Reader {
	if workers == 0 {
		workers = DefaultWorkers
	}
	if workers < 1 || workers > MaxWorkers {
		panic("reader: invalid worker count")
	}
	return &Reader{
		store:   store,
		source:  source,
		fetches: newPool(workers),
		missing: ttlcache.New[pageKey, int64](5*time.Minute, 4096),
	}
}

// ErrCache distinguishes local storage failures from upstream failures.
var ErrCache = errors.New("archive operation failed")

func cacheError(err error) error {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrCache, err)
}

// CachedList returns a zero page if the list is absent or expired.
func (r *Reader) CachedList(ctx context.Context, number int) (v2ex.TopicList, error) {
	list, err := r.store.TopicList(ctx, number)
	return list, cacheError(err)
}

// RefreshList shares the fetched snapshot even if newer offsets prevent
// the archive from publishing it for future requests.
func (r *Reader) RefreshList(ctx context.Context, number int) (v2ex.TopicList, error) {
	f, err := r.fetches.do(ctx, pageKey{number: number}, func(ctx context.Context, f *flight) error {
		cached, err := r.CachedList(ctx, number)
		if err != nil || cached.Page != 0 {
			f.list = cached
			return err
		}
		requestID := r.store.StartRequest()
		f.list, err = r.source.List(ctx, number)
		if err != nil {
			return err
		}
		return cacheError(r.store.CacheTopicList(ctx, f.list, requestID))
	})
	if err != nil {
		return v2ex.TopicList{}, err
	}
	return f.list, nil
}
