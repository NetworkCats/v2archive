// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"v2archive/internal/archive"
	"v2archive/internal/reader"
	"v2archive/internal/turnstile"
	"v2archive/internal/v2ex"
)

type source struct {
	listStub
	calls, replies int
	err            error
	created        int64
	title          string
	pages          []int
}

func (f *source) Fetch(_ context.Context, id int64, page int) (v2ex.Thread, error) {
	f.calls++
	f.pages = append(f.pages, page)
	if f.err != nil {
		return v2ex.Thread{}, f.err
	}
	t := f.fixture(id)
	t.Page = page
	start := (page - 1) * 100
	if page > t.Pages {
		return v2ex.Thread{}, v2ex.ErrMissing
	}
	t.First = start + 1
	t.Replies = t.Replies[start:min(start+100, len(t.Replies))]
	return t, nil
}

func (f *source) fixture(id int64) v2ex.Thread {
	count := max(f.replies, 1)
	t := v2ex.Thread{Page: 1, Pages: (count + 99) / 100, First: 1, Topic: v2ex.Topic{Post: v2ex.Post{ID: id, Created: f.created}, Title: f.title, Node: "flamewar", Count: count}}
	for i := range count {
		t.Replies = append(t.Replies, v2ex.Reply{TopicID: id, Post: v2ex.Post{ID: int64(12 + i), Created: int64(2 + i), Content: "reply"}})
	}
	return t
}

type testOptions struct {
	workers        int
	proxy          netip.Prefix
	dev, turnstile bool
	search         *searchStub
}

type testSource struct {
	reader.Source
}

type testServer struct {
	*Server
	store *archive.Store
	*testSource
}

func setup(t *testing.T, opts testOptions) (*testServer, *source) {
	t.Helper()
	f := &source{created: time.Now().Unix(), title: "topic"}
	store, err := archive.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	key := ""
	if opts.turnstile {
		key = "production"
	}
	verify, err := turnstile.New(key, key, opts.dev)
	if err != nil {
		t.Fatal(err)
	}
	if opts.search == nil {
		opts.search = &searchStub{}
	}
	src := &testSource{f}
	pages := reader.New(store, src, opts.workers)
	server := New(pages, opts.search, verify, Config{
		TrustedProxy: opts.proxy, DevMode: opts.dev,
	})
	return &testServer{server, store, src}, f
}

func requireSave(t *testing.T, store *archive.Store, thread v2ex.Thread) {
	t.Helper()
	for i := 0; i < thread.Pages; i++ {
		p := thread
		p.Page = i + 1
		p.First = i*100 + 1
		p.Replies = thread.Replies[i*100 : min(len(thread.Replies), i*100+100)]
		if err := store.Save(t.Context(), p, store.StartRequest()); err != nil {
			t.Fatal(err)
		}
	}
}

func request(t *testing.T, h http.Handler, method, path string, data url.Values, status int) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(data.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s: expected %d, got %d: %s", method, path, status, w.Code, w.Body.String())
	}
	return w
}

func TestWriteProtection(t *testing.T) {
	for _, dev := range []bool{false, true} {
		h, f := setup(t, testOptions{dev: dev, turnstile: true})
		h.verify = func(context.Context, string, string) (bool, error) { return false, nil }
		form := url.Values{"verify": {"1"}}
		request(t, h, "GET", "/t/42", nil, 200)
		for range 30 {
			request(t, h, "POST", "/t/42", form, 403)
		}
		if dev {
			request(t, h, "POST", "/t/42", form, 403)
		} else {
			request(t, h, "POST", "/t/42", form, 429)
		}
		if f.calls != 0 {
			t.Fatal("captcha bypassed")
		}
	}
}

func TestVerificationDuringCacheFill(t *testing.T) {
	for _, path := range []string{"/t/42", "/go/flamewar"} {
		t.Run(path, func(t *testing.T) {
			h, f := setup(t, testOptions{turnstile: true})
			want := "topic"
			if path == "/go/flamewar" {
				want = "list"
			}
			checks := 0
			h.verify = func(_ context.Context, token, action string) (bool, error) {
				checks++
				return action == want && token == "valid", nil
			}
			if !strings.Contains(request(t, h, "GET", path, nil, 200).Body.String(), "cf-turnstile") {
				t.Fatal("missing initial challenge")
			}
			// A second visitor populates the cache before the first submits.
			if want == "list" {
				list, _ := f.List(t.Context(), 1)
				if err := h.store.CacheTopicList(t.Context(), list, h.store.StartRequest()); err != nil {
					t.Fatal(err)
				}
			} else {
				requireSave(t, h.store, f.fixture(42))
			}
			form := url.Values{"verify": {"1"}, "cf-turnstile-response": {"invalid"}}
			apiPost(t, h, path, form, 403)
			if !strings.Contains(request(t, h, "GET", "/t/43", nil, 200).Body.String(), "cf-turnstile") {
				t.Fatal("invalid submission earned a grant")
			}
			form.Set("cf-turnstile-response", "valid")
			if got := apiPost(t, h, path, form, 200); got.Location != path || checks != 2 || f.calls != 0 || f.listStub.calls > 1 {
				t.Fatalf("result=%+v checks=%d topic=%d list=%d", got, checks, f.calls, f.listStub.calls)
			}
			if strings.Contains(request(t, h, "GET", "/t/43", nil, 200).Body.String(), "cf-turnstile") || f.calls != 1 {
				t.Fatal("valid submission did not carry over to the next topic")
			}
		})
	}
}
