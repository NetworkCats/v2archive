// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"strings"
	"testing"

	"v2archive/internal/v2ex"
)

func TestYouTubeContent(t *testing.T) {
	const id = "Abc_def-123"
	view := page{Prefs: preferences{Wayback: true, YouTube: true}}
	for raw, want := range map[string]string{
		"https://www.youtube.com/watch?v=" + id + "&autoplay=1": id,
		"https://youtu.be/" + id + "?t=1m2s":                    id + "?start=62",
		"https://m.youtube.com/shorts/" + id:                    id,
		"https://youtube.com/live/" + id + "#t=30":              id + "?start=30",
		"//www.youtube-nocookie.com/embed/" + id + "?start=90":  id + "?start=90",
		"https://youtube.com/embed/" + id + "?t=-1":             id,
		"https://youtube.com.example.org/watch?v=" + id:         "",
		"https://youtube.com@evil.example/watch?v=" + id:        "",
		"https://youtube.com/watch?v=" + id + "%22":             "",
		"https://youtu.be/" + id + "/extra":                     "",
		"https://youtu.be/short":                                "",
		"https://youtube.com/channel/" + id:                     "",
		"javascript:alert(1)":                                   "",
	} {
		post := v2ex.Post{Created: 1, HTML: `<iframe src="` + raw + `" onload="bad()"></iframe>`}
		got := string(view.Content(post))
		if strings.Contains(got, "onload") {
			t.Errorf("unfiltered iframe: %s", got)
		}
		if want == "" {
			if strings.Contains(got, "<iframe") {
				t.Error(raw)
			}
		} else if !strings.Contains(got, `src="https://www.youtube-nocookie.com/embed/`+want+`"`) || !strings.Contains(got, "web.archive.org/web/") {
			t.Errorf("%s: %s", raw, got)
		}
	}
	const link = "https://youtu.be/" + id
	for _, post := range []v2ex.Post{
		{HTML: `<code>` + link + `</code><a href="` + link + `">` + link + `</a><span data-youtube="bad">x</span>`},
		{Content: "video\n" + link},
		{HTML: "<p>" + link + "</p>"},
	} {
		if got := string(view.Content(post)); strings.Count(got, "<iframe") != 1 || !strings.Contains(got, `src="https://www.youtube-nocookie.com/embed/`+id+`"`) {
			t.Error(got)
		}
	}
}
