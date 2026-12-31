// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package scraper

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"v2archive/internal/v2ex"
)

func TestFetchWithoutReplies(t *testing.T) {
	c := signedInClient(t)
	body := strings.Replace(topicHeader, "3 条回复", "暂无回复", 1) + "</div></div></div>"
	c.upstream.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet || r.Header.Get("Cookie") != "A2=ok" || r.Referer() != "" {
			t.Fatal("expected an authenticated first-page request without a referrer")
		}
		switch r.URL.String() {
		case edge + "/t/7?p=1":
			return webResponse(body), nil
		case edge + "/t/8?p=1":
			return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}, nil
		default:
			t.Fatalf("unexpected request: %s", r.URL)
			return nil, nil
		}
	})
	thread, err := c.Fetch(t.Context(), 7, 1)
	if err != nil || thread.Topic.ID != 7 || len(thread.Replies) != 0 {
		t.Fatal("expected a topic without replies", err)
	}
	if _, err := c.Fetch(t.Context(), 8, 1); !errors.Is(err, v2ex.ErrMissing) {
		t.Fatal("expected a missing topic", err)
	}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestConcurrentSessionReads(t *testing.T) {
	c := signedInClient(t)
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	c.upstream.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		started <- struct{}{}
		<-release
		if !strings.Contains(r.Header.Get("Cookie"), "A2=ok") {
			t.Error("missing session")
		}
		return webResponse(testPage(1), "A2=ok; Path=/; Max-Age=3600"), nil
	})
	done := make(chan error, 2)
	for range 2 {
		go func() { _, err := c.Fetch(t.Context(), 7, 1); done <- err }()
	}
	for range 2 {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			close(release)
			t.Fatal("authenticated requests were serialized")
		}
	}
	close(release)
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

func TestSessionWaitDeadline(t *testing.T) {
	for _, login := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			c := signedInClient(t)
			if login {
				c.reset()
			}
			started := make(chan struct{})
			release := make(chan struct{})
			c.upstream.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
				close(started)
				<-release
				if login {
					return &http.Response{StatusCode: http.StatusForbidden, Body: http.NoBody}, nil
				}
				return webResponse(testPage(1)), nil
			})
			read := func(ctx context.Context) error {
				_, err := c.Fetch(ctx, 7, 1)
				return err
			}
			hold, wait := read, c.SignIn
			if login {
				hold, wait = wait, hold
			}
			done := make(chan error, 1)
			go func() { done <- hold(t.Context()) }()
			<-started
			start := time.Now()
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			time.AfterFunc(5*time.Second, func() { close(release) })
			if err := wait(ctx); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != time.Second {
				t.Errorf("login holder=%t: waited %s, err=%v", login, time.Since(start), err)
			}
			if err := <-done; login && !errors.Is(err, v2ex.ErrForbidden) || !login && err != nil {
				t.Fatal("holder interrupted", err)
			}
		})
	}
}
