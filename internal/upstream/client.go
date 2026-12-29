// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package upstream sends HTTP requests under a per-service quota.
package upstream

import (
	"context"
	"errors"
	"net/http"
	"time"

	"v2archive/internal/limit"
)

const (
	chromeMajor = "144"
	ChromeUA    = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/" + chromeMajor + ".0.0.0 Safari/537.36"
	// The GREASE brand and brand order also depend on the Chrome major version.
	ChromeBrands = `"Not(A:Brand";v="8", "Chromium";v="` + chromeMajor + `", "Google Chrome";v="` + chromeMajor + `"`
)

type Client struct {
	HTTP   *http.Client
	Budget limit.Budget
	gate   chan struct{}
}

func New() *Client {
	return &Client{
		HTTP: NewHTTP(15 * time.Second),
	}
}

// NewSerial waits for response headers before admitting another request.
func NewSerial() *Client {
	c := New()
	c.gate = make(chan struct{}, 1)
	return c
}

func (c *Client) Available() error { return c.Budget.Check(time.Now(), false) }

func (c *Client) Get(ctx context.Context, target string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	return c.Do(req)
}

func (c *Client) Do(req *http.Request) (*http.Response, error) {
	req.Header.Set("User-Agent", ChromeUA)
	ctx := req.Context()
	if c.gate != nil {
		select {
		case c.gate <- struct{}{}:
			defer func() { <-c.gate }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	// A canceled caller may have acquired the gate just as it became free.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := c.Budget.Check(time.Now(), true); err != nil {
		return nil, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		// A transport error may include the URL and private search terms.
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, context.DeadlineExceeded
		}
		return nil, errors.New("upstream connection failed")
	}
	if err = c.Budget.Observe(time.Now(), resp.StatusCode, resp.Header); err != nil {
		_ = resp.Body.Close()
		return nil, err
	}
	return resp, nil
}
