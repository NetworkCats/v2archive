// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package reader

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestPoolLimitsAndCoalesces(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPool(2)
		started := make(chan struct{}, 5)
		release := make(chan struct{})
		for _, key := range []pageKey{{42, 1}, {42, 1}, {42, 2}, {43, 1}, {0, 1}} {
			go func() {
				err := p.run(t.Context(), key, func(context.Context) error { started <- struct{}{}; <-release; return nil })
				if err != nil {
					t.Error(err)
				}
			}()
		}
		synctest.Wait()
		if len(started) != 2 {
			t.Error("concurrency limit", len(started))
		}
		close(release)
		synctest.Wait()
		if len(started) != 4 {
			t.Error("duplicate page requested", len(started))
		}
	})
}

func TestSharedRequestCancellation(t *testing.T) {
	for _, cancelBoth := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			p := newPool(1)
			first, leaveFirst := context.WithCancel(t.Context())
			second, leaveSecond := context.WithCancel(t.Context())
			defer leaveFirst()
			defer leaveSecond()
			upstream := make(chan error, 2)
			run := func(ctx context.Context) error {
				return p.run(ctx, pageKey{42, 1}, func(work context.Context) error {
					select {
					case <-time.After(time.Second):
					case <-work.Done():
					}
					upstream <- work.Err()
					return work.Err()
				})
			}
			go func() { _ = run(first) }()
			synctest.Wait()
			done := make(chan error, 1)
			go func() { done <- run(second) }()
			synctest.Wait()
			leaveFirst()
			synctest.Wait()
			var want error
			if cancelBoth {
				leaveSecond()
				want = context.Canceled
			}
			if got := <-done; !errors.Is(got, want) {
				t.Errorf("second reader: got %v, want %v", got, want)
			}
			if got := <-upstream; !errors.Is(got, want) || len(upstream) != 0 {
				t.Errorf("shared fetch: got %v, want %v, extra calls %d", got, want, len(upstream))
			}
		})
	}
}

func TestFullPoolAdmitsWaitersAndReleasesCanceledJobs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPool(1)
		release := make(chan struct{})
		started := make(chan pageKey, 5)
		run := func(ctx context.Context, key pageKey) <-chan error {
			done := make(chan error, 1)
			go func() {
				done <- p.run(ctx, key, func(context.Context) error {
					started <- key
					<-release
					return nil
				})
			}()
			return done
		}
		ctx := t.Context()
		first := pageKey{42, 1}
		jobs := []<-chan error{run(ctx, first)}
		<-started
		for n := 2; n <= 3; n++ {
			jobs = append(jobs, run(ctx, pageKey{42, n}))
		}
		queued, cancel := context.WithCancel(ctx)
		defer cancel()
		canceled := run(queued, pageKey{42, 4})
		synctest.Wait()
		if err := <-run(ctx, pageKey{42, 5}); !errors.Is(err, ErrBusy) {
			t.Errorf("overflow request: %v", err)
		}
		jobs = append(jobs, run(ctx, first))
		synctest.Wait()
		cancel()
		if err := <-canceled; !errors.Is(err, context.Canceled) {
			t.Errorf("queued request: %v", err)
		}
		jobs = append(jobs, run(ctx, pageKey{42, 5}))
		synctest.Wait()
		close(release)
		for _, done := range jobs {
			if err := <-done; err != nil {
				t.Error(err)
			}
		}
		if len(started) != 3 {
			t.Errorf("got %d extra fetches, want 3", len(started))
		}
	})
}
