// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package limit

import (
	"net/netip"
	"testing"
	"time"
)

func TestVisitors(t *testing.T) {
	for _, tc := range []struct{ addr, shared, independent string }{
		{"2001:db8::1", "2001:db8::abcd", "2001:db8:0:1::1"},
		{"192.0.2.1", "::ffff:192.0.2.1", "192.0.2.2"},
	} {
		t.Run(tc.addr, func(t *testing.T) {
			var v Visitors
			now := time.Unix(2000000000, 0)
			a := netip.MustParseAddr(tc.addr)
			for i := range 30 {
				if wait := v.Take(a, now.Add(time.Duration(i)*time.Millisecond)); wait != 0 {
					t.Fatal(wait)
				}
			}
			if wait := v.Take(netip.MustParseAddr(tc.shared), now.Add(5*time.Second)); wait != 55*time.Second {
				t.Fatal(wait)
			}
			if wait := v.Take(netip.MustParseAddr(tc.independent), now); wait != 0 {
				t.Fatal(wait)
			}
			for i := range 70 {
				if wait := v.Take(a, now.Add(time.Duration(i/10+1)*time.Minute+time.Second)); wait != 0 {
					t.Fatalf("attempt %d: %s", i, wait)
				}
			}
			if wait := v.Take(a, now.Add(8*time.Minute)); wait != 52*time.Minute {
				t.Fatal(wait)
			}
			if wait := v.Take(a, now.Add(time.Hour)); wait != 0 {
				t.Fatal(wait)
			}
			if len(v.windows) != 1 {
				t.Fatal("idle prefixes were not removed")
			}
		})
	}
}
