// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package ttlcache

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestCacheExpiryAndEviction(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := New[string, int](time.Minute, 2)
		check := func(key string, want int) {
			t.Helper()
			if got, ok := c.Get(key); got != want || ok != (want != 0) {
				t.Fatalf("get(%q) = %d, %t, want %d", key, got, ok, want)
			}
		}

		c.Put("a", 1)
		c.Put("b", 2)
		time.Sleep(10 * time.Second)
		c.Put("a", 3)
		check("b", 2)
		c.Put("c", 4)
		check("b", 0)
		time.Sleep(50 * time.Second)
		synctest.Wait()
		check("a", 3)
		check("c", 4)

		time.Sleep(10 * time.Second)
		synctest.Wait()
		if len(c.items) != 0 || c.order.Len() != 0 {
			t.Fatal("idle cache retained expired entries")
		}
		c.Put("d", 5)
		check("d", 5)
		time.Sleep(time.Minute)
		check("d", 0)
	})
}

func TestCacheTake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := New[int, string](30*time.Second, 2)
		c.Put(1, "first")
		if got, ok := c.Take(1); !ok || got != "first" {
			t.Fatal("lost pending redirect")
		}
		if _, ok := c.Take(1); ok {
			t.Fatal("reused consumed redirect")
		}
		time.Sleep(time.Second)
		c.Put(2, "second")
		time.Sleep(29 * time.Second)
		if _, ok := c.Get(2); !ok {
			t.Fatal("old timer removed the next redirect too soon")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if _, ok := c.Take(2); ok || len(c.items) != 0 || c.timerActive {
			t.Fatal("expired redirect or idle timer was retained")
		}
	})
}
