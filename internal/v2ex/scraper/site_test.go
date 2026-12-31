// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package scraper

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mr-tron/base58"

	"v2archive/internal/limit"
	"v2archive/internal/v2ex"
)

const toolbar = `<div id="Top"><div class="tools"><a onclick="location.href='/signout?once=123'">登出</a></div></div>`
const topicHeader = `<link rel="canonical" href="https://www.v2ex.com/t/7">` + toolbar + `
<div id="Main"><div class="box">
<div class="header"><a href="/go/flamewar">水深火热</a><h1>Test</h1>
<div class="votes"><a class="vote"><li class="fa fa-chevron-up"></li> &nbsp;12</a> &nbsp;<a class="vote"><li class="fa fa-chevron-down"></li></a></div>
<small><a href="/member/OP">OP</a><span title="2026-12-25 07:23:05 +08:00"></span> · 417 次点击</small></div>
<div class="cell"><div class="topic_content">body</div></div>
<div class="subtle"><span class="fade"><span title="2026-12-25 08:11:13 +08:00"></span></span>
<div class="topic_content">extra</div></div>
<div class="topic_stats">417 次点击 &nbsp;∙&nbsp; 1 人收藏 &nbsp;∙&nbsp; 2 人感谢</div></div>
<div id="topic-replies"><div class="box reply-threads">
<div class="cell"><a class="tag">tag</a><span class="gray">3 条回复</span></div>`

func testPage(page int) string {
	out := topicHeader + fmt.Sprintf(`<input class="page_input" value="%d" max="2">`, page)
	row := func(n int, parent string) string {
		return fmt.Sprintf(`<div id="r_%d" class="cell">%s<strong><a href="/member/bob">bob</a></strong>
<span class="ago" title="2026-12-25 10:00:00 +08:00">1 天前 via iPhone</span>
<span><img alt="❤️">69</span><span class="no">%d</span>
<div class="reply_content"><p>reply</p></div></div>`, 100+n, parent, n)
	}
	if page == 1 {
		out += row(2, `<i class="reply-tree-join" data-for="101"></i>`) + row(1, "")
	} else {
		out += row(3, "")
	}
	return out + "</div></div></div>"
}

func challenge(now time.Time) string {
	return fmt.Sprintf(`{"domain":"edge.v2ex.com","uri":"https://edge.v2ex.com/signin","statement":"Sign in to V2EX with your Solana wallet.","version":"1","chainId":"mainnet","nonce":"abcd0123456789","issuedAt":%q,"expirationTime":%q}`, now.Format(time.RFC3339), now.Add(5*time.Minute).Format(time.RFC3339))
}

func TestSolanaChallenge(t *testing.T) {
	now := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	array, err := json.Marshal([ed25519.PrivateKeySize]byte(key))
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{base58.Encode(key), base58.Encode(key.Seed()), string(array)} {
		w, err := parseWallet(raw)
		if err != nil {
			t.Fatal(err)
		}
		payload, err := w.sign([]byte(challenge(now)), now)
		if err != nil {
			t.Fatal(err)
		}
		var result map[string]string
		if err = json.Unmarshal(payload, &result); err != nil {
			t.Fatal(err)
		}
		message := "edge.v2ex.com wants you to sign in with your Solana account:\n" + base58.Encode(pub) + "\n\nSign in to V2EX with your Solana wallet.\n\nURI: https://edge.v2ex.com/signin\nVersion: 1\nChain ID: mainnet\nNonce: abcd0123456789\nIssued At: 2026-12-25T00:00:00Z\nExpiration Time: 2026-12-25T00:05:00Z"
		sig, err := hex.DecodeString(result["signature"])
		if err != nil || result["message"] != message || result["mode"] != "siws" || result["public_key"] != base58.Encode(pub) || !ed25519.Verify(pub, []byte(message), sig) {
			t.Fatal("incorrect SIWS payload")
		}
		for _, bad := range []string{strings.ReplaceAll(challenge(now), "edge.v2ex.com", "example.com"), challenge(now.Add(-time.Hour)), strings.Replace(challenge(now), "Sign in", "Pay", 1)} {
			if _, err := w.sign([]byte(bad), now); err == nil {
				t.Fatal("signed invalid challenge")
			}
		}
	}
	key[63] ^= 1
	if _, err = parseWallet(base58.Encode(key)); err == nil {
		t.Fatal("accepted inconsistent keypair")
	}
}

func webResponse(body string, cookies ...string) *http.Response {
	return &http.Response{StatusCode: 200, Header: http.Header{"Set-Cookie": cookies}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestWebSession(t *testing.T) {
	path := filepath.Join(t.TempDir(), "archive.cookies")
	key := base58.Encode(make([]byte, 32))
	logins, logouts, pages := 0, 0, 0
	reject := false
	newClient := func() *Client {
		c, err := New(key, path)
		if err != nil {
			t.Fatal(err)
		}
		c.upstream.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host != "edge.v2ex.com" || r.URL.Scheme != "https" {
				t.Fatal("unexpected host")
			}
			switch r.Method + " " + r.URL.RequestURI() {
			case "GET /signin":
				if r.Header.Get("Cookie") != "" {
					t.Fatal("stale cookies")
				}
				return webResponse("login", "pre=one; Path=/; Secure"), nil
			case "POST /auth/solana/nonce":
				if r.Header.Get("Cookie") != "pre=one" || r.Referer() != edge+"/signin" || r.Header.Get("Accept") != "application/json" {
					t.Fatal("lost pre-login state")
				}
				return webResponse(challenge(time.Now().UTC())), nil
			case "POST /auth/solana":
				logins++
				if r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Origin") != edge {
					t.Fatal("expected same-origin JSON sign-in")
				}
				return webResponse(`{"success":true}`, "A2=ok; Domain=.v2ex.com; Path=/; Secure; HttpOnly; Max-Age=3600"), nil
			case "GET /":
				return webResponse(toolbar, "PB3_SESSION=session; Path=/; Secure; Max-Age=3600"), nil
			case "GET /signout?once=123":
				logouts++
				return webResponse("logout", "A2=; Path=/; Max-Age=0"), nil
			case "GET /t/7?p=1":
				pages++
				if _, err := r.Cookie("A2"); err != nil {
					t.Fatal("missing login")
				}
				if _, err := r.Cookie("PB3_SESSION"); err != nil {
					t.Fatal("missing session")
				}
				if reject {
					reject = false
					return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"/signin"}}, Body: http.NoBody}, nil
				}
				return webResponse(withDiscussion(ldFixture, dualPage(1))), nil
			default:
				t.Fatalf("unexpected request: %s", r.URL.Path)
				return nil, nil
			}
		})
		return c
	}
	c := newClient()
	if err := c.SignIn(t.Context()); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("session file permissions", err)
	}
	c = newClient()
	thread, err := c.Fetch(t.Context(), 7, 1)
	if err != nil {
		t.Fatal(err)
	}
	if logins != 1 || pages != 1 || !thread.Topic.Details.Native || len(thread.Replies) != 2 || thread.Replies[1].ID != 102 {
		t.Fatal("restored session did not fetch the first page")
	}
	reject = true
	if _, err := c.Fetch(t.Context(), 7, 1); err != nil || logins != 2 || logouts != 1 || pages != 3 {
		t.Fatal("did not renew rejected session", err, logins, logouts, pages)
	}
	c.upstream.HTTP.Jar.SetCookies(siteURL, []*http.Cookie{{Name: "PB3_SESSION", MaxAge: -1, Path: "/"}})
	if err := c.SignIn(t.Context()); err != nil || logins != 3 || logouts != 2 {
		t.Fatal("did not renew expired session", err)
	}
}

func signedInClient(t *testing.T) *Client {
	t.Helper()
	c, err := New(base58.Encode(make([]byte, 32)), "")
	if err != nil {
		t.Fatal(err)
	}
	c.upstream.HTTP.Jar.SetCookies(siteURL, []*http.Cookie{{Name: "A2", Value: "ok"}})
	return c
}

func TestWebFailure(t *testing.T) {
	guestPage := strings.Replace(testPage(1), toolbar, `<div id="Top"><div class="tools"><a href="/signin">登录</a></div></div>`, 1)
	for _, tc := range []struct {
		name  string
		body  string
		want  error
		calls int
	}{
		{"sign-in denied", "", v2ex.ErrForbidden, 1},
		{"guest page requires renewed login", guestPage, v2ex.ErrForbidden, 2},
		{"wrong node", strings.Replace(testPage(1), "/go/flamewar", "/go/go", 1), v2ex.ErrNode, 1},
		{"duplicate reply", strings.Replace(testPage(1), "r_102", "r_101", 1), v2ex.ErrIncomplete, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := signedInClient(t)
			if tc.body == "" {
				c.reset()
			}
			calls := 0
			c.upstream.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
				calls++
				switch r.URL.RequestURI() {
				case "/signin":
					return &http.Response{StatusCode: http.StatusForbidden, Body: http.NoBody}, nil
				case "/t/7?p=1":
					return webResponse(tc.body), nil
				default:
					t.Fatalf("unexpected request: %s", r.URL)
					return nil, nil
				}
			})
			got, err := c.Fetch(t.Context(), 7, 1)
			if !errors.Is(err, tc.want) || calls != tc.calls || got.Topic.ID != 0 || len(got.Replies) != 0 {
				t.Fatalf("got %v after %d requests, partial topic %d", err, calls, got.Topic.ID)
			}
		})
	}
}

func TestWebForbiddenPreservesSession(t *testing.T) {
	c := signedInClient(t)
	c.session.Once = "123"
	denied := true
	calls := 0
	c.upstream.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls++
		cookie, err := r.Cookie("A2")
		if r.URL.Path != "/t/7" || err != nil || cookie.Value != "ok" {
			t.Fatal("unexpected login, logout or lost session", r.URL.Path)
		}
		if r.URL.Query().Get("p") == "2" {
			if denied {
				return &http.Response{StatusCode: http.StatusForbidden, Body: http.NoBody}, nil
			}
			return webResponse(testPage(2)), nil
		}
		return webResponse(testPage(1)), nil
	})
	got, err := c.Fetch(t.Context(), 7, 2)
	if !errors.Is(err, v2ex.ErrForbidden) || len(got.Replies) != 0 || calls != 1 || c.expired || !c.hasLogin() {
		t.Fatal(calls, err)
	}
	denied = false
	if _, err := c.Fetch(t.Context(), 7, 2); err != nil || calls != 2 {
		t.Fatal(calls, err)
	}
}

func TestWebRateLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := signedInClient(t)
		start := time.Now()
		calls := 0
		c.upstream.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				// Successful web requests can carry exhausted quota headers.
				resp := webResponse(testPage(1))
				resp.Header.Set("X-Rate-Limit-Remaining", "0")
				resp.Header.Set("RateLimit-Reset", "3600")
				return resp, nil
			}
			if r.URL.RequestURI() != "/t/7?p=2" {
				t.Fatal("retry restarted pagination", r.URL)
			}
			switch calls {
			case 2:
				return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": {"10"}, "Ratelimit-Reset": {"120"}}, Body: http.NoBody}, nil
			case 3:
				if time.Since(start) != 10*time.Second {
					t.Fatal("ignored Retry-After")
				}
				return &http.Response{StatusCode: 429, Header: http.Header{"Ratelimit-Reset": {"5"}}, Body: http.NoBody}, nil
			default:
				return webResponse(testPage(2)), nil
			}
		})
		if _, err := c.Fetch(t.Context(), 7, 1); err != nil {
			t.Fatal(err)
		}
		got, err := c.Fetch(t.Context(), 7, 2)
		if err != nil || calls != 4 || len(got.Replies) != 1 || time.Since(start) != 15*time.Second {
			t.Fatal("expected retries of page two", calls, time.Since(start), err)
		}
	})
}

func TestWebRateLimitReplaysPost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := signedInClient(t)
		start := time.Now()
		calls := 0
		c.upstream.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
			calls++
			body, err := io.ReadAll(r.Body)
			if err != nil || string(body) != "payload" || r.Method != http.MethodPost || r.Header.Get("Cookie") != "A2=ok" {
				t.Fatal("invalid sign-in request", calls, err)
			}
			if calls == 1 {
				h := http.Header{"Retry-After": {start.Add(10 * time.Second).UTC().Format(http.TimeFormat)}}
				return &http.Response{StatusCode: 429, Header: h, Body: http.NoBody}, nil
			}
			return webResponse("ok"), nil
		})
		data, err := c.request(t.Context(), http.MethodPost, "/auth/solana", []byte("payload"))
		if err != nil || string(data) != "ok" || calls != 2 || time.Since(start) != 10*time.Second {
			t.Fatal("expected sign-in retry after HTTP date", calls, err)
		}
	})
}

func TestWebRateLimitCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := signedInClient(t)
		start := time.Now()
		calls := 0
		c.upstream.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": {"30"}}, Body: http.NoBody}, nil
			}
			return webResponse(testPage(calls - 1)), nil
		})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		time.AfterFunc(time.Second, cancel)
		if _, err := c.Fetch(ctx, 7, 1); !errors.Is(err, context.Canceled) || calls != 1 || time.Since(start) != time.Second {
			t.Fatal("wait was not canceled", calls, err)
		}
		if _, err := c.Fetch(t.Context(), 7, 1); err != nil || calls != 2 || time.Since(start) != 30*time.Second {
			t.Fatal("next request did not respect the remaining cooldown", calls, err)
		}
	})
}

func TestWebRateLimitBeyondDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := signedInClient(t)
		calls := 0
		c.upstream.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) {
			calls++
			if calls > 1 {
				t.Fatal("retried beyond the page deadline")
			}
			return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": {"120"}}, Body: http.NoBody}, nil
		})
		var rate *limit.RateLimit
		if _, err := c.Fetch(t.Context(), 7, 1); !errors.As(err, &rate) || rate.Wait != 2*time.Minute || calls != 1 {
			t.Fatal("expected web rate limit", calls, err)
		}
	})
}
