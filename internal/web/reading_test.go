// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

func TestWaybackLinks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f := setup(t, testOptions{})
		thread := f.fixture(42)
		posted := time.Now().UTC().AddDate(-10, 0, 0).Add(time.Second)
		replied := posted.Add(3 * time.Hour)
		thread.Topic.Created = posted.Unix()
		thread.Topic.HTML = `<a href="https://example.org/a?x=1&amp;y=2#ref" rel="opener" target="_self">page</a>
			<a href="/t/99?p=2" target="_blank">topic</a><a href="https://web.archive.org/web/2010/http://example.org/">snapshot</a>`
		thread.Replies[0].Created = replied.Unix()
		thread.Replies[0].HTML = `<a href="http://example.net/">reply</a>
			<a href="https://m.v2ex.com/t/100?p=3&amp;foo=bar#reply201">reference</a>`
		requireSave(t, h.store, thread)

		links := func(path string, disabled bool) []string {
			t.Helper()
			r := httptest.NewRequest("GET", path, nil)
			if disabled {
				r.AddCookie(&http.Cookie{Name: "wayback", Value: "0"})
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			doc, err := html.Parse(w.Body)
			if err != nil {
				t.Fatal(err)
			}
			var hrefs []string
			for n := range doc.Descendants() {
				if n.DataAtom != atom.A {
					continue
				}
				href := attr(n, "href")
				if strings.HasPrefix(href, "https://") || strings.HasPrefix(href, "http://") {
					checkExternalLink(t, n)
				} else if attr(n, "target") != "" {
					t.Errorf("%s: internal link overrides the current tab", href)
				}
				if n.Parent != nil && (attr(n.Parent, "class") == "topic_content" || attr(n.Parent, "class") == "reply_content") {
					hrefs = append(hrefs, href)
				}
			}
			return hrefs
		}
		original := []string{
			"https://example.org/a?x=1&y=2#ref",
			"https://www.v2ex.com/t/99?p=2",
			"https://web.archive.org/web/2010/http://example.org/",
			"http://example.net/",
			"https://m.v2ex.com/t/100?p=3&foo=bar#reply201",
		}
		if got := links("/t/42", false); !slices.Equal(got, original) {
			t.Fatal("rewrote links one second before the tenth anniversary", got)
		}
		time.Sleep(time.Second)
		want := slices.Clone(original)
		want[0] = "https://web.archive.org/web/" + posted.Format("20060102150405") + "/" + original[0]
		want[3] = "https://web.archive.org/web/" + replied.Format("20060102150405") + "/" + original[3]
		if got := links("/t/42", false); !slices.Equal(got, want) {
			t.Fatal("incorrect archived links at exactly ten years", got)
		}
		time.Sleep(time.Second)
		if got := links("/t/42", false); !slices.Equal(got, want) {
			t.Fatal("incorrect links after ten years", got)
		}
		if got := links("/t/42", true); !slices.Equal(got, original) {
			t.Fatal("disabled preference did not preserve links", got)
		}
	})
}

func TestPagePrivacy(t *testing.T) {
	h, _ := setup(t, testOptions{})
	results := apiPost(t, h, "/search", url.Values{"q": {"test"}}, 200).Location
	const private = "noindex, nofollow"
	for _, tc := range []struct {
		path, robots string
	}{
		{"/", ""},
		{"/about", ""},
		{"/settings?return=/t/43", private},
		{"/t/43", private},
		{"/go/flamewar", private},
		{results, private},
	} {
		w := request(t, h, "GET", tc.path, nil, 200)
		doc, err := goquery.NewDocumentFromReader(w.Body)
		if err != nil {
			t.Fatal(err)
		}
		meta := doc.Find(`head meta[name="robots"]`).AttrOr("content", "")
		if header := w.Header().Get("X-Robots-Tag"); header != tc.robots || meta != tc.robots {
			t.Errorf("%s: header=%q meta=%q, want %q", tc.path, header, meta, tc.robots)
		}
		if cache := w.Header().Get("Cache-Control"); cache != "private, no-store" {
			t.Errorf("%s: unexpected cache policy %q", tc.path, cache)
		}
	}
}

func TestReadingSettings(t *testing.T) {
	h, f := setup(t, testOptions{})
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	const dest = "/t/42?p=2"
	settings := &url.URL{Scheme: "https", Host: "example.org", Path: "/settings"}
	save := func(form url.Values, want string) {
		t.Helper()
		w := request(t, h, "POST", "/settings", form, 303)
		if got := w.Header().Get("Location"); got != want {
			t.Fatalf("redirected to %q, want %q", got, want)
		}
		for _, raw := range w.Header().Values("Set-Cookie") {
			c, err := http.ParseSetCookie(raw)
			if err != nil || !c.HttpOnly || c.MaxAge == 0 {
				t.Fatal(raw)
			}
			jar.SetCookies(settings, []*http.Cookie{c})
		}
	}
	save(url.Values{"theme": {"dark"}, "infinite": {"on"}, "return": {dest}}, dest)
	r := httptest.NewRequest("GET", "https://example.org/", nil)
	for _, c := range jar.Cookies(r.URL) {
		r.AddCookie(c)
	}
	if prefs := readPreferences(r); prefs != (preferences{Infinite: true}) {
		t.Fatal(prefs)
	}
	personal := httptest.NewRecorder()
	h.ServeHTTP(personal, r)
	if personal.Header().Get("Cache-Control") != "private, no-store" || !strings.Contains(personal.Body.String(), `data-theme="dark"`) {
		t.Fatal("expected a private dark page")
	}
	anon := request(t, h, "GET", "/", nil, 200)
	if !strings.Contains(anon.Body.String(), `data-theme="auto"`) {
		t.Fatal("theme leaked to an anonymous visitor")
	}
	save(url.Values{"return": {"//example.com"}, "action": {"reset"}}, "/")
	if len(jar.Cookies(settings)) != 0 || f.calls != 0 {
		t.Fatal("settings reset retained preferences or contacted upstream")
	}
}

func TestServerRenderedPreferences(t *testing.T) {
	h, f := setup(t, testOptions{turnstile: true})
	f.replies = 103
	thread := f.fixture(42)
	thread.Topic.Details.Native = true
	thread.Replies[102].ParentID = thread.Replies[100].ID
	thread.Replies[100].Created = time.Now().Add(-2 * time.Hour).Unix()
	thread.Replies[100].HTML = `<img src="https://images.example.org/a.png"><a href="https://youtu.be/Abc_def-123">video</a><pre><code class="language-go">func test() {}</code></pre>`
	requireSave(t, h.store, thread)

	for _, enabled := range []bool{true, false} {
		get := func(path string) (*goquery.Document, string) {
			t.Helper()
			r := httptest.NewRequest("GET", path, nil)
			if !enabled {
				for _, name := range []string{"relative", "threaded", "youtube", "externalImages", "codeHighlight"} {
					r.AddCookie(&http.Cookie{Name: name, Value: "0"})
				}
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			doc, err := goquery.NewDocumentFromReader(w.Body)
			if err != nil || w.Code != 200 {
				t.Fatalf("%s: status %d, parse error %v", path, w.Code, err)
			}
			return doc, w.Header().Get("Content-Security-Policy")
		}
		settings, policy := get("/settings")
		if strings.Contains(policy, "youtube") {
			t.Fatal("unexpected media permissions on settings page", policy)
		}
		for _, name := range []string{"relative", "threaded", "youtube", "externalImages", "codeHighlight"} {
			if checked := settings.Find(`input[name="`+name+`"][checked]`).Length() != 0; checked != enabled {
				t.Errorf("%s: wrong checked state", name)
			}
		}

		for _, path := range []string{"/t/42?p=2", "/replies/42?p=2"} {
			doc, csp := get(path)
			rows := doc.Find(".reply")
			order := rows.Map(func(_ int, row *goquery.Selection) string { return row.AttrOr("data-floor", "") })
			want := []string{"101", "102", "103"}
			if enabled {
				want = []string{"101", "103", "102"}
			}
			if !slices.Equal(order, want) {
				t.Errorf("%s: got floors %v, want %v", path, order, want)
			}
			for _, selector := range []string{".branch-toggle", ".reply_content img", "iframe.youtube", "pre span.keyword"} {
				if found := rows.Find(selector).Length() != 0; found != enabled {
					t.Errorf("%s: %s present=%v", path, selector, found)
				}
			}
			if label := rows.First().Find("time").Text(); enabled && label != "2 小时前" || !enabled && !strings.HasSuffix(label, " UTC") {
				t.Errorf("%s: unexpected timestamp %q", path, label)
			}
			if rows.Find(".reply_content a").Length() != 2 {
				t.Errorf("%s: missing media links", path)
			}
			if strings.Contains(csp, "challenges.cloudflare.com") || strings.Contains(csp, "frame-src https://www.youtube-nocookie.com") != enabled ||
				strings.Contains(csp, " https: http:") != enabled {
				t.Errorf("%s: unexpected policy %s", path, csp)
			}
		}
	}
}
