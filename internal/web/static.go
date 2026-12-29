// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"net/http"
)

var staticPaths = buildStaticPaths(assets)

// Version the directory as a unit so relative URLs in CSS share its version.
func buildStaticPaths(files fs.FS) map[string]string {
	entries, err := fs.ReadDir(files, "static")
	if err != nil {
		panic(err)
	}
	var manifest bytes.Buffer
	for _, entry := range entries {
		data, err := fs.ReadFile(files, "static/"+entry.Name())
		if err != nil {
			panic(err)
		}
		fmt.Fprintf(&manifest, "%s:%x\n", entry.Name(), sha256.Sum256(data))
	}
	digest := sha256.Sum256(manifest.Bytes())
	prefix := fmt.Sprintf("/static/%x/", digest[:12])
	paths := make(map[string]string, len(entries))
	for _, entry := range entries {
		paths[entry.Name()] = prefix + entry.Name()
	}
	return paths
}

func assetURL(name string) string {
	return staticPaths[name]
}

func serveStatic(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if r.URL.Path != assetURL(name) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeFileFS(w, r, assets, "static/"+name)
}
