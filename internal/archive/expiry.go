// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package archive

import (
	"time"

	"v2archive/internal/v2ex"
)

var beijing = time.FixedZone("UTC+8", 8*60*60)

// Hourly comment rates from v2ex.taifua.com, June–November 2026.
// The four bands are >=300, 150–299, 60–149 and <60 comments/hour.
// Use the local clock only: cache writes never contact the dashboard.
type ttlMinutes [4]int

func (m ttlMinutes) at(local time.Time) time.Duration {
	h := local.Hour()
	weekend := local.Weekday() == time.Saturday || local.Weekday() == time.Sunday
	switch {
	case h < 8 || weekend && h == 8:
		return time.Duration(m[3]) * time.Minute
	case weekend || h == 8 || h >= 19:
		return time.Duration(m[2]) * time.Minute
	case h == 12 || h == 13 || h == 18:
		return time.Duration(m[1]) * time.Minute
	default:
		return time.Duration(m[0]) * time.Minute
	}
}

// A quiet hour must not keep a page stale through the next busy period.
func (m ttlMinutes) ttl(now time.Time) time.Duration {
	local := now.In(beijing)
	ttl := m.at(local)
	for next := local.Truncate(time.Hour).Add(time.Hour); next.Sub(local) < ttl; next = next.Add(time.Hour) {
		ttl = min(ttl, next.Sub(local)+m.at(next))
	}
	return ttl
}

func topicTTL(now time.Time, t v2ex.Thread) time.Duration {
	const day = 24 * time.Hour
	age := now.Sub(time.Unix(t.Topic.Created, 0))
	// The first page carries the topic header, and the last collects new
	// replies. A full interior page can stay cached until a confirmed shift.
	if t.Page == 1 || t.Page == t.Pages {
		latest := t.Topic.Created
		cutoff := now.Add(-10 * time.Minute).Unix()
		recent := 0
		for _, r := range t.Replies {
			if r.Created < t.Topic.Created || r.Created > now.Unix() {
				continue
			}
			latest = max(latest, r.Created)
			if r.Created > cutoff {
				recent++
			}
		}
		// A burst of replies puts any topic back on the first-hour schedule.
		idle := now.Sub(time.Unix(latest, 0))
		switch {
		case age < time.Hour || recent >= 3:
			return ttlMinutes{3, 5, 7, 10}.ttl(now)
		case age < 6*time.Hour || idle < 30*time.Minute:
			return ttlMinutes{5, 8, 10, 15}.ttl(now)
		case age < day:
			return ttlMinutes{10, 15, 20, 30}.ttl(now)
		case age < 3*day || idle < 6*time.Hour:
			return ttlMinutes{15, 20, 30, 45}.ttl(now)
		case age < 7*day || idle < day:
			return ttlMinutes{30, 45, 60, 90}.ttl(now)
		case age < 30*day || idle < 7*day:
			return 2 * time.Hour
		}
	}
	switch {
	case age < 30*day:
		return 6 * time.Hour
	case age < 90*day:
		return 12 * time.Hour
	case age < 365*day:
		return day
	case age < 5*365*day:
		return 30 * day
	case age < 10*365*day:
		return 90 * day
	default:
		return 365 * day
	}
}
