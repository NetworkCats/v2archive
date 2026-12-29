// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"net/url"
	"slices"
	"strings"
	"testing"

	"v2archive/internal/v2ex"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

func checkExternalLink(t *testing.T, n *html.Node) {
	t.Helper()
	if attr(n, "target") != "_blank" {
		t.Errorf("%s: external link does not open in a new tab", attr(n, "href"))
	}
	rel := strings.Fields(attr(n, "rel"))
	for _, token := range []string{"nofollow", "noopener", "noreferrer"} {
		if !slices.Contains(rel, token) {
			t.Errorf("%s: missing %s in rel=%v", attr(n, "href"), token, rel)
		}
	}
	if slices.Contains(rel, "opener") {
		t.Errorf("%s: preserved untrusted opener", attr(n, "href"))
	}
}

func TestContentPolicy(t *testing.T) {
	post := v2ex.Post{HTML: `
		<img src="//i.v2ex.co/a.png" srcset="https://example.org/x">
		<img src="http://i.imgur.com/b.png" onerror="alert(1)">
		<img src="https://i.imgur.com.invalid/c.png">
		<iframe src="//example.org/embed"></iframe>
		<a href="javascript:alert(1)">link</a><script>alert(1)</script>`}
	doc, err := html.Parse(strings.NewReader(string((&page{}).Content(post))))
	if err != nil {
		t.Fatal(err)
	}

	var images, links int
	for n := range doc.Descendants() {
		switch n.DataAtom {
		case atom.Script:
			t.Fatal("script survived filtering")
		case atom.Img:
			src, err := url.Parse(attr(n, "src"))
			if err != nil || src.Scheme != "https" || (src.Host != "i.v2ex.co" && src.Host != "i.imgur.com") {
				t.Fatalf("unsafe image: %v", n.Attr)
			}
			if attr(n, "referrerpolicy") != "no-referrer" || attr(n, "srcset") != "" || attr(n, "onerror") != "" {
				t.Fatalf("unsafe attributes: %v", n.Attr)
			}
			images++
		case atom.A:
			checkExternalLink(t, n)
			if href := attr(n, "href"); href != "https://i.imgur.com.invalid/c.png" && href != "https://example.org/embed" {
				t.Fatalf("unexpected link: %v", n.Attr)
			}
			links++
		}
	}
	if images != 2 || links != 2 {
		t.Fatalf("got %d images and %d links", images, links)
	}
}

func TestCodeBlockSanitization(t *testing.T) {
	post := v2ex.Post{HTML: `<pre><code class="button lang-C++ hljs" data-highlighted="yes" onclick="alert(1)">&lt;script&gt; &amp; x</code></pre>`}
	doc, err := html.Parse(strings.NewReader(string((&page{}).Content(post))))
	if err != nil {
		t.Fatal(err)
	}
	for n := range doc.Descendants() {
		if n.DataAtom != atom.Code {
			continue
		}
		if n.Parent.DataAtom != atom.Pre || len(n.Attr) != 1 || attr(n, "class") != "language-cpp" {
			t.Fatalf("unexpected code block: %v", n.Attr)
		}
		if c := n.FirstChild; c == nil || c.Type != html.TextNode || c.NextSibling != nil || c.Data != "<script> & x" {
			t.Fatal("code did not survive as literal text")
		}
		return
	}
	t.Fatal("missing code block")
}

func TestExternalImageFallback(t *testing.T) {
	post := v2ex.Post{HTML: `
		<a href="https://example.org/full"><img src="//img.example.org/p?a=1&amp;b=2"
			alt="&quot; onerror=&quot;alert(1)" srcset="https://example.org/other"></a>
		<img src="javascript:alert(1)">
		<span data-external-image="https://forged.example.org"></span>`}
	for _, enabled := range []bool{false, true} {
		body := string((&page{Prefs: preferences{ExternalImages: enabled}}).Content(post))
		doc, err := html.Parse(strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		const src = "https://img.example.org/p?a=1&b=2"
		const alt = `" onerror="alert(1)`
		var images, links int
		for n := range doc.Descendants() {
			if attr(n, "srcset") != "" || attr(n, "onerror") != "" || attr(n, "data-external-image") != "" {
				t.Fatalf("unexpected image attribute: %v", n.Attr)
			}
			switch n.DataAtom {
			case atom.A:
				links++
				checkExternalLink(t, n)
				if attr(n, "href") != "https://example.org/full" {
					t.Fatal("image did not retain the original link")
				}
				if !enabled && (n.FirstChild == nil || n.FirstChild.Data != alt+" · "+src) {
					t.Fatal(body)
				}
			case atom.Img:
				images++
				if !enabled || n.Parent.DataAtom != atom.A || attr(n, "src") != src ||
					attr(n, "alt") != alt+" · "+src || attr(n, "referrerpolicy") != "no-referrer" || attr(n, "loading") != "lazy" {
					t.Fatal(body)
				}
			}
		}
		if links != 1 || (enabled && images != 1) {
			t.Fatal(body)
		}
	}
}

func TestAvatarOrigin(t *testing.T) {
	src := avatar("//cdn.v2ex.com/gravatar/avatar?s=48&d=identicon")
	if got := mobileAvatar(src, 24); got != "https://cdn.v2ex.com/gravatar/avatar?d=identicon&s=24" {
		t.Fatalf("unexpected mobile avatar: %s", got)
	}
	for _, src := range []string{
		"https://cdn.v2ex.com.invalid/gravatar/avatar?s=48",
		"https://cdn.v2ex.com@example.org/other.png",
		"https://example.org@cdn.v2ex.com/gravatar/avatar",
	} {
		if got := avatar(src); got != assetURL("harpdarp.svg") || mobileAvatar(got, 24) != "" {
			t.Errorf("unexpected avatar for %q: %s", src, got)
		}
	}
}

func TestHighlightedCode(t *testing.T) {
	const code = `func main() { println("&lt;script&gt; &amp;") }`
	view := page{Prefs: preferences{CodeHighlight: true}}
	for _, raw := range []string{
		`<pre class="language-go">` + code + `</pre>`,
		`<pre class="lang-go"><code>` + code + `</code></pre>`,
		`<pre><code class="language-go">` + code + `</code></pre>`,
	} {
		body := string(view.Content(v2ex.Post{HTML: raw}))
		doc, err := html.Parse(strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		var text strings.Builder
		for n := range doc.Descendants() {
			if n.Type == html.TextNode {
				text.WriteString(n.Data)
			}
		}
		if text.String() != `func main() { println("<script> &") }` || !strings.Contains(body, `<span class="keyword">func</span>`) {
			t.Fatal(body)
		}
	}
	for _, raw := range []string{
		`<pre><code class="language-unknown">` + code + `</code></pre>`,
		`<code class="language-go">` + code + `</code>`,
		`<pre class="language-go"><a href="https://example.com/">func</a></pre>`,
		`<pre class="language-go">` + strings.Repeat(code, 1024) + `</pre>`,
	} {
		post := v2ex.Post{HTML: raw}
		if view.Content(post) != (&page{}).Content(post) {
			t.Fatal("unexpected change to unsupported or rich code")
		}
	}
}
