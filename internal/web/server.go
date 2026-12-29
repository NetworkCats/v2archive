// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package web serves the single-column V2EX frontend.
package web

import (
	"context"
	"embed"
	"html/template"
	"net/http"
	"net/netip"
	"time"

	"go.uber.org/zap"

	"v2archive/internal/limit"
	"v2archive/internal/reader"
	"v2archive/internal/ttlcache"
	"v2archive/internal/turnstile"
	"v2archive/internal/v2ex"
)

//go:embed templates/*.html static/* robots.txt
var assets embed.FS

//go:embed about.md
var aboutMarkdown []byte

type Config struct {
	TrustedProxy netip.Prefix
	DevMode      bool
}

type Server struct {
	handler       http.Handler
	config        Config
	templates     *template.Template
	reader        *reader.Reader
	searcher      Searcher
	searches      *ttlcache.Cache[string, searchPage]
	listRedirects *ttlcache.Cache[listRedirect, v2ex.TopicList]

	siteKey        string
	verify         func(context.Context, string, string) (bool, error)
	verified       *ttlcache.Cache[netip.Addr, struct{}]
	visitors       limit.Visitors
	searchVisitors limit.Visitors
}

// New builds the HTTP handler.
func New(pages *reader.Reader, searcher Searcher, verify *turnstile.Verifier, cfg Config) *Server {
	s := &Server{
		reader:        pages,
		searcher:      searcher,
		siteKey:       verify.SiteKey,
		verify:        verify.Verify,
		config:        cfg,
		templates:     parseTemplates(),
		verified:      ttlcache.New[netip.Addr, struct{}](30*time.Minute, 16384),
		searches:      ttlcache.New[string, searchPage](15*time.Minute, 512),
		listRedirects: ttlcache.New[listRedirect, v2ex.TopicList](30*time.Second, 256),
	}
	s.handler = protect(s.routes())
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /static/{version}/{name}", serveStatic)
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { s.render(w, r, http.StatusOK, "home", page{}) })
	aboutHTML := renderAbout()
	mux.HandleFunc("GET /about", func(w http.ResponseWriter, r *http.Request) {
		s.render(w, r, http.StatusOK, "about", page{Title: "关于", About: aboutHTML})
	})
	mux.HandleFunc("GET /settings", s.settings)
	post(mux, "/settings", s.saveSettings)
	mux.HandleFunc("GET /t/{id}", s.topic)
	post(mux, "/t/{id}", s.topic)
	mux.HandleFunc(repliesRoute, s.topic)
	post(mux, "/search", s.search)
	mux.HandleFunc("GET /search/{key}", s.results)
	mux.HandleFunc("GET /go/flamewar", s.list)
	post(mux, "/go/flamewar", s.list)
	mux.HandleFunc("GET /robots.txt", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, assets, "robots.txt")
	})
	return mux
}

func (s *Server) internal(w http.ResponseWriter, r *http.Request, err error) {
	zap.L().Error("cache operation failed", zap.Error(err))
	s.render(w, r, http.StatusInternalServerError, "error", page{Message: "读取或保存缓存失败，请稍后重试。"})
}
