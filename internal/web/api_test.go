// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFormParsingBeforeDispatch(t *testing.T) {
	search := &searchStub{}
	h, _ := setup(t, testOptions{search: search})
	for _, path := range []string{"/search", "/api/search"} {
		for _, tc := range []struct {
			body   string
			status int
		}{
			{"q=valid&extra=%xx", http.StatusBadRequest},
			{"q=valid&extra=" + strings.Repeat("a", maxFormBytes), http.StatusRequestEntityTooLarge},
		} {
			r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(tc.body))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.status || search.calls != 0 {
				t.Fatalf("%s: status %d, calls %d", path, w.Code, search.calls)
			}
			if path == "/api/search" {
				var result response
				if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.Message == "" {
					t.Fatalf("invalid API error: %s", w.Body)
				}
			}
		}
	}

	var body strings.Builder
	form := multipart.NewWriter(&body)
	if err := form.WriteField("q", "valid"); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/search", strings.NewReader(body.String()))
	r.Header.Set("Content-Type", form.FormDataContentType())
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusSeeOther || search.calls != 1 {
		t.Fatalf("multipart search: status %d, calls %d", w.Code, search.calls)
	}
}
