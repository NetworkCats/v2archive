// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package scraper reads node lists, topics and replies from authenticated V2EX pages.
package scraper

import (
	"context"
	"errors"
	"math"
	"strconv"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/sync/semaphore"

	"v2archive/internal/upstream"
	"v2archive/internal/v2ex"
)

const webFetchTimeout = 40 * time.Second
const listPath = "/go/flamewar"

// Readers take one permit each. Login takes all permits, with both waits
// interruptible by the request deadline.
const exclusiveSession = math.MaxInt64

// Ordinary requests share the HTTP pool and concurrency-safe cookie jar.
// Replacing a session requires exclusive access, including during sign-out.
type Client struct {
	upstream  *upstream.Client
	wallet    wallet
	path      string
	lifecycle *semaphore.Weighted
	state     sync.Mutex
	session   session
	expired   bool
	dirty     bool
}

func New(key, path string) (*Client, error) {
	w, err := parseWallet(key)
	if err != nil {
		return nil, err
	}
	c := &Client{upstream: upstream.New(), wallet: w, path: path, lifecycle: semaphore.NewWeighted(exclusiveSession)}
	c.upstream.Budget.IgnoreRemaining = true
	if err := c.restore(); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Client) SignIn(ctx context.Context) error {
	if err := c.lifecycle.Acquire(ctx, exclusiveSession); err != nil {
		return err
	}
	defer c.lifecycle.Release(exclusiveSession)
	return c.ensureLogin(ctx)
}

// Fetch reads one topic page and checks that the replies cover its bounds.
func (c *Client) Fetch(ctx context.Context, id int64, number int) (v2ex.Thread, error) {
	doc, err := c.fetchPage(ctx, "/t/"+strconv.FormatInt(id, 10), number)
	if err != nil {
		return v2ex.Thread{}, err
	}
	p, err := parsePage(doc, id, number)
	if err != nil {
		return v2ex.Thread{}, err
	}
	return p.thread(number)
}

// List uses the same authenticated session and request budget as topic reads.
func (c *Client) List(ctx context.Context, page int) (v2ex.TopicList, error) {
	doc, err := c.fetchPage(ctx, listPath, page)
	if err != nil {
		return v2ex.TopicList{}, err
	}
	return parseList(doc, page)
}

func pagePath(path string, number int) string {
	// V2EX redirects the bare node URL to ?p=1. Topic URLs can omit it.
	if path == listPath || number > 1 {
		return path + "?p=" + strconv.Itoa(number)
	}
	return path
}

// Only a rejected session warrants a second attempt. Both attempts and
// any wait for sign-in share a single deadline.
func (c *Client) fetchPage(ctx context.Context, path string, number int) (*goquery.Document, error) {
	ctx, cancel := context.WithTimeout(ctx, webFetchTimeout)
	defer cancel()
	path = pagePath(path, number)
	doc, err := c.page(ctx, path)
	if errors.Is(err, errLogin) {
		return c.page(ctx, path)
	}
	return doc, err
}
