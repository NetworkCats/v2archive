// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package reader

import (
	"context"
	"errors"
	"time"

	"go.uber.org/zap"

	"v2archive/internal/archive"
	"v2archive/internal/v2ex"
)

// CachedTopic returns a zero page on a miss, or v2ex.ErrMissing for a recent
// upstream 404 that no later topic or list observation has contradicted.
func (r *Reader) CachedTopic(ctx context.Context, id int64, number int) (archive.Page, error) {
	p, err := r.store.Read(ctx, id, number)
	if err != nil || p.Page != 0 {
		return p, cacheError(err)
	}
	missID, ok := r.missing.Get(pageKey{id, number})
	if !ok {
		return p, nil
	}
	changed, err := r.store.Superseded(ctx, id, number, missID)
	if err != nil {
		return p, cacheError(err)
	}
	if !changed {
		return p, v2ex.ErrMissing
	}
	return p, nil
}

// FirstCachedPage finds a readable alternative when a requested page is gone.
func (r *Reader) FirstCachedPage(ctx context.Context, id int64) (int, error) {
	number, err := r.store.FirstCachedPage(ctx, id)
	return number, cacheError(err)
}

// RefreshTopic rechecks freshness inside the shared job. Each reader then
// reads the latest committed page, since another page may have confirmed a
// shrink while it waited. A stale copy remains usable on fetch failure.
func (r *Reader) RefreshTopic(ctx context.Context, id int64, number int) (archive.Page, error) {
	key := pageKey{id, number}
	fetchErr := r.fetches.run(ctx, key, func(ctx context.Context) error {
		prev, err := r.CachedTopic(ctx, id, number)
		if err != nil || prev.Fresh() {
			return err
		}
		return r.updateTopic(ctx, key, prev)
	})
	if err := ctx.Err(); err != nil {
		return archive.Page{}, err
	}
	p, err := r.store.Read(ctx, id, number)
	if err != nil {
		return p, cacheError(err)
	}
	if p.Page != 0 {
		return p, nil
	}
	if fetchErr != nil {
		return p, fetchErr
	}
	return p, v2ex.ErrMissing
}

func (r *Reader) updateTopic(ctx context.Context, key pageKey, prev archive.Page) error {
	requestID := r.store.StartRequest()
	t, err := r.source.Fetch(ctx, key.id, key.number)
	if err == nil {
		err = r.saveTopic(ctx, t, requestID)
	}
	gap, retry := errors.AsType[*archive.PageGap](err)
	if retry && ctx.Err() == nil {
		t, requestID, err = r.retryGap(ctx, key, t, requestID, gap.Count)
	}
	if err == nil {
		return nil
	}
	if prev.Page == 0 && !retry {
		if errors.Is(err, v2ex.ErrMissing) {
			r.missing.Put(key, r.store.Observe())
		}
		return err
	}
	// Only the local write gets a new deadline after a fetch times out.
	if errors.Is(ctx.Err(), context.Canceled) {
		return ctx.Err()
	}
	// The shared refresh hides this failure from all callers with a fallback.
	if errors.Is(err, v2ex.ErrIncomplete) {
		fields := v2ex.FetchFields(key.id, key.number, err)
		zap.L().Warn("V2EX refresh incomplete", append(fields, zap.Bool("cache_fallback", true))...)
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	delay := time.Minute
	if errors.Is(err, v2ex.ErrMissing) {
		delay = archive.MissingRetry
	}
	count := prev.Topic.Count
	if retry {
		count = gap.Count
		if prev.Page == 0 || prev.First == t.First && len(prev.Replies) < len(t.Replies) {
			return cacheError(r.store.KeepFallback(writeCtx, t, delay))
		}
	}
	return cacheError(r.store.DeferRetry(writeCtx, key.id, key.number, delay, requestID, count))
}

// retryGap shares the original slot and deadline. A retry with an older
// count can fill floors but cannot retract the page that exposed the gap.
func (r *Reader) retryGap(ctx context.Context, key pageKey, original v2ex.Thread, requestID int64, count int) (v2ex.Thread, int64, error) {
	retryID := r.store.StartRequest()
	fresh, err := r.source.Fetch(ctx, key.id, key.number)
	if err != nil {
		return original, retryID, err
	}
	order := retryID
	if fresh.Topic.Count < count {
		order = requestID
	}
	err = r.saveTopic(ctx, fresh, order)
	if _, short := errors.AsType[*archive.PageGap](err); short && fresh.First == original.First && len(fresh.Replies) > len(original.Replies) {
		return fresh, retryID, err
	}
	return original, retryID, err
}

// Incomplete data and page gaps are recoverable upstream conditions.
func (r *Reader) saveTopic(ctx context.Context, t v2ex.Thread, requestID int64) error {
	err := r.store.Save(ctx, t, requestID)
	if _, gap := errors.AsType[*archive.PageGap](err); gap || errors.Is(err, v2ex.ErrIncomplete) {
		return err
	}
	return cacheError(err)
}
