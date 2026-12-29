// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package limit

import (
	"errors"
	"net/http"
	"strconv"
	"testing"
	"time"
)

func TestQuota(t *testing.T) {
	now := time.Unix(1900000000, 0).UTC()
	reset := now.Add(10 * time.Minute)
	for _, tt := range []struct {
		retry string
		wait  time.Duration
	}{
		{"12", 12 * time.Second}, {now.Add(time.Minute).Format(http.TimeFormat), time.Minute}, {"", 10 * time.Minute},
	} {
		var q Budget
		h := http.Header{}
		h.Set("Retry-After", tt.retry)
		h.Set("X-Rate-Limit-Reset", strconv.FormatInt(reset.Unix(), 10))
		var rate *RateLimit
		if !errors.As(q.Observe(now, 429, h), &rate) || rate.Wait != tt.wait {
			t.Fatalf("retry %q: %v", tt.retry, rate)
		}
		if q.Check(now.Add(tt.wait-time.Millisecond), true) == nil || q.Check(now.Add(tt.wait), true) != nil {
			t.Fatal("wrong expiry")
		}
	}
	var q Budget
	h := http.Header{}
	h.Set("X-Rate-Limit-Remaining", "1")
	h.Set("X-Rate-Limit-Reset", strconv.FormatInt(reset.Unix(), 10))
	if q.Observe(now, 200, h) != nil || q.Check(now, true) != nil || q.Check(now, true) == nil {
		t.Fatal("remaining not enforced")
	}
	if q.Check(reset, false) != nil {
		t.Fatal("reset ignored")
	}
	h.Set("X-Rate-Limit-Remaining", "0")
	h.Set("X-Rate-Limit-Reset", strconv.FormatInt(reset.Add(time.Minute).Unix(), 10))
	if q.Observe(reset, 200, h) != nil || q.Check(reset, false) == nil {
		t.Fatal("zero remaining ignored")
	}
}
