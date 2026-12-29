// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package ttlcache provides a bounded, in-memory cache with fixed lifetimes.
package ttlcache

import (
	"container/list"
	"sync"
	"time"
)

// Cache is safe for concurrent use. Entries share a fixed TTL, so insertion order is also expiry order.
// One timer per cache handles idle expiry, even under frequent eviction.
type Cache[K comparable, V any] struct {
	mu          sync.Mutex
	ttl         time.Duration
	capacity    int
	items       map[K]entry[V]
	order       list.List
	timerActive bool
}

type entry[V any] struct {
	value   V
	until   time.Time
	element *list.Element
}

// New creates a cache that evicts the oldest entry at capacity.
func New[K comparable, V any](ttl time.Duration, capacity int) *Cache[K, V] {
	if capacity < 1 || ttl <= 0 {
		panic("ttlcache: capacity and TTL must be positive")
	}
	return &Cache[K, V]{ttl: ttl, capacity: capacity, items: make(map[K]entry[V])}
}

// Get returns a live entry without extending its lifetime.
func (c *Cache[K, V]) Get(key K) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.items[key]
	if !ok || !time.Now().Before(e.until) {
		var zero V
		return zero, false
	}
	return e.value, true
}

// Take returns and removes a live entry in a single operation.
func (c *Cache[K, V]) Take(key K) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.items[key]
	if ok {
		c.order.Remove(e.element)
		delete(c.items, key)
		if time.Now().Before(e.until) {
			return e.value, true
		}
	}
	var zero V
	return zero, false
}

// Put stores a value and starts a new lifetime for the key.
func (c *Cache[K, V]) Put(key K, value V) {
	c.mu.Lock()
	defer c.mu.Unlock()
	until := time.Now().Add(c.ttl)
	if !c.timerActive {
		c.timerActive = true
		time.AfterFunc(c.ttl, c.expire)
	}
	if old, ok := c.items[key]; ok {
		c.order.Remove(old.element)
	} else if len(c.items) == c.capacity {
		c.removeFirst()
	}
	c.items[key] = entry[V]{value: value, until: until, element: c.order.PushBack(key)}
}

func (c *Cache[K, V]) expire() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for c.order.Len() > 0 {
		first := c.order.Front().Value.(K)
		if wait := time.Until(c.items[first].until); wait > 0 {
			time.AfterFunc(wait, c.expire)
			return
		}
		c.removeFirst()
	}
	c.timerActive = false
}

// removeFirst requires the lock and a non-empty cache.
func (c *Cache[K, V]) removeFirst() {
	delete(c.items, c.order.Remove(c.order.Front()).(K))
}
