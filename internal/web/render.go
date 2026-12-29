// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"bytes"
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/yuin/goldmark"
	"go.uber.org/zap"

	"v2archive/internal/archive"
	"v2archive/internal/v2ex"
)

type page struct {
	About                       template.HTML
	Home                        bool
	Search                      searchPage
	List                        v2ex.TopicList
	Prefs                       preferences
	Robots                      string
	Return, SettingsURL         string
	Title, Theme, Path          string
	Message, Input, Action, Key string
	ID                          int64
	Number                      int
	Thread                      archive.Page

	highlightedBlocks, highlightedBytes int
}

func (p *page) CanAppend() bool {
	return p.Prefs.Infinite && !p.Thread.Incomplete && p.Thread.Page > 0 && p.Thread.Page < p.Thread.Pages
}

func parseTemplates() *template.Template {
	funcs := template.FuncMap{
		"asset":        assetURL,
		"pagination":   pagination,
		"totalCount":   totalCount,
		"split":        strings.Split,
		"outdatedDays": outdatedDays,
		"next":         func(n int) int { return n + 1 },
		"prev":         func(n int) int { return n - 1 },
		"avatar":       avatar,
		"mobileAvatar": mobileAvatar,
		"threadRows":   threadRows,
	}
	return template.Must(template.New("").Funcs(funcs).ParseFS(assets, "templates/*.html"))
}

func renderAbout() template.HTML {
	var about bytes.Buffer
	if err := goldmark.Convert(aboutMarkdown, &about); err != nil {
		panic(err)
	}
	return template.HTML(about.String())
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, name string, p page) {
	p.Home = name == "home"
	p.Robots = w.Header().Get("X-Robots-Tag")
	p.Prefs = readPreferences(r)

	if name == "topic" || name == "replies" {
		created := p.Thread.Topic.Created
		waybackAt := time.Unix(created, 0).UTC().AddDate(10, 0, 0)
		p.Prefs.Wayback = p.Prefs.Wayback && created > 0 && !time.Now().Before(waybackAt)
	}
	p.Path = returnPath(r.URL.RequestURI())
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		p.Path = "/"
	}
	if name == "settings" {
		p.SettingsURL = settingsURL(p.Return)
	} else {
		p.SettingsURL = settingsURL(p.Path)
	}
	p.Theme = "auto"
	if c, err := r.Cookie("theme"); err == nil && (c.Value == "light" || c.Value == "dark") {
		p.Theme = c.Value
	}
	if isAPI(r) {
		s.renderAPI(w, status, name, p)
		return
	}
	if p.Home || name == "search" || name == "list" {
		p.Key = s.siteKey
	}
	var b bytes.Buffer
	if err := s.templates.ExecuteTemplate(&b, name, &p); err != nil {
		zap.L().Error("render page", zap.Error(err))
		http.Error(w, "页面渲染失败", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", contentSecurityPolicy(name, p.Key != "", p.Prefs))
	w.Header().Set("X-DNS-Prefetch-Control", "off")
	w.WriteHeader(status)
	_, _ = b.WriteTo(w)
}

func contentSecurityPolicy(name string, turnstile bool, prefs preferences) string {
	csp := "default-src 'none'; style-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'; img-src 'self'"
	topic := name == "topic" || name == "replies"
	switch {
	case topic && prefs.ExternalImages:
		csp += " https: http:"
	case topic:
		csp += " https://cdn.v2ex.com https://i.v2ex.co https://i.imgur.com https://imgur.com"
	case name == "list":
		csp += " https://cdn.v2ex.com"
	}
	csp += "; connect-src 'self'; script-src 'self'"
	if turnstile {
		csp += " https://challenges.cloudflare.com; frame-src https://challenges.cloudflare.com"
	} else if topic && prefs.YouTube {
		csp += "; frame-src https://www.youtube-nocookie.com"
	}
	return csp
}

// V2EX shows the notice once 32 full days have elapsed since publication.
func outdatedDays(created int64) int64 {
	days := int64(time.Since(time.Unix(created, 0)) / (24 * time.Hour))
	if days < 32 {
		return 0
	}
	return days
}

type displayTime struct {
	ISO, Full, Label string
}

func (p *page) Timestamp(unix int64) displayTime {
	t := time.Unix(unix, 0).UTC()
	full := t.Format("2006-01-02 15:04:05 UTC")
	label := full
	if p.Prefs.Relative {
		label = relativeTime(time.Since(t))
	}
	return displayTime{ISO: t.Format(time.RFC3339), Full: full, Label: label}
}

func relativeTime(age time.Duration) string {
	suffix := "前"
	if age < 0 {
		suffix = "后"
	}
	seconds := int64(age.Abs() / time.Second)
	if seconds < 10 {
		return "刚刚"
	}
	for _, unit := range []struct {
		size int64
		name string
	}{{31536000, "年"}, {2592000, "个月"}, {86400, "天"}, {3600, "小时"}, {60, "分钟"}} {
		if seconds >= unit.size {
			return strconv.FormatInt(seconds/unit.size, 10) + " " + unit.name + suffix
		}
	}
	return strconv.FormatInt(seconds, 10) + " 秒" + suffix
}
