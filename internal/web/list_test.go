// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"context"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"v2archive/internal/v2ex"
)

type listStub struct {
	calls int
	err   error
}

func (s *listStub) List(_ context.Context, number int) (v2ex.TopicList, error) {
	s.calls++
	return v2ex.TopicList{Page: number, Pages: 801, Total: 16020, Topics: []v2ex.ListTopic{
		{ID: 42, Title: "A < B", Member: v2ex.Member{Username: "op", Avatar: "https://example.org/tracking"}, Active: time.Now().Unix(), LastReply: "bob", Replies: 2},
	}}, s.err
}

func TestListVerificationAndRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, src := setup(t, testOptions{turnstile: true})
		lists := &src.listStub
		h.verify = func(_ context.Context, token, action string) (bool, error) {
			return token == "ok" && action == "list", nil
		}
		const path = "/go/flamewar?p=2"
		w := request(t, h, "GET", path, nil, 200)
		if !strings.Contains(w.Body.String(), `data-action="list"`) || !strings.Contains(w.Body.String(), `name="p" value="2"`) || lists.calls != 0 {
			t.Fatal("missing list challenge")
		}
		form := url.Values{"p": {"2"}, "verify": {"1"}}
		apiPost(t, h, "/go/flamewar", form, 403)
		if lists.calls != 0 {
			t.Fatal("invalid verification triggered fetch")
		}
		form.Set("cf-turnstile-response", "ok")
		if got := apiPost(t, h, "/go/flamewar", form, 200); got.Location != path || lists.calls != 1 {
			t.Fatal(got, lists.calls)
		}
		other := func(path string) string {
			t.Helper()
			req := httptest.NewRequest("GET", path, nil)
			req.RemoteAddr = "192.0.2.50:6000"
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != 200 || rec.Header().Get("X-Robots-Tag") != "noindex, nofollow" || rec.Header().Get("Cache-Control") != "private, no-store" {
				t.Fatal(rec.Header())
			}
			return rec.Body.String()
		}
		body := other(path)
		for _, want := range []string{
			`href="/t/42"`, `href="?p=801"`, "16,020", "A &lt; B", "bob",
		} {
			if !strings.Contains(body, want) {
				t.Error("missing", want)
			}
		}
		for _, unexpected := range []string{"example.org", `data-action="list"`, `href="?p=400"`} {
			if strings.Contains(body, unexpected) {
				t.Error("unexpected", unexpected)
			}
		}
		if !strings.Contains(other("/go/flamewar"), `data-action="list"`) || lists.calls != 1 || src.calls != 0 {
			t.Fatal("cache leaked grant or fetched topics")
		}
		request(t, h, "GET", "/go/flamewar", nil, 200)
		if lists.calls != 2 {
			t.Fatal("grant not reused")
		}
		request(t, h, "GET", "/t/42", nil, 200)
		if !strings.Contains(other(path), `href="/t/42"`) || src.calls != 1 || lists.calls != 2 {
			t.Fatal("expected direct topic link")
		}
		time.Sleep(10 * time.Minute)
		if !strings.Contains(other(path), `data-action="list"`) {
			t.Fatal("expired cache skipped verification")
		}
		time.Sleep(20 * time.Minute)
		if !strings.Contains(request(t, h, "GET", path, nil, 200).Body.String(), `data-action="list"`) {
			t.Fatal("expired grant reused")
		}
	})
}

func TestListInvalidAndFailedRequests(t *testing.T) {
	h, f := setup(t, testOptions{})
	lists := &f.listStub
	lists.err = v2ex.ErrIncomplete
	for _, p := range []string{"0", "-1", "1&p=2", "1a", "9999999999"} {
		request(t, h, "GET", "/go/flamewar?p="+p, nil, 400)
	}
	if lists.calls != 0 {
		t.Fatal("invalid page reached upstream")
	}
	request(t, h, "GET", "/go/flamewar", nil, 502)
	lists.err = nil
	request(t, h, "GET", "/go/flamewar", nil, 200)
	if lists.calls != 2 {
		t.Fatal("failed fetch was cached")
	}
}

type overlappingLists struct {
	*source
	started, resume chan struct{}
}

func (s *overlappingLists) List(ctx context.Context, number int) (v2ex.TopicList, error) {
	if number == 2 {
		close(s.started)
		select {
		case <-s.resume:
		case <-ctx.Done():
			return v2ex.TopicList{}, ctx.Err()
		}
	}
	list, err := s.listStub.List(ctx, number)
	if number == 2 {
		list.Total--
	}
	return list, err
}

func TestConcurrentReadersShareLateList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, src := setup(t, testOptions{workers: 2})
		s := &overlappingLists{source: src, started: make(chan struct{}), resume: make(chan struct{})}
		h.Source = s
		done := make(chan *httptest.ResponseRecorder, 2)
		read := func() {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("GET", "/go/flamewar?p=2", nil))
			done <- w
		}
		go read()
		<-s.started
		go read()
		synctest.Wait()
		request(t, h, "GET", "/go/flamewar", nil, 200)
		close(s.resume)
		for range 2 {
			if w := <-done; w.Code != 200 || !strings.Contains(w.Body.String(), "16,019") {
				t.Fatal("lost the in-flight list snapshot", w.Code)
			}
		}
		again := request(t, h, "GET", "/go/flamewar", nil, 200)
		if src.listStub.calls != 2 || !strings.Contains(again.Body.String(), "16,020") {
			t.Fatal("newer page was evicted or fetched twice", src.listStub.calls)
		}
		if got, err := h.store.TopicList(t.Context(), 2); err != nil || got.Page != 0 {
			t.Fatal("stale offsets were cached", got, err)
		}
	})
}

func TestVerifiedListRedirectSurvivesOffsetChange(t *testing.T) {
	h, src := setup(t, testOptions{turnstile: true, workers: 2})
	h.verify = func(_ context.Context, token, action string) (bool, error) {
		return token == "valid" && action == "list", nil
	}
	s := &overlappingLists{source: src, started: make(chan struct{}), resume: make(chan struct{})}
	h.Source = s
	const path = "/go/flamewar?p=2"
	request(t, h, "GET", path, nil, 200)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		r := httptest.NewRequest("POST", "/api/go/flamewar", strings.NewReader("p=2&verify=1&cf-turnstile-response=valid"))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		done <- w
	}()
	<-s.started
	request(t, h, "GET", "/go/flamewar", nil, 200)
	close(s.resume)
	if post := <-done; post.Code != 200 || !strings.Contains(post.Body.String(), path) {
		t.Fatal("missing redirect", post.Body.String())
	}
	if got, err := h.store.TopicList(t.Context(), 2); err != nil || got.Page != 0 {
		t.Fatal("published stale offsets", err)
	}
	// The redirect result is private, single use and independent of the upstream.
	h.Source = src
	src.listStub.err = v2ex.ErrIncomplete
	r := httptest.NewRequest("GET", path, nil)
	r.RemoteAddr = "192.0.2.50:6000"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if !strings.Contains(w.Body.String(), `data-action="list"`) {
		t.Fatal("another IP received the redirect result")
	}
	body := request(t, h, "GET", path, nil, 200).Body.String()
	if !strings.Contains(body, "16,019") || src.listStub.calls != 2 {
		t.Fatal("list refetched on redirect", src.listStub.calls)
	}
	request(t, h, "GET", path, nil, 502)
	if src.listStub.calls != 3 {
		t.Fatal("redirect result persisted")
	}
}
