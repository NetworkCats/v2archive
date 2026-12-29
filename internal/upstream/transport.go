// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package upstream

import (
	"crypto/x509"
	"net/http"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
	"github.com/bogdanfinn/fhttp/httptrace"
	tlsclient "github.com/bogdanfinn/tls-client"
	"github.com/bogdanfinn/tls-client/profiles"
	utls "github.com/bogdanfinn/utls"
)

// Keep net/http's cookie jar and redirect policy outside the TLS transport.
// Each service has its own connection pool and no implicit redirects.
func NewHTTP(timeout time.Duration) *http.Client {
	return newHTTP(timeout, nil)
}

func newHTTP(timeout time.Duration, roots *x509.CertPool) *http.Client {
	client, err := tlsclient.NewHttpClient(nil,
		tlsclient.WithTransportOptions(&tlsclient.TransportOptions{RootCAs: roots}),
		tlsclient.WithClientProfile(profiles.Chrome_144),
		tlsclient.WithRandomTLSExtensionOrder(),
		tlsclient.WithDisableHttp3(),
		tlsclient.WithNotFollowRedirects(),
		tlsclient.WithTimeoutMilliseconds(int(timeout.Milliseconds())),
	)
	if err != nil {
		panic(err) // Only static client options are used.
	}
	return &http.Client{
		Transport:     chromeTransport{client},
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

type chromeTransport struct{ tlsclient.HttpClient }

// Chrome orders author-specified fetch headers differently from navigation headers.
func chromeHeaderOrder(h fhttp.Header) []string {
	order := []string{"host", "connection"}
	switch {
	case h.Get("Sec-Fetch-Mode") == "navigate":
		order = append(order, "sec-ch-ua", "sec-ch-ua-mobile", "sec-ch-ua-platform", "accept-language",
			"upgrade-insecure-requests", "user-agent", "accept")
	case h.Get("Content-Type") == "application/json":
		order = append(order, "content-length", "sec-ch-ua-platform", "accept-language", "sec-ch-ua",
			"content-type", "sec-ch-ua-mobile", "user-agent", "accept", "origin")
	default:
		order = append(order, "content-length", "sec-ch-ua-platform", "accept-language", "accept",
			"sec-ch-ua", "user-agent", "sec-ch-ua-mobile", "origin")
	}
	return append(order, "sec-fetch-site", "sec-fetch-mode", "sec-fetch-user", "sec-fetch-dest",
		"referer", "accept-encoding", "cookie", "priority")
}

// fhttp calls GotConn after ALPN and before writing headers, including on reused connections.
func chromeRequest(r *fhttp.Request) *fhttp.Request {
	h := r.Header
	h[fhttp.HeaderOrderKey] = chromeHeaderOrder(h)
	trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
		conn, ok := info.Conn.(*utls.UConn)
		if !ok || conn.ConnectionState().NegotiatedProtocol == "h2" {
			return
		}
		h.Del("Priority")
		h.Set("Connection", "keep-alive")
		for _, key := range []string{"sec-ch-ua", "sec-ch-ua-mobile", "sec-ch-ua-platform"} {
			if values := h.Values(key); values != nil {
				h.Del(key)
				h[key] = values
			}
		}
	}}
	return r.WithContext(httptrace.WithClientTrace(r.Context(), trace))
}

func (t chromeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r, err := fhttp.NewRequestWithContext(req.Context(), req.Method, req.URL.String(), req.Body)
	if err != nil {
		return nil, err
	}
	if req.Body == http.NoBody {
		r.Body = nil
	}
	r.ContentLength, r.GetBody = req.ContentLength, req.GetBody
	r.Header = fhttp.Header(req.Header.Clone())
	r.Header.Set("User-Agent", ChromeUA)
	if r.Header.Get("Sec-CH-UA") == ChromeBrands {
		r = chromeRequest(r)
	}
	resp, err := t.Do(r)
	if err != nil {
		return nil, err
	}
	return &http.Response{
		Request: req, StatusCode: resp.StatusCode, Status: resp.Status,
		Proto: resp.Proto, ProtoMajor: resp.ProtoMajor, ProtoMinor: resp.ProtoMinor,
		Header: http.Header(resp.Header), Body: resp.Body, ContentLength: resp.ContentLength,
		Uncompressed: resp.Uncompressed, Close: resp.Close,
	}, nil
}
