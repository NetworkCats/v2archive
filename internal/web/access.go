// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"time"
)

func protect(next http.Handler) http.Handler {
	protected := http.NewCrossOriginProtection().Handler(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.URL.Path != "/" && r.URL.Path != "/about" {
			w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		}
		w.Header().Set("X-Frame-Options", "DENY")
		r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
		protected.ServeHTTP(w, r)
	})
}

func (s *Server) clientIP(r *http.Request) netip.Addr {
	peer, _ := netip.ParseAddrPort(r.RemoteAddr)
	ip := peer.Addr().Unmap()
	if s.config.TrustedProxy.Contains(ip) {
		if addr, err := netip.ParseAddr(r.Header.Get("X-Real-IP")); err == nil {
			return addr.Unmap()
		}
	}
	return ip
}

func (s *Server) limited(w http.ResponseWriter, r *http.Request, d time.Duration, msg string) {
	sec := strconv.Itoa(int(math.Ceil(d.Seconds())))
	w.Header().Set("Retry-After", sec)
	s.render(w, r, http.StatusTooManyRequests, "error", page{Message: msg + "，请在 " + sec + " 秒后重试。"})
}

// A concurrent visitor may have filled the cache while the user completed
// Turnstile. Still validate their submission and retain the resulting grant.
func (s *Server) needsAuthorization(r *http.Request, fetch bool) bool {
	return fetch || s.siteKey != "" && r.PostForm.Get("verify") == "1"
}

// Only POST requests can submit a token. Uncached pages also check existing
// grants on GET before contacting the upstream server.
func (s *Server) authorize(w http.ResponseWriter, r *http.Request, challenge page) bool {
	ip := s.clientIP(r)
	_, passed := s.verified.Get(ip)
	if !passed {
		challenge.Key = s.siteKey
	}
	if challenge.Key != "" && r.PostForm.Get("verify") != "1" {
		s.render(w, r, http.StatusOK, "challenge", challenge)
		return false
	}
	if !s.config.DevMode {
		var wait time.Duration
		var msg string
		switch challenge.Action {
		case "search":
			wait = s.searchVisitors.TakeWithLimits(ip, time.Now(), 20, 100)
			msg = "此 IP 的搜索请求过于频繁"
		case "list":
			wait = s.visitors.Take(ip, time.Now())
			msg = "此 IP 的帖子列表请求过于频繁"
		default:
			wait = s.visitors.Take(ip, time.Now())
			msg = "此 IP 的帖子请求过于频繁"
		}
		if wait > 0 {
			s.limited(w, r, wait, msg)
			return false
		}
	}
	if challenge.Key == "" {
		return true
	}
	valid, err := s.verify(r.Context(), r.PostForm.Get("cf-turnstile-response"), challenge.Action)
	if err != nil || !valid {
		challenge.Message = "验证失败，请重新完成验证。"
		s.render(w, r, http.StatusForbidden, "challenge", challenge)
		return false
	}
	if ip.IsValid() {
		s.verified.Put(ip, struct{}{})
	}
	return true
}
