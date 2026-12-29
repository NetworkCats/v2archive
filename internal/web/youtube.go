// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var youtubeID = regexp.MustCompile(`^[a-zA-Z0-9_-]{11}$`)

// Only pass a video ID and an optional start time to the player. Never
// forward arbitrary iframe sources, playlist parameters or autoplay flags.
func youtubeVideo(u *url.URL) string {
	path := strings.TrimSuffix(u.Path, "/")
	var id string
	switch strings.ToLower(u.Host) {
	case "youtu.be", "www.youtu.be":
		id = strings.TrimPrefix(path, "/")
	case "youtube.com", "www.youtube.com", "m.youtube.com", "music.youtube.com":
		switch {
		case path == "/watch":
			id = u.Query().Get("v")
		case strings.HasPrefix(path, "/shorts/"), strings.HasPrefix(path, "/live/"), strings.HasPrefix(path, "/embed/"):
			_, id, _ = strings.Cut(path[1:], "/")
		}
	case "youtube-nocookie.com", "www.youtube-nocookie.com":
		id, _ = strings.CutPrefix(path, "/embed/")
	}
	if !youtubeID.MatchString(id) {
		return ""
	}
	q := u.Query()
	start := q.Get("start")
	if start == "" {
		start = q.Get("t")
	}
	if start == "" {
		start, _ = strings.CutPrefix(u.Fragment, "t=")
	}
	if seconds, err := strconv.Atoi(start); err == nil && seconds > 0 {
		return id + "?start=" + strconv.Itoa(seconds)
	}
	if d, err := time.ParseDuration(start); err == nil && d >= time.Second {
		return id + "?start=" + strconv.FormatInt(int64(d/time.Second), 10)
	}
	return id
}
