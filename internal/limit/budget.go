// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package limit

import (
	"net/http"
	"strconv"
	"sync"
	"time"
)

// RateLimit is shared across the instance, including requests from different IPs.
type RateLimit struct{ Wait time.Duration }

func (*RateLimit) Error() string { return "upstream rate limit" }

// Budget tracks the cooldown and reported quota for one upstream.
type Budget struct {
	Fallback        time.Duration
	IgnoreRemaining bool // Only HTTP 429 can start an upstream cooldown.
	mu              sync.Mutex
	blockedUntil    time.Time
	reset           time.Time
	remaining       int
}

func (q *Budget) Check(now time.Time, take bool) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	wait := q.blockedUntil.Sub(now)
	if q.remaining <= 0 && q.reset.After(now) {
		wait = max(wait, q.reset.Sub(now))
	}
	if wait > 0 {
		return &RateLimit{wait}
	}
	if take && q.reset.After(now) {
		q.remaining--
	}
	return nil
}

func (q *Budget) Observe(now time.Time, status int, h http.Header) error {
	if q.IgnoreRemaining && status != http.StatusTooManyRequests {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	header := func(field string) string {
		if value := h.Get("X-Rate-Limit-" + field); value != "" {
			return value
		}
		return h.Get("X-RateLimit-" + field)
	}
	reset, _ := strconv.ParseInt(header("Reset"), 10, 64)
	until := time.Unix(reset, 0)
	if !until.After(now) {
		fallback := q.Fallback
		if fallback <= 0 {
			fallback = time.Hour
		}
		until = now.Add(fallback)
		if seconds, err := strconv.ParseUint(h.Get("RateLimit-Reset"), 10, 32); err == nil {
			until = now.Add(time.Duration(max(1, seconds)) * time.Second)
		}
	}
	if status == http.StatusTooManyRequests {
		retry := h.Get("Retry-After")
		if seconds, err := strconv.ParseUint(retry, 10, 32); err == nil {
			until = now.Add(time.Duration(max(1, seconds)) * time.Second)
		} else if date, err := http.ParseTime(retry); err == nil && date.After(now) {
			until = date
		}
		// Retry-After is authoritative even if the reset header disagrees.
		// Concurrent 429 responses must not shorten an existing cooldown.
		if q.blockedUntil.After(until) {
			until = q.blockedUntil
		}
		q.blockedUntil = until
		q.reset = time.Time{}
		return &RateLimit{until.Sub(now)}
	}
	remaining := header("Remaining")
	if remaining == "" {
		remaining = h.Get("RateLimit-Remaining")
	}
	n, err := strconv.Atoi(remaining)
	if err != nil || n < 0 {
		return nil
	}
	if ceiling, err := strconv.Atoi(header("Limit")); err == nil && ceiling > 0 {
		n = min(n, ceiling)
	}
	// A CDN cache hit can return older headers. Never increase a live budget.
	if q.reset.After(now) {
		n = min(n, q.remaining)
		if q.reset.Before(until) && n > 0 {
			until = q.reset
		}
	}
	q.remaining = n
	q.reset = until
	return nil
}
