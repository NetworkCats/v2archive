// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package turnstile

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestVerify(t *testing.T) {
	if _, err := New("key", "", false); err == nil {
		t.Fatal("incomplete config accepted")
	}
	for _, tt := range []struct {
		name   string
		dev    bool
		result string
		want   bool
	}{
		{"archive", false, `{"success":true,"action":"archive"}`, true},
		{"wrong action", false, `{"success":true,"action":"refresh"}`, false},
		{"missing action", false, `{"success":true}`, false},
		{"test key", true, `{"success":true}`, true},
		{"rejected token", true, `{"success":false}`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			v, err := New("key", "secret", tt.dev)
			if err != nil {
				t.Fatal(err)
			}
			if tt.dev && v.SiteKey != testSiteKey {
				t.Fatal("development did not override site key")
			}
			v.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
				secret := "secret"
				if tt.dev {
					secret = testSecret
				}
				if r.Method != "POST" || r.URL.String() != "https://challenges.cloudflare.com/turnstile/v0/siteverify" || r.PostFormValue("secret") != secret || r.PostFormValue("response") != "token" || r.PostFormValue("remoteip") != "" {
					t.Fatal("invalid siteverify request")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tt.result))}, nil
			})
			if tt.want {
				if ok, err := v.Verify(t.Context(), "", "archive"); ok || err != nil {
					t.Fatal("missing token accepted")
				}
			}
			if ok, err := v.Verify(t.Context(), "token", "archive"); err != nil || ok != tt.want {
				t.Fatal(ok, err)
			}
		})
	}
}
