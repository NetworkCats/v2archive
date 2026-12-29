// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package upstream

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCanceledRequestPreservesQuota(t *testing.T) {
	for _, client := range []*Client{New(), NewSerial()} {
		if err := client.Budget.Observe(time.Now(), http.StatusOK, http.Header{"Ratelimit-Remaining": {"1"}}); err != nil {
			t.Fatal(err)
		}
		client.HTTP.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
			t.Fatal("sent a canceled request")
			return nil, nil
		})
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		resp, err := client.Get(ctx, "https://example.org/")
		if resp != nil {
			_ = resp.Body.Close()
		}
		if !errors.Is(err, context.Canceled) || client.Available() != nil {
			t.Fatal("cancellation consumed quota or lost its cause", err)
		}
	}
}

func TestTransportErrorsHideSearchTerms(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want error
	}{
		{"canceled", context.Canceled, context.Canceled},
		{"timeout", context.DeadlineExceeded, context.DeadlineExceeded},
		{"network", errors.New("connection failed for private-query"), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			c := NewSerial()
			c.HTTP.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
				if r.Header.Get("Accept") != "application/json" || r.UserAgent() != ChromeUA {
					t.Fatal("unexpected request headers")
				}
				if errors.Is(tc.err, context.Canceled) {
					cancel()
				}
				return nil, tc.err
			})
			resp, err := c.Get(ctx, "https://example.org/search?q=private-query")
			if resp != nil {
				_ = resp.Body.Close()
			}
			if err == nil || strings.Contains(err.Error(), "private-query") || tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}
