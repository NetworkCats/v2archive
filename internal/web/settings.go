// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"v2archive/internal/v2ex"
)

type preferences struct {
	Infinite, Relative, Wayback                      bool
	Threaded, CodeHighlight, YouTube, ExternalImages bool
}

func readPreferences(r *http.Request) preferences {
	scroll, _ := r.Cookie("infinite")
	enabled := func(name string) bool {
		c, err := r.Cookie(name)
		return err != nil || c.Value != "0"
	}
	return preferences{
		Infinite:       scroll != nil && scroll.Value == "1",
		Relative:       enabled("relative"),
		Wayback:        enabled("wayback"),
		Threaded:       enabled("threaded"),
		CodeHighlight:  enabled("codeHighlight"),
		YouTube:        enabled("youtube"),
		ExternalImages: enabled("externalImages"),
	}
}

func (s *Server) settings(w http.ResponseWriter, r *http.Request) {
	dest := returnPath(r.URL.Query().Get("return"))
	s.render(w, r, http.StatusOK, "settings", page{Title: "设置", Return: dest})
}

func (s *Server) saveSettings(w http.ResponseWriter, r *http.Request) {
	reset := r.PostForm.Get("action") == "reset"
	theme := r.PostForm.Get("theme")
	if reset || theme == "" {
		theme = "auto"
	}
	if theme != "auto" && theme != "light" && theme != "dark" {
		formError(w, r, http.StatusBadRequest, "无效的颜色模式")
		return
	}
	setPreference(w, "theme", theme, theme != "auto")
	setPreference(w, "infinite", "1", !reset && r.PostForm.Has("infinite"))
	for _, name := range []string{"relative", "wayback", "threaded", "codeHighlight", "youtube", "externalImages"} {
		setPreference(w, name, "0", !reset && !r.PostForm.Has(name))
	}
	redirect(w, r, returnPath(r.PostForm.Get("return")))
}

// Store only non-default preferences. Reset removes the corresponding cookie.
func setPreference(w http.ResponseWriter, key, value string, enabled bool) {
	c := &http.Cookie{Name: key, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1}
	if enabled {
		c.Value = value
		c.MaxAge = 365 * 86400
	}
	http.SetCookie(w, c)
}

var searchPath = regexp.MustCompile(`^/search/[A-Z2-7]+$`)

func settingsURL(dest string) string {
	if dest == "" || dest == "/" {
		return "/settings"
	}
	return "/settings?return=" + url.QueryEscape(dest)
}

func returnPath(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.IsAbs() || u.Host != "" || u.User != nil {
		return "/"
	}
	switch u.Path {
	case "/go/flamewar":
		return u.Path + pageQuery(pageNumber(u))
	case "/about":
		return u.Path
	}
	if searchPath.MatchString(u.Path) {
		return u.Path
	}
	parts := strings.Split(u.Path, "/")
	if len(parts) != 3 || parts[0] != "" || parts[1] != "t" {
		return "/"
	}
	if _, ok := v2ex.ParseID(parts[2]); !ok {
		return "/"
	}
	return u.Path + pageQuery(pageNumber(u))
}

func pageNumber(u *url.URL) int64 {
	n, ok := v2ex.ParseID(u.Query().Get("p"))
	if !ok {
		return 1
	}
	return n
}

func pageQuery(n int64) string {
	if n > 1 {
		return "?p=" + strconv.FormatInt(n, 10)
	}
	return ""
}
