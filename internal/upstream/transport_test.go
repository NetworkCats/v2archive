// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package upstream

import (
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bogdanfinn/tls-client/profiles"
)

func TestChromeTransport(t *testing.T) {
	if !strings.Contains(ChromeUA, "Chrome/"+profiles.Chrome_144.GetClientHelloId().Version+".") {
		t.Fatal("mismatched Chrome version")
	}
	for _, proto := range []string{"HTTP/2.0", "HTTP/1.1"} {
		t.Run(proto, func(t *testing.T) {
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil || string(body) != "payload" || r.UserAgent() != ChromeUA || r.Header.Get("Authorization") != "test" || r.Proto != proto {
					t.Error("unexpected request", r.Proto, r.UserAgent(), err)
				}
				if r.Header.Get("Sec-CH-UA") != ChromeBrands || !slices.Equal(r.Header.Values("Accept-Encoding"), []string{"gzip, deflate, br, zstd"}) {
					t.Error("unexpected browser headers", r.Header)
				}
				priority, connection := "u=1, i", ""
				if proto == "HTTP/1.1" {
					priority, connection = "", "keep-alive"
				}
				if r.Header.Get("Priority") != priority || r.Header.Get("Connection") != connection {
					t.Error("unexpected protocol headers", r.Header)
				}
				w.Header().Set("Content-Encoding", "zstd")
				w.Header().Set("Location", "/redirect")
				http.SetCookie(w, &http.Cookie{Name: "test", Value: "value"})
				w.WriteHeader(302)
				// A single uncompressed Zstandard block containing "test".
				_, _ = io.WriteString(w, "\x28\xb5\x2f\xfd\x00\x58\x21\x00\x00test")
			}))
			server.EnableHTTP2 = proto == "HTTP/2.0"
			server.TLS = &tls.Config{GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
				if !slices.Equal(hello.SupportedProtos, []string{"h2", "http/1.1"}) {
					t.Error(hello.SupportedProtos)
				}
				return nil, nil
			}}
			server.StartTLS()
			defer server.Close()
			roots := x509.NewCertPool()
			roots.AddCert(server.Certificate())
			client := newHTTP(5*time.Second, roots)
			defer client.CloseIdleConnections()
			req, err := http.NewRequestWithContext(t.Context(), "POST", server.URL, strings.NewReader("payload"))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "test")
			req.Header.Set("Sec-CH-UA", ChromeBrands)
			req.Header.Set("Accept-Encoding", "gzip, deflate, br, zstd")
			req.Header.Set("Priority", "u=1, i")
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != 302 || resp.Proto != proto || len(resp.Cookies()) != 1 {
				t.Fatal(resp.Status, resp.Proto)
			}
			if body, err := io.ReadAll(resp.Body); err != nil || string(body) != "test" {
				t.Fatalf("zstd response = %q, err = %v", body, err)
			}
		})
	}
}
