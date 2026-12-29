// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"maps"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/PuerkitoBio/goquery"
)

func TestStaticVersion(t *testing.T) {
	files := fstest.MapFS{
		"static/style.css": {Data: []byte(`body { mask: url("logo.svg"); }`)},
		"static/logo.svg":  {Data: []byte("<svg/>")},
	}
	before := buildStaticPaths(files)
	if !maps.Equal(before, buildStaticPaths(files)) {
		t.Fatal("unchanged assets generated different URLs")
	}
	files["static/logo.svg"].Data = []byte(`<svg width="16"/>`)
	after := buildStaticPaths(files)
	style, err := url.Parse(after["style.css"])
	if err != nil {
		t.Fatal(err)
	}
	logo := style.ResolveReference(&url.URL{Path: "logo.svg"})
	if logo.Path != after["logo.svg"] || logo.Path == before["logo.svg"] {
		t.Fatal("relative CSS URL did not resolve to the updated logo")
	}
}

func TestStaticCache(t *testing.T) {
	h, _ := setup(t, testOptions{})
	home := request(t, h, "GET", "/", nil, http.StatusOK)
	doc, err := goquery.NewDocumentFromReader(home.Body)
	if err != nil {
		t.Fatal(err)
	}
	path, ok := doc.Find(`link[rel="stylesheet"]`).First().Attr("href")
	if !ok || !strings.HasPrefix(path, "/static/") {
		t.Fatal("missing local stylesheet")
	}
	w := request(t, h, "GET", path, nil, http.StatusOK)
	if !strings.HasPrefix(w.Header().Get("Content-Type"), "text/css") || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("%s: expected immutable stylesheet, got %v", path, w.Header())
	}
	request(t, h, "GET", "/static/old/harpdarp.svg?icon", nil, http.StatusNotFound)
	request(t, h, "GET", "/static/harpdarp.svg", nil, http.StatusNotFound)
}
