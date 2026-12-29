// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"v2archive/internal/limit"
	"v2archive/internal/sov2ex"
)

type searchStub struct {
	calls int
	err   error
}

func (s *searchStub) Available() error { return s.err }
func (s *searchStub) Search(_ context.Context, query string, number int) (sov2ex.Results, error) {
	s.calls++
	return sov2ex.Results{Total: 11, Topics: []sov2ex.Topic{{ID: 42, Title: query, Member: "user", Created: 1, Replies: number}}}, nil
}

func apiPost(t *testing.T, h http.Handler, path string, form url.Values, status int) response {
	t.Helper()
	w := request(t, h, "POST", "/api"+path, form, status)
	var out response
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal(w.Header(), err)
	}
	return out
}

func TestSearchAndRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		search := &searchStub{}
		h, src := setup(t, testOptions{search: search, proxy: netip.MustParsePrefix("192.0.2.7/32"), turnstile: true})
		checks := 0
		h.verify = func(_ context.Context, token, action string) (bool, error) {
			checks++
			return token == "ok" && action == "search", nil
		}
		form := url.Values{"q": {"工作"}, "p": {"2"}}
		if reply := apiPost(t, h, "/search", form, 200); reply.Challenge == "" || search.calls != 0 || checks != 0 {
			t.Fatal("search not gated")
		}
		form.Set("verify", "1")
		if failed := apiPost(t, h, "/search", form, 403); failed.Challenge != "" || failed.Message == "" || search.calls != 0 {
			t.Fatal("invalid token restarted automatic verification or ran a search")
		}
		form.Set("cf-turnstile-response", "ok")
		reply := apiPost(t, h, "/search", form, 200)
		if !searchPath.MatchString(reply.Location) || checks != 2 || search.calls != 1 {
			t.Fatal(reply, checks, search.calls)
		}
		w := request(t, h, "GET", reply.Location, nil, 200)
		if w.Header().Get("Cache-Control") != "private, no-store" || w.Header().Get("Referrer-Policy") != "no-referrer" {
			t.Fatal("search results could leak via cache or referrer")
		}
		// Only the trusted proxy may forward the original httptest client's IP.
		for peer, status := range map[string]int{"192.0.2.100:9010": 410, "192.0.2.7:9010": 200} {
			other := httptest.NewRequest("GET", reply.Location, nil)
			other.Header.Set("X-Real-IP", "192.0.2.1")
			other.RemoteAddr = peer
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, other)
			if rec.Code != status {
				t.Fatalf("result access via %s: got %d, want %d", peer, rec.Code, status)
			}
		}
		other := httptest.NewRequest("POST", "/api/search", strings.NewReader("q=another"))
		other.RemoteAddr = "192.0.2.100:9010"
		other.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, other)
		var otherReply response
		if err := json.Unmarshal(rec.Body.Bytes(), &otherReply); err != nil || otherReply.Challenge == "" || search.calls != 1 {
			t.Fatal("verification crossed IPs", err)
		}
		if body := w.Body.String(); !strings.Contains(body, `href="/t/42"`) || !strings.Contains(body, "<mark>工作</mark>") || src.calls != 0 {
			t.Fatal("search should link directly to topics")
		}
		request(t, h, "GET", "/t/42", nil, 200)
		if checks != 2 || src.calls != 1 {
			t.Fatal(checks, src.calls)
		}
		time.Sleep(15 * time.Minute)
		request(t, h, "GET", reply.Location, nil, 410)
		form = url.Values{"q": {"new"}}
		time.Sleep(15*time.Minute - time.Millisecond)
		if got := apiPost(t, h, "/search", form, 200); got.Location == "" {
			t.Fatal("early expiry")
		}
		time.Sleep(time.Millisecond)
		if got := apiPost(t, h, "/search", form, 200); got.Challenge == "" || search.calls != 2 {
			t.Fatal("sliding or missing expiry")
		}
	})
}

func TestSearchLimits(t *testing.T) {
	search := &searchStub{err: &limit.RateLimit{Wait: 45 * time.Second}}
	h, _ := setup(t, testOptions{search: search})
	request(t, h, "POST", "/api/search", url.Values{"q": {" "}}, 400)
	request(t, h, "POST", "/api/search", url.Values{"q": {"xyz"}, "p": {"-1"}}, 400)
	form := url.Values{"q": {"工作"}}
	w := request(t, h, "POST", "/api/search", form, 429)
	if w.Header().Get("Retry-After") != "45" || search.calls != 0 {
		t.Fatal(w.Header(), search.calls)
	}
	search.err = nil
	for range 20 {
		request(t, h, "POST", "/search", form, 303)
	}
	request(t, h, "POST", "/search", form, 429)
	if search.calls != 20 {
		t.Fatal(search.calls)
	}
}

func TestHomeSearchOrLink(t *testing.T) {
	search := &searchStub{}
	h, src := setup(t, testOptions{search: search, turnstile: true})
	form := url.Values{"lookup": {"1"}}
	for _, raw := range []string{"http://JP.V2EX.COM/t/42", "//m.v2ex.com/t/42"} {
		form.Set("q", " "+raw+"?p=2#reply101 ")
		if got := apiPost(t, h, "/search", form, 200); got.Location != "/t/42?p=2" {
			t.Errorf("%s: %+v", raw, got)
		}
	}
	form.Set("q", "jp.v2ex.com/t/43")
	if got := apiPost(t, h, "/search", form, 200); got.Location != "/t/43" || src.calls != 0 || search.calls != 0 {
		t.Fatal(got)
	}
	for _, q := range []string{"关键词", "notv2ex.com/t/42", "v2ex.com.example.com/t/42", "v2ex.com/go/flamewar", "42"} {
		form.Set("q", q)

		if got := apiPost(t, h, "/search", form, 200); got.Challenge == "" {
			t.Errorf("%s: expected full-text search verification", q)
		}
	}
}
