// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package limit limits visitor actions and tracks upstream cooldowns.
package limit

import (
	"net/netip"
	"sync"
	"time"
)

type Window []time.Time

func (w *Window) Trim(now time.Time) {
	for len(*w) > 0 && !(*w)[0].After(now.Add(-time.Hour)) {
		*w = (*w)[1:]
	}
}

func (w Window) Retry(now time.Time, n int, period time.Duration) time.Duration {
	if len(w) < n {
		return 0
	}
	return max(0, w[len(w)-n].Add(period).Sub(now))
}

type Visitors struct {
	mu        sync.Mutex
	windows   map[netip.Prefix]Window
	nextSweep time.Time
}

func (v *Visitors) Take(addr netip.Addr, now time.Time) time.Duration {
	return v.TakeWithLimits(addr, now, 30, 100)
}

func (v *Visitors) TakeWithLimits(addr netip.Addr, now time.Time, perMinute, perHour int) time.Duration {
	addr = addr.Unmap()
	bits := 32
	if addr.Is6() {
		bits = 64
	}
	key := netip.PrefixFrom(addr, bits).Masked()
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.windows == nil {
		v.windows = make(map[netip.Prefix]Window)
	}
	if !now.Before(v.nextSweep) {
		for ip, w := range v.windows {
			if !w[len(w)-1].After(now.Add(-time.Hour)) {
				delete(v.windows, ip)
			}
		}
		v.nextSweep = now.Add(time.Minute)
	}
	w := v.windows[key]
	w.Trim(now)
	if wait := max(w.Retry(now, perMinute, time.Minute), w.Retry(now, perHour, time.Hour)); wait > 0 {
		return wait
	}
	v.windows[key] = append(w, now)
	return 0
}
