// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"fmt"
	"html"
	"html/template"
	"net/url"
	"regexp"
	"strings"
	"time"

	"v2archive/internal/v2ex"

	dom "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

var origin = &url.URL{Scheme: "https", Host: "www.v2ex.com"}
var codeLanguage = regexp.MustCompile(`(?i)(?:^|\s)lang(?:uage)?-([a-z0-9_+-]+#?)(?:\s|$)`)

func external(raw string) *url.URL {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	u, err := origin.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
		return nil
	}
	return u
}

func avatar(src string) string {
	if u := external(src); u != nil && strings.EqualFold(u.Host, "cdn.v2ex.com") {
		u.Scheme = "https"
		return u.String()
	}
	return assetURL("harpdarp.svg")
}

// Only V2EX's Gravatar endpoint serves a different image at mobile sizes.
func mobileAvatar(src string, size int) string {
	u, err := url.Parse(src)
	if err != nil || !strings.EqualFold(u.Host, "cdn.v2ex.com") || !strings.HasPrefix(u.Path, "/gravatar/") {
		return ""
	}
	q := u.Query()
	q.Set("s", fmt.Sprint(size))
	u.RawQuery = q.Encode()
	return u.String()
}

func attr(n *dom.Node, key string) string {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == key {
			return a.Val
		}
	}
	return ""
}

type contentWriter struct {
	strings.Builder
	page    *page
	wayback string
	inCode  bool
}

// Rebuild the fragment from a small set of known elements. Upstream attributes
// never pass through verbatim, including srcset, styles and event handlers.
func (view *page) Content(p v2ex.Post) template.HTML {
	root := &dom.Node{Type: dom.ElementNode, Data: "div", DataAtom: atom.Div}
	nodes, err := dom.ParseFragment(strings.NewReader(p.HTML), root)
	b := contentWriter{page: view}
	if view.Prefs.Wayback && p.Created > 0 {
		// The topic's age enables rewriting, but replies can cite newer pages.
		stamp := time.Unix(p.Created, 0).UTC().Format("20060102150405")
		b.wayback = "https://web.archive.org/web/" + stamp + "/"
	}
	if err == nil {
		for _, n := range nodes {
			b.renderNode(n, false)
		}
	}
	if strings.TrimSpace(b.String()) == "" {
		b.Reset()
		for i, line := range strings.Split(p.Content, "\n") {
			if i > 0 {
				b.WriteString("<br>")
			}
			b.text(line)
		}
	}
	return template.HTML(b.String())
}

// Some archived posts contain an unlinked video URL on its own line.
func (b *contentWriter) text(raw string) {
	if strings.Contains(raw, "://") && !strings.ContainsAny(strings.TrimSpace(raw), " \t\n\r") {
		if u := external(raw); u != nil && youtubeVideo(u) != "" {
			b.startLink(u)
			b.WriteString(html.EscapeString(raw))
			b.endLink(u)
			return
		}
	}
	b.WriteString(html.EscapeString(raw))
}

func (b *contentWriter) renderNode(n *dom.Node, inLink bool) {
	if n.Type == dom.TextNode {
		if inLink || b.inCode {
			b.WriteString(html.EscapeString(n.Data))
		} else {
			b.text(n.Data)
		}
		return
	}
	if n.Type != dom.ElementNode || n.Namespace != "" {
		return
	}
	var link *url.URL
	tag := n.Data
	switch tag {
	case "script", "style", "template", "object", "noscript":
		return
	case "img":
		b.image(n, inLink)
		return
	case "input":
		if strings.EqualFold(attr(n, "type"), "checkbox") {
			for _, a := range n.Attr {
				if a.Key == "checked" {
					b.WriteString("☑ ")
					return
				}
			}
			b.WriteString("☐ ")
		}
		return
	case "br", "hr":
		b.WriteString("<" + tag + ">")
		return
	case "span":
		if attr(n, "class") == "reply-at" {
			b.WriteString(`<span class="reply-at">`)
		} else {
			tag = ""
		}
	case "pre", "code":
		// Keep only the Markdown language hint, never arbitrary classes.
		lang := language(n)
		if lang != "" {
			fmt.Fprintf(&b.Builder, `<%s class="language-%s">`, tag, lang)
		} else {
			b.WriteString("<" + tag + ">")
		}
		if code := b.page.highlight(n, lang); code != "" {
			b.WriteString(code)
			b.WriteString("</" + tag + ">")
			return
		}
	case "a":
		if u := external(attr(n, "href")); u != nil && !inLink {
			b.startLink(u)
			link = u
			inLink = true
		} else {
			tag = ""
		}
	case "iframe", "video", "audio":
		if u := external(attr(n, "src")); u != nil && !inLink {
			b.startLink(u)
			b.WriteString(html.EscapeString(u.String()))
			b.endLink(u)
		}
		return
	case "p", "div", "strong", "b", "em", "i", "del", "s", "u", "blockquote", "ul", "ol", "li",
		"kbd", "table", "thead", "tbody", "tfoot", "tr", "td", "th", "sup", "sub",
		"h1", "h2", "h3", "h4", "h5", "h6", "details", "summary", "mark":
		b.WriteString("<" + tag + ">")
	default:
		tag = ""
	}
	wasCode := b.inCode
	b.inCode = wasCode || tag == "pre" || tag == "code"
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		b.renderNode(c, inLink)
	}
	b.inCode = wasCode
	if link != nil {
		b.endLink(link)
	} else if tag != "" {
		b.WriteString("</" + tag + ">")
	}
}

func (b *contentWriter) startLink(u *url.URL) {
	href := u.String()
	if b.wayback != "" {
		host := "." + strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
		if !strings.HasSuffix(host, ".archive.org") && !strings.HasSuffix(host, ".v2ex.com") {
			href = b.wayback + href
		}
	}
	fmt.Fprintf(&b.Builder, `<a href="%s" target="_blank" rel="nofollow noopener noreferrer">`, html.EscapeString(href))
}

func (b *contentWriter) endLink(u *url.URL) {
	b.WriteString("</a>")
	if !b.page.Prefs.YouTube || b.inCode {
		return
	}
	if video := youtubeVideo(u); video != "" {
		// YouTube needs a Referer. Only send the origin, never the topic URL.
		fmt.Fprintf(&b.Builder, `<iframe class="youtube" title="YouTube 视频" loading="lazy" referrerpolicy="strict-origin" allow="encrypted-media; picture-in-picture; fullscreen" allowfullscreen src="https://www.youtube-nocookie.com/embed/%s"></iframe>`, html.EscapeString(video))
	}
}

func (b *contentWriter) image(n *dom.Node, inLink bool) {
	u := external(attr(n, "src"))
	alt := html.EscapeString(attr(n, "alt"))
	if u == nil {
		b.WriteString(alt)
		return
	}
	switch strings.ToLower(u.Host) {
	case "i.v2ex.co", "i.imgur.com", "imgur.com":
		u.Scheme = "https"
	default:
		if !inLink {
			b.startLink(u)
			defer b.WriteString("</a>")
		}
		if alt != "" {
			alt += " · "
		}
		alt += html.EscapeString(u.String())
		if !b.page.Prefs.ExternalImages {
			b.WriteString(alt)
			return
		}
	}
	fmt.Fprintf(&b.Builder, `<img src="%s" alt="%s" loading="lazy" referrerpolicy="no-referrer">`, html.EscapeString(u.String()), alt)
}
