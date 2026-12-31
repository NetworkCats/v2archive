// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package archive

import (
	"testing"
	"time"

	"v2archive/internal/v2ex"
)

func TestTopicActivityHours(t *testing.T) {
	// November 2, 2026 is a Monday. Use UTC to simulate the container clock.
	ages := [...]time.Duration{0, time.Hour, 6 * time.Hour, 24 * time.Hour, 3 * 24 * time.Hour}
	for _, tc := range []struct {
		day, hour, minute int
		want              [5]int
	}{
		{2, 4, 0, [5]int{10, 15, 30, 45, 90}},
		{2, 8, 0, [5]int{7, 10, 20, 30, 60}},
		{2, 9, 0, [5]int{3, 5, 10, 15, 30}},
		{2, 12, 0, [5]int{5, 8, 15, 20, 45}},
		{2, 13, 0, [5]int{5, 8, 15, 20, 45}},
		{2, 14, 0, [5]int{3, 5, 10, 15, 30}},
		{6, 17, 0, [5]int{3, 5, 10, 15, 30}},
		{6, 18, 0, [5]int{5, 8, 15, 20, 45}},
		{6, 19, 0, [5]int{7, 10, 20, 30, 60}},
		{7, 8, 0, [5]int{10, 15, 30, 45, 90}},
		{7, 9, 0, [5]int{7, 10, 20, 30, 60}},
		{8, 14, 0, [5]int{7, 10, 20, 30, 60}},
		{2, 7, 59, [5]int{8, 11, 21, 31, 61}},
		{2, 8, 59, [5]int{4, 6, 11, 16, 31}},
		{2, 13, 59, [5]int{4, 6, 11, 16, 31}},
		{6, 17, 59, [5]int{3, 5, 10, 15, 30}},
	} {
		now := time.Date(2026, 11, tc.day, tc.hour, tc.minute, 0, 0, time.FixedZone("test", 8*3600)).UTC()
		for i, age := range ages {
			thread := v2ex.Thread{Page: 1, Pages: 1}
			thread.Topic.Created = now.Add(-age).Unix()
			want := time.Duration(tc.want[i]) * time.Minute
			if got := topicTTL(now, thread); got != want {
				t.Errorf("%s age=%v: got %v, want %v", now, age, got, want)
			}
		}
	}
}

func TestTopicActivityByPage(t *testing.T) {
	const day = 24 * time.Hour
	now := time.Date(2026, 11, 2, 10, 0, 0, 0, beijing)
	for _, tc := range []struct {
		name    string
		age     time.Duration
		page    int
		replies []time.Duration
		want    time.Duration
	}{
		{"recent reply", 10 * day, 1, []time.Duration{time.Minute}, 5 * time.Minute},
		{"revived tail", 400 * day, 3, []time.Duration{30 * time.Minute}, 15 * time.Minute},
		{"cooling down", 400 * day, 3, []time.Duration{6 * time.Hour}, 30 * time.Minute},
		{"yesterday", 400 * day, 3, []time.Duration{day}, 2 * time.Hour},
		{"quiet again", 400 * day, 3, []time.Duration{7 * day}, 30 * day},
		{"interior page", time.Hour, 2, []time.Duration{time.Minute}, 6 * time.Hour},
		{"burst", time.Hour, 3, []time.Duration{time.Minute, 9 * time.Minute, 5 * time.Minute}, 3 * time.Minute},
		{"outside burst window", time.Hour, 3, []time.Duration{time.Minute, 10 * time.Minute, 5 * time.Minute}, 5 * time.Minute},
		{"future timestamps", 60 * day, 1, []time.Duration{-time.Minute}, 12 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			thread := v2ex.Thread{Page: tc.page, Pages: 3}
			thread.Topic.Created = now.Add(-tc.age).Unix()
			for _, age := range tc.replies {
				thread.Replies = append(thread.Replies, v2ex.Reply{Post: v2ex.Post{Created: now.Add(-age).Unix()}})
			}
			if got := topicTTL(now, thread); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestNightTopicExpiry(t *testing.T) {
	now := time.Date(2026, 11, 2, 4, 0, 0, 0, beijing)
	thread := v2ex.Thread{Page: 1, Pages: 1}
	thread.Topic.Created = now.Add(-48 * time.Hour).Unix()
	if got := topicTTL(now, thread); got != 45*time.Minute {
		t.Fatal("quiet night", got)
	}
	for i := range 3 {
		thread.Replies = append(thread.Replies, v2ex.Reply{Post: v2ex.Post{Created: now.Add(-time.Duration(i) * time.Minute).Unix()}})
	}
	if got := topicTTL(now, thread); got != 10*time.Minute {
		t.Fatal("night burst", got)
	}
}
