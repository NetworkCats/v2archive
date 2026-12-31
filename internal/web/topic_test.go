// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"v2archive/internal/v2ex"
)

// Advance the fake clock to the stored deadline, independent of time-of-day policy.
func waitForExpiry(t *testing.T, h *testServer, id int64, number int) {
	t.Helper()
	p, err := h.store.Read(t.Context(), id, number)
	if err != nil || !p.Fresh() {
		t.Fatalf("expected fresh page %d: expiry=%d err=%v", number, p.Expires, err)
	}
	time.Sleep(time.Until(time.Unix(p.Expires, 0)))
}

func TestReadOnDemand(t *testing.T) {
	h, f := setup(t, testOptions{turnstile: true})
	f.replies = 240
	h.verify = func(_ context.Context, token, action string) (bool, error) {
		return token == "valid" && action == "topic", nil
	}
	for _, path := range []string{"/t/42?p=2", "/replies/42?p=2"} {
		w := request(t, h, "GET", path, nil, 200)
		if !strings.Contains(w.Body.String(), `data-action="topic"`) || w.Header().Get("Cache-Control") != "private, no-store" || f.calls != 0 {
			t.Fatal("uncached read bypassed verification")
		}
	}
	form := url.Values{"p": {"2"}, "verify": {"1"}, "cf-turnstile-response": {"valid"}}
	if got := apiPost(t, h, "/t/42", form, 200); got.Location != "/t/42?p=2" {
		t.Fatal(got)
	}
	for _, path := range []string{"/t/42?p=2", "/replies/42?p=2"} {
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr = "192.0.2.70:1234"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		body := w.Body.String()
		if w.Code != 200 || w.Header().Get("Cache-Control") != "private, no-store" ||
			!strings.Contains(body, `data-floor="101"`) || strings.Contains(body, `data-floor="100"`) {
			t.Fatal(path)
		}
	}
	if !slices.Equal(f.pages, []int{2}) {
		t.Fatal(f.pages)
	}
	request(t, h, "GET", "/t/42", nil, 200)
	request(t, h, "GET", "/replies/42?p=3", nil, 200)
	request(t, h, "GET", "/t/42?p=3", nil, 200)
	if !slices.Equal(f.pages, []int{2, 1, 3}) {
		t.Fatal(f.pages)
	}
}

func TestDeletedOrUnavailableTopic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f := setup(t, testOptions{})
		f.replies = 150
		f.title = "still readable"
		read := func() {
			t.Helper()
			if !strings.Contains(request(t, h, "GET", "/t/42", nil, 200).Body.String(), "still readable") {
				t.Fatal("lost cache")
			}
		}
		read()
		waitForExpiry(t, h, 42, 1)
		f.err = v2ex.ErrIncomplete
		read()
		read()
		if f.calls != 2 {
			t.Fatal(f.calls)
		}
		time.Sleep(time.Minute)
		f.err = v2ex.ErrMissing
		read()
		time.Sleep(23 * time.Hour)
		read()
		if f.calls != 3 {
			t.Fatal(f.calls)
		}
		if got := request(t, h, "GET", "/t/42?p=2", nil, 303).Header().Get("Location"); got != "/t/42" {
			t.Fatal(got)
		}
		for range 2 {
			w := request(t, h, "GET", "/t/43", nil, 200)
			if !strings.Contains(w.Body.String(), "没有缓存") || w.Header().Get("Cache-Control") != "private, no-store" {
				t.Fatal("missing topic should explain unavailable content")
			}
		}
		if f.calls != 5 {
			t.Fatal(f.calls)
		}
		time.Sleep(time.Hour)
		f.err = nil
		f.title = "restored"
		if !strings.Contains(request(t, h, "GET", "/t/42", nil, 200).Body.String(), "restored") {
			t.Fatal("retry did not restore content")
		}
	})
}

type shortFirstPage struct{ *source }

func (s shortFirstPage) Fetch(ctx context.Context, id int64, page int) (v2ex.Thread, error) {
	p, err := s.source.Fetch(ctx, id, page)
	if page == 1 && len(p.Replies) == 100 {
		p.Replies = p.Replies[:99]
	}
	return p, err
}

func TestShortFirstPagePreservesCache(t *testing.T) {
	for _, second := range []bool{false, true} {
		t.Run(fmt.Sprintf("secondCached=%t", second), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, f := setup(t, testOptions{})
				f.replies = 150
				read := func() string {
					return request(t, h, "GET", "/t/42", nil, 200).Body.String()
				}
				read()
				if second {
					request(t, h, "GET", "/t/42?p=2", nil, 200)
				}
				waitForExpiry(t, h, 42, 1)
				calls := f.calls
				h.Source = shortFirstPage{f}
				f.title = "updated title"
				for range 2 {
					body := read()
					if !strings.Contains(body, `data-floor="100"`) || strings.Contains(body, f.title) {
						t.Fatal("short response replaced the cached first page")
					}
				}
				if f.calls != calls+1 {
					t.Fatal("unexpected fetch during retry delay", f.pages)
				}
				h.Source = f
				time.Sleep(time.Minute)
				if !strings.Contains(read(), f.title) || f.calls != calls+2 {
					t.Fatal("complete response did not replace the fallback", f.pages)
				}
			})
		})
	}
}

type delayedFirstPage struct {
	listStub
	started, resume              chan struct{}
	initial, retry, attempts     int
	firstDeadline, retryDeadline time.Time
}

func (s *delayedFirstPage) Fetch(ctx context.Context, id int64, page int) (v2ex.Thread, error) {
	count := 101
	if page == 1 {
		s.attempts++
		switch s.attempts {
		case 1:
			count = s.initial
			s.firstDeadline, _ = ctx.Deadline()
			close(s.started)
			<-s.resume
		case 2:
			s.retryDeadline, _ = ctx.Deadline()
			if s.retry == 0 {
				return v2ex.Thread{}, v2ex.ErrIncomplete
			}
			count = s.retry
		default:
			return v2ex.Thread{}, v2ex.ErrIncomplete
		}
	}
	return (&source{created: 1, replies: count, title: "topic"}).Fetch(ctx, id, page)
}

func TestOutOfOrderTopicPages(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		initial, retry, attempts int
		cached                   int
		partial                  bool
	}{
		{"full former last page", 100, 0, 1, 0, false},
		{"retry fills gap", 99, 101, 2, 0, false},
		{"retry fills gap despite older count", 99, 100, 2, 0, false},
		{"retry still short", 99, 99, 2, 0, true},
		{"retry failed", 99, 0, 2, 0, true},
		{"preserve complete copy", 99, 0, 2, 100, false},
		{"prefer longer retry", 97, 99, 2, 0, true},
		{"prefer longer original", 99, 97, 2, 0, true},
		{"improve partial cache", 99, 0, 2, 1, true},
		{"preserve longer cache", 97, 98, 2, 99, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, f := setup(t, testOptions{workers: 2})
				if tc.cached > 0 {
					f.created, f.replies = 1, tc.cached
					requireSave(t, h.store, f.fixture(42))
					time.Sleep(365 * 24 * time.Hour)
				}
				src := &delayedFirstPage{started: make(chan struct{}), resume: make(chan struct{}), initial: tc.initial, retry: tc.retry}
				h.Source = src
				done := make(chan *httptest.ResponseRecorder, 2)
				read := func() {
					w := httptest.NewRecorder()
					r := httptest.NewRequest("GET", "/t/42", nil)
					r.AddCookie(&http.Cookie{Name: "infinite", Value: "1"})
					h.ServeHTTP(w, r)
					done <- w
				}
				go read()
				<-src.started
				go read()
				synctest.Wait()
				request(t, h, "GET", "/t/42?p=2", nil, 200)
				time.Sleep(time.Second)
				close(src.resume)
				for range 2 {
					w := <-done
					body := w.Body.String()
					if w.Code != 200 || !strings.Contains(body, "101 条回复") || !strings.Contains(body, `data-floor="99"`) ||
						strings.Contains(body, `data-floor="100"`) == tc.partial ||
						strings.Contains(body, "可能缺少部分回复") != tc.partial ||
						strings.Contains(body, "/topic.js") == tc.partial {
						t.Fatal("wrong reply coverage, warning or infinite scroll state")
					}
				}
				if tc.attempts == 2 && !src.retryDeadline.Equal(src.firstDeadline) {
					t.Fatal("retry changed the fetch deadline")
				}
				if src.attempts != tc.attempts {
					t.Fatalf("got %d first page attempts, want %d", src.attempts, tc.attempts)
				}
				for n := 1; n <= 2; n++ {
					got, err := h.store.Read(t.Context(), 42, n)
					if err != nil || got.Pages != 2 || got.Topic.Count != 101 || got.First != 1+(n-1)*100 || got.Expires <= time.Now().Unix() || got.Incomplete != (n == 1 && tc.partial) {
						t.Fatalf("page %d: pages=%d count=%d first=%d expires=%d incomplete=%t err=%v", n, got.Pages, got.Topic.Count, got.First, got.Expires, got.Incomplete, err)
					}
				}
				fragment := request(t, h, "GET", "/replies/42", nil, 200).Body.String()
				if strings.Contains(fragment, "data-incomplete") != tc.partial {
					t.Fatal("wrong fragment status")
				}
				last := request(t, h, "GET", "/replies/42?p=2", nil, 200).Body.String()
				if !strings.Contains(last, `data-floor="101"`) {
					t.Fatal("lost newer reply")
				}
			})
		})
	}
}

func TestConfirmedShrinkDropsObsoletePage(t *testing.T) {
	h, f := setup(t, testOptions{})
	f.replies = 205
	requireSave(t, h.store, f.fixture(42))
	late := h.store.StartRequest()
	old, err := f.Fetch(t.Context(), 42, 3)
	if err != nil {
		t.Fatal(err)
	}
	f.replies = 150
	first, err := f.Fetch(t.Context(), 42, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.store.Save(t.Context(), first, h.store.StartRequest()); err != nil {
		t.Fatal(err)
	}
	if err := h.store.Save(t.Context(), old, late); err != nil {
		t.Fatal(err)
	}
	got, err := h.store.Read(t.Context(), 42, 3)
	if err != nil || got.Page != 0 {
		t.Fatal("removed page returned from cache", got.Page, err)
	}
	f.err = v2ex.ErrMissing
	if dest := request(t, h, "GET", "/t/42?p=3", nil, 303).Header().Get("Location"); dest != "/t/42" {
		t.Fatal("invalid fallback", dest)
	}
	body := request(t, h, "GET", "/t/42?p=2", nil, 200).Body.String()
	if !strings.Contains(body, `data-floor="150"`) || strings.Contains(body, `data-floor="151"`) || !strings.Contains(body, "150 条回复") {
		t.Fatal("fallback included removed floors or lost the remaining replies")
	}
}

func TestMissingPageBecomesAvailable(t *testing.T) {
	for _, signal := range []string{"topic", "list"} {
		t.Run(signal, func(t *testing.T) {
			h, f := setup(t, testOptions{})
			f.replies = 100
			for range 2 {
				request(t, h, "GET", "/t/42?p=2", nil, 200)
			}
			if f.calls != 1 {
				t.Fatal("negative cache did not suppress duplicate requests")
			}
			f.replies = 101
			if signal == "topic" {
				request(t, h, "GET", "/t/42", nil, 200)
			} else {
				list := v2ex.TopicList{Page: 1, Total: 1, Topics: []v2ex.ListTopic{{ID: 42, Replies: 101}}}
				if err := h.store.CacheTopicList(t.Context(), list, h.store.StartRequest()); err != nil {
					t.Fatal(err)
				}
			}
			calls := f.calls
			for _, path := range []string{"/t/42?p=2", "/replies/42?p=2"} {
				body := request(t, h, "GET", path, nil, 200).Body.String()
				if !strings.Contains(body, `data-floor="101"`) || f.calls != calls+1 {
					t.Fatal("new page still blocked or repeatedly fetched", path, f.pages)
				}
			}
		})
	}
}

type editedTopic struct {
	*source
	body string
}

func (s *editedTopic) Fetch(ctx context.Context, id int64, page int) (v2ex.Thread, error) {
	p, err := s.source.Fetch(ctx, id, page)
	p.Topic.HTML = s.body
	return p, err
}

func TestLaterPageUpdatesSharedTopic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f := setup(t, testOptions{})
		f.replies = 101
		src := &editedTopic{source: f, body: "original body"}
		h.Source = src
		const second = "/t/42?p=2"
		request(t, h, "GET", second, nil, 200)
		time.Sleep(time.Minute)
		request(t, h, "GET", "/t/42", nil, 200)
		waitForExpiry(t, h, 42, 2)

		// Only page two has expired. Its edits should also appear on the cached first page.
		f.replies++
		f.title, src.body = "new title", "edited body"
		for _, path := range []string{second, "/t/42"} {
			b := request(t, h, "GET", path, nil, 200).Body.String()
			if !strings.Contains(b, f.title) || !strings.Contains(b, src.body) || !strings.Contains(b, "102 条回复") {
				t.Fatal("stale topic after page two refresh", path)
			}
		}
		if !slices.Equal(f.pages, []int{2, 1, 2}) {
			t.Fatal("unexpected page refresh", f.pages)
		}
	})
}

type overlappingMiss struct {
	listStub
	started, resume chan struct{}
	attempts        int
}

func (s *overlappingMiss) Fetch(ctx context.Context, id int64, page int) (v2ex.Thread, error) {
	if page == 1 {
		close(s.started)
		select {
		case <-s.resume:
		case <-ctx.Done():
			return v2ex.Thread{}, ctx.Err()
		}
	} else {
		s.attempts++
		if s.attempts == 1 {
			return v2ex.Thread{}, v2ex.ErrMissing
		}
	}
	return (&source{replies: 101, title: "topic", created: 1}).Fetch(ctx, id, page)
}

func TestPageConfirmedAfterConcurrentMiss(t *testing.T) {
	h, _ := setup(t, testOptions{})
	src := &overlappingMiss{started: make(chan struct{}), resume: make(chan struct{})}
	h.Source = src
	done := make(chan error, 1)
	go func() {
		_, err := h.reader.RefreshTopic(t.Context(), 42, 1)
		done <- err
	}()
	<-src.started
	request(t, h, "GET", "/t/42?p=2", nil, 200)
	close(src.resume)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		body := request(t, h, "GET", "/t/42?p=2", nil, 200).Body.String()
		if !strings.Contains(body, `data-floor="101"`) || src.attempts != 2 {
			t.Fatal("confirmation failed to invalidate the miss exactly once", src.attempts)
		}
	}
}

func TestNewMissAfterPageConfirmation(t *testing.T) {
	h, f := setup(t, testOptions{})
	f.replies = 101
	request(t, h, "GET", "/t/42", nil, 200)
	f.err = v2ex.ErrMissing
	for range 2 {
		request(t, h, "GET", "/t/42?p=2", nil, 303)
	}
	if !slices.Equal(f.pages, []int{1, 2}) {
		t.Fatal("a past confirmation overrode a newer miss", f.pages)
	}
}

func TestReplyFragmentMetadata(t *testing.T) {
	for _, count := range []int{130, 210} {
		h, f := setup(t, testOptions{})
		f.replies = 150
		initial := request(t, h, "GET", "/t/42", nil, 200).Body.String()
		if !strings.Contains(initial, `data-pages="2" data-count="150"`) || !strings.Contains(initial, `href="?p=2#replies" rel="next"`) {
			t.Fatal("missing initial pagination metadata or reply anchor")
		}
		f.replies = count
		frag := request(t, h, "GET", "/replies/42?p=2", nil, 200).Body.String()
		want := fmt.Sprintf(`data-page="2" data-pages="%d" data-count="%d"`, (count+99)/100, count)
		if !strings.Contains(frag, want) || !slices.Equal(f.pages, []int{1, 2}) {
			t.Fatal("missing updated pagination metadata", want, f.pages)
		}
	}
}

type timedOutTopic struct {
	*source
	attempts int
}

func (s *timedOutTopic) Fetch(ctx context.Context, _ int64, _ int) (v2ex.Thread, error) {
	s.attempts++
	<-ctx.Done()
	return v2ex.Thread{}, ctx.Err()
}

func TestShrinkRealignsFallback(t *testing.T) {
	for _, count := range []int{102, 201, 205} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			h, f := setup(t, testOptions{})
			f.replies = count
			old := f.fixture(42)
			requireSave(t, h.store, old)
			late := h.store.StartRequest()
			second, err := f.Fetch(t.Context(), 42, 2)
			if err != nil {
				t.Fatal(err)
			}

			// The first reply disappeared. The old floor 101 is now floor 100.
			first := old
			first.Topic.Count--
			first.Pages = (first.Topic.Count + 99) / 100
			first.Replies = old.Replies[1:101]
			if err := h.store.Save(t.Context(), first, h.store.StartRequest()); err != nil {
				t.Fatal(err)
			}
			if err := h.store.Save(t.Context(), second, late); err != nil {
				t.Fatal(err)
			}
			f.err = v2ex.ErrIncomplete
			for page := 1; page <= first.Pages; page++ {
				body := request(t, h, "GET", fmt.Sprintf("/replies/42?p=%d", page), nil, 200).Body.String()
				if strings.Contains(body, "data-incomplete") {
					t.Fatal("lost cached replies", page)
				}
				for floor := (page-1)*100 + 1; floor <= min(first.Topic.Count, page*100); floor++ {
					if !strings.Contains(body, fmt.Sprintf(`id="r_%d" data-floor="%d"`, old.Replies[floor].ID, floor)) {
						t.Fatalf("missing or misplaced reply at floor %d", floor)
					}
				}
			}
		})
	}
}

func TestParallelRefreshKeepsTimeoutDelay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f := setup(t, testOptions{workers: 2})
		f.replies = 101
		requireSave(t, h.store, f.fixture(42))
		waitForExpiry(t, h, 42, 1)
		src := &timedOutTopic{source: f}
		h.Source = src
		start := time.Now()
		done := make(chan int, 1)
		go func() {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("GET", "/t/42", nil))
			done <- w.Code
		}()
		synctest.Wait()
		if src.attempts != 1 {
			t.Fatal("refresh did not start")
		}
		second, err := f.Fetch(t.Context(), 42, 2)
		if err != nil {
			t.Fatal(err)
		}
		if err := h.store.Save(t.Context(), second, h.store.StartRequest()); err != nil {
			t.Fatal(err)
		}
		if got := <-done; got != 200 {
			t.Fatal(got)
		}
		if !strings.Contains(request(t, h, "GET", "/t/42", nil, 200).Body.String(), `id="r_12"`) {
			t.Fatal("lost cached replies after timeout")
		}
		if src.attempts != 1 || time.Since(start) != 40*time.Second {
			t.Fatal("unchanged second page defeated the first page retry delay", src.attempts, time.Since(start))
		}
		time.Sleep(time.Minute)
		h.Source = f
		request(t, h, "GET", "/t/42", nil, 200)
		if !slices.Equal(f.pages, []int{2, 1}) {
			t.Fatal("retry did not resume after a minute", f.pages)
		}
	})
}

func TestShrinkWithUncertainBoundary(t *testing.T) {
	h, f := setup(t, testOptions{})
	f.replies = 105
	old := f.fixture(42)
	requireSave(t, h.store, old)
	// Two replies disappeared, but only one was on the first page. The
	// remaining deletion cannot be located from this response alone.
	first := old
	first.Topic.Count -= 2
	first.Replies = old.Replies[1:101]
	if err := h.store.Save(t.Context(), first, h.store.StartRequest()); err != nil {
		t.Fatal(err)
	}
	f.err = v2ex.ErrIncomplete
	body := request(t, h, "GET", "/replies/42?p=2", nil, 200).Body.String()
	if strings.Contains(body, `id="r_112"`) || !strings.Contains(body, "data-incomplete") ||
		!strings.Contains(body, `id="r_113" data-floor="102"`) {
		t.Fatal("an ambiguous boundary duplicated or renumbered replies without a warning")
	}
}
