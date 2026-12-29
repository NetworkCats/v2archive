// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package turnstile validates single-use tokens with Cloudflare Siteverify.
package turnstile

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"v2archive/internal/upstream"
)

// Cloudflare's public, always-pass test credentials.
const (
	testSiteKey = "1x00000000000000000000AA"
	testSecret  = "1x0000000000000000000000000000000AA"
)

type Verifier struct {
	dev     bool
	SiteKey string
	secret  string
	client  *http.Client
}

func New(key, secret string, dev bool) (*Verifier, error) {
	if dev {
		key, secret = testSiteKey, testSecret
	}
	if (key == "") != (secret == "") {
		return nil, errors.New("set both TURNSTILE_SITE_KEY and TURNSTILE_SECRET_KEY, or neither")
	}
	return &Verifier{
		SiteKey: key, secret: secret, dev: dev,
		client: upstream.NewHTTP(8 * time.Second),
	}, nil
}

func (v *Verifier) Verify(ctx context.Context, token, action string) (bool, error) {
	if v.SiteKey == "" {
		return true, nil
	}
	if token == "" || len(token) > 2048 {
		return false, nil
	}
	values := url.Values{"secret": {v.secret}, "response": {token}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://challenges.cloudflare.com/turnstile/v0/siteverify", strings.NewReader(values.Encode()))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := v.client.Do(req)
	if err != nil {
		return false, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return false, errors.New("siteverify unavailable")
	}
	var result struct {
		Success bool
		Action  string
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 16384)).Decode(&result); err != nil {
		return false, err
	}
	// Siteverify omits action for official test tokens.
	return result.Success && (v.dev || result.Action == action), nil
}
