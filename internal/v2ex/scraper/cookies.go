// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package scraper

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"go.uber.org/zap"
	"golang.org/x/net/publicsuffix"
)

var siteURL = &url.URL{Scheme: "https", Host: "edge.v2ex.com", Path: "/"}

// The standard jar enforces scope and expiry but does not expose expiry dates
// on reads. Retain the original persistent login cookies for restarts.
type session struct {
	Address string
	Once    string
	Cookies map[string]*http.Cookie
}

func (c *Client) reset() {
	jar, _ := cookiejar.New(&cookiejar.Options{PublicSuffixList: publicsuffix.List})
	c.upstream.HTTP.Jar = jar
	c.session = session{Address: c.wallet.address, Cookies: make(map[string]*http.Cookie)}
}

func (c *Client) restore() error {
	c.reset()
	if c.path == "" {
		return nil
	}
	data, err := os.ReadFile(c.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var saved session
	if json.Unmarshal(data, &saved) != nil || saved.Address != c.wallet.address || saved.Cookies == nil {
		return nil
	}
	for name, cookie := range saved.Cookies {
		if cookie == nil || name != cookie.Name || !loginCookie(name) || cookie.Expires.IsZero() || cookie.MaxAge != 0 {
			return nil
		}
	}
	c.session = saved
	for _, cookie := range saved.Cookies {
		c.upstream.HTTP.Jar.SetCookies(siteURL, []*http.Cookie{cookie})
	}
	return nil
}

func loginCookie(name string) bool {
	return name == "A2" || name == "A2O" || name == "PB3_SESSION"
}

func (c *Client) hasLogin() bool {
	active := make(map[string]bool)
	for _, cookie := range c.upstream.HTTP.Jar.Cookies(siteURL) {
		active[cookie.Name] = cookie.Value != ""
	}
	for name := range c.session.Cookies {
		if !active[name] {
			return false
		}
	}
	return active["A2"]
}

func (c *Client) remember(cookies []*http.Cookie) {
	for _, cookie := range cookies {
		if !loginCookie(cookie.Name) {
			continue
		}
		c.dirty = true
		if cookie.MaxAge > 0 {
			cookie.Expires = time.Now().Add(time.Duration(cookie.MaxAge) * time.Second)
			cookie.MaxAge = 0
		}
		if cookie.MaxAge < 0 || cookie.Expires.IsZero() {
			if cookie.MaxAge < 0 && c.session.Cookies[cookie.Name] != nil {
				c.expired = true
			}
			delete(c.session.Cookies, cookie.Name)
			continue
		}
		c.session.Cookies[cookie.Name] = cookie
	}
}

func (c *Client) persist() {
	c.dirty = false
	if c.path == "" {
		return
	}
	if err := c.session.save(c.path); err != nil {
		zap.L().Warn("could not persist V2EX session")
	}
}

func (ss session) save(path string) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".v2archive-session-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	if err := json.NewEncoder(f).Encode(ss); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
