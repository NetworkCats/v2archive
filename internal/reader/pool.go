// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package reader

import (
	"context"
	"errors"
	"sync"
	"time"

	"v2archive/internal/v2ex"
)

type pageKey struct {
	id     int64 // Zero denotes a node list.
	number int
}

type flight struct {
	list    v2ex.TopicList
	done    chan struct{}
	err     error
	readers int
	cancel  context.CancelFunc
}

type pool struct {
	mu     sync.Mutex
	active map[pageKey]*flight
	slots  chan struct{}
}

// ErrBusy indicates that the queue for distinct pages is full.
var ErrBusy = errors.New("all V2EX request slots are busy")

func newPool(workers int) *pool {
	return &pool{active: make(map[pageKey]*flight), slots: make(chan struct{}, workers)}
}

func (p *pool) run(ctx context.Context, key pageKey, fetch func(context.Context) error) error {
	_, err := p.do(ctx, key, func(work context.Context, _ *flight) error { return fetch(work) })
	return err
}

// Only the leader consumes a slot. Waiters share the list snapshot even
// if another page changes the node offsets before they resume.
func (p *pool) do(ctx context.Context, key pageKey, fetch func(context.Context, *flight) error) (*flight, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p.mu.Lock()
	if f := p.active[key]; f != nil {
		f.readers++
		p.mu.Unlock()
		select {
		case <-ctx.Done():
			p.leave(key, f)
			return nil, ctx.Err()
		case <-f.done:
			return f, f.err
		}
	}
	if len(p.active) >= cap(p.slots)*4 {
		p.mu.Unlock()
		return nil, ErrBusy
	}
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), 40*time.Second)
	f := &flight{done: make(chan struct{}), readers: 1, cancel: cancel}
	p.active[key] = f
	p.mu.Unlock()
	// Keep the shared request alive while any visitor is waiting for it.
	stop := context.AfterFunc(ctx, func() { p.leave(key, f) })
	defer func() {
		stop()
		cancel()
		p.mu.Lock()
		if p.active[key] == f {
			delete(p.active, key)
		}
		close(f.done)
		p.mu.Unlock()
	}()
	select {
	case p.slots <- struct{}{}:
		defer func() { <-p.slots }()
		f.err = fetch(work, f)
	case <-work.Done():
		f.err = work.Err()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return f, f.err
}

func (p *pool) leave(key pageKey, f *flight) {
	p.mu.Lock()
	defer p.mu.Unlock()
	f.readers--
	if f.readers == 0 && p.active[key] == f {
		delete(p.active, key)
		f.cancel()
	}
}
