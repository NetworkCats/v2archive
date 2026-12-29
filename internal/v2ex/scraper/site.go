// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package scraper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"v2archive/internal/limit"
	"v2archive/internal/upstream"
	"v2archive/internal/v2ex"
)

var (
	signoutLink = regexp.MustCompile(`/signout\?once=([0-9]+)`)
	onceValue   = regexp.MustCompile(`^[0-9]+$`)
)

func (c *Client) ensureLogin(ctx context.Context) error {
	if !c.expired && c.hasLogin() {
		return nil
	}
	if c.expired || len(c.session.Cookies) > 0 {
		// The server may already have discarded the session.
		if onceValue.MatchString(c.session.Once) {
			var rate *limit.RateLimit
			_, err := c.request(ctx, http.MethodGet, "/signout?once="+c.session.Once, nil)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if errors.Is(err, v2ex.ErrForbidden) || errors.As(err, &rate) {
				return err
			}
		}
		c.reset()
		c.persist()
	}
	c.expired = false
	if err := c.login(ctx); err != nil {
		c.reset()
		return err
	}
	c.persist()
	return nil
}

func (c *Client) login(ctx context.Context) error {
	if _, err := c.request(ctx, http.MethodGet, "/signin", nil); err != nil {
		return err
	}
	data, err := c.request(ctx, http.MethodPost, "/auth/solana/nonce", nil)
	if err != nil {
		return err
	}
	payload, err := c.wallet.sign(data, time.Now())
	if err != nil {
		return err
	}
	data, err = c.request(ctx, http.MethodPost, "/auth/solana", payload)
	if err != nil {
		return err
	}
	var result struct{ Success bool }
	if json.Unmarshal(data, &result) != nil || !result.Success {
		return errLogin
	}
	// Follow the wallet sign-in flow to collect the session cookie and logout token.
	_, err = c.document(ctx, "/")
	return err
}

func (c *Client) request(ctx context.Context, method, path string, payload []byte) ([]byte, error) {
	// Rebuild the request on each attempt so POST bodies and cookies are fresh.
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		data, err := c.requestOnce(ctx, method, path, payload)
		var rate *limit.RateLimit
		if !errors.As(err, &rate) {
			return data, err
		}
		if deadline, ok := ctx.Deadline(); ok && rate.Wait >= time.Until(deadline) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(rate.Wait):
		}
	}
}

func setWebHeaders(req *http.Request) {
	h := req.Header
	h.Set("Sec-CH-UA", upstream.ChromeBrands)
	h.Set("Sec-CH-UA-Mobile", "?0")
	h.Set("Sec-CH-UA-Platform", `"macOS"`)
	h.Set("Accept-Language", "zh-CN,zh;q=0.9")
	h.Set("Accept-Encoding", "gzip, deflate, br, zstd")

	if req.Method == http.MethodPost {
		h.Set("Origin", edge)
		h.Set("Referer", edge+"/signin")
		h.Set("Sec-Fetch-Site", "same-origin")
		h.Set("Sec-Fetch-Mode", "cors")
		h.Set("Sec-Fetch-Dest", "empty")
		h.Set("Priority", "u=1, i")
		// Only the nonce fetch specifies Accept in the sign-in script.
		if req.URL.Path == "/auth/solana/nonce" {
			h.Set("Accept", "application/json")
		} else {
			h.Set("Accept", "*/*")
			h.Set("Content-Type", "application/json")
		}
		return
	}

	h.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,image/apng,*/*;q=0.8,application/signed-exchange;v=b3;q=0.7")
	h.Set("Upgrade-Insecure-Requests", "1")
	h.Set("Sec-Fetch-Mode", "navigate")
	h.Set("Sec-Fetch-Dest", "document")
	h.Set("Priority", "u=0, i")
	if req.URL.Path == "/" {
		// The sign-in script navigates here without a user gesture.
		h.Set("Sec-Fetch-Site", "same-origin")
		h.Set("Referer", edge+"/signin")
		return
	}
	h.Set("Sec-Fetch-User", "?1")
	if page, _ := strconv.Atoi(req.URL.Query().Get("p")); page > 1 {
		h.Set("Sec-Fetch-Site", "same-origin")
		h.Set("Referer", edge+pagePath(req.URL.Path, page-1))
	} else {
		h.Set("Sec-Fetch-Site", "none")
	}
}

func (c *Client) requestOnce(ctx context.Context, method, path string, payload []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, edge+path, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	setWebHeaders(req)
	resp, err := c.upstream.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	c.state.Lock()
	c.remember(resp.Cookies())
	c.state.Unlock()
	// Access denial alone says nothing about the validity of the session.
	if resp.StatusCode == http.StatusForbidden {
		return nil, v2ex.ErrForbidden
	}
	if resp.StatusCode == http.StatusNotFound && strings.HasPrefix(path, "/t/") {
		return nil, v2ex.ErrMissing
	}
	if resp.StatusCode != http.StatusOK {
		loc, _ := resp.Location()
		if resp.StatusCode == http.StatusUnauthorized || (loc != nil && loc.Path == "/signin") {
			c.state.Lock()
			c.expired = true
			c.state.Unlock()
			return nil, errLogin
		}
		return nil, fmt.Errorf("V2EX web status %d", resp.StatusCode)
	}
	const maxSize = 16 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	if err != nil || len(data) > maxSize {
		return nil, v2ex.ErrIncomplete
	}
	return data, nil
}

func (c *Client) page(ctx context.Context, path string) (*goquery.Document, error) {
	for {
		if err := c.lifecycle.Acquire(ctx, 1); err != nil {
			return nil, err
		}
		c.state.Lock()
		ready := !c.expired && c.hasLogin()
		c.state.Unlock()
		if ready {
			break
		}
		c.lifecycle.Release(1)
		if err := c.SignIn(ctx); err != nil {
			return nil, fmt.Errorf("session: %w", err)
		}
	}
	defer c.lifecycle.Release(1)
	doc, err := c.document(ctx, path)
	c.state.Lock()
	defer c.state.Unlock()
	if err == nil && c.dirty {
		c.persist()
	}
	return doc, err
}

func (c *Client) document(ctx context.Context, path string) (*goquery.Document, error) {
	data, err := c.request(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, v2ex.ErrIncomplete
	}
	tools := doc.Find("#Top .tools")
	link := tools.Find("a[onclick*='/signout?once='],a[href*='/signout?once=']").First()
	match := signoutLink.FindStringSubmatch(link.AttrOr("onclick", "") + " " + link.AttrOr("href", ""))
	c.state.Lock()
	defer c.state.Unlock()
	if c.expired || !c.hasLogin() || tools.Find("a[href*='/signin']").Length() > 0 || doc.Find("form[action*='/signin']").Length() > 0 {
		c.expired = true
		return nil, errLogin
	}
	if len(match) > 0 && c.session.Once != match[1] {
		c.dirty = true
		c.session.Once = match[1]
	}
	return doc, nil
}
