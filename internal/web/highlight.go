// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"html"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	dom "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

func language(n *dom.Node) string {
	match := codeLanguage.FindStringSubmatch(attr(n, "class"))
	if match == nil {
		return ""
	}
	lang := strings.ToLower(match[1])
	switch lang {
	case "c++":
		return "cpp"
	case "c#":
		return "csharp"
	}
	return lang
}

// Only highlight plain text blocks. Preserve inline code, links and rich markup.
func (p *page) highlight(n *dom.Node, lang string) string {
	if !p.Prefs.CodeHighlight {
		return ""
	}
	if n.DataAtom == atom.Code {
		if n.Parent == nil || n.Parent.DataAtom != atom.Pre {
			return ""
		}
		if lang == "" {
			lang = language(n.Parent)
		}
	}
	c := n.FirstChild
	if c == nil || c != n.LastChild || c.Type != dom.TextNode {
		return ""
	}
	// Bound lexer work across the topic, appendices and replies in one response.
	if len(c.Data) > 32<<10 || len(lang) > 64 || p.highlightedBlocks >= 64 || p.highlightedBytes+len(c.Data) > 128<<10 {
		return ""
	}
	p.highlightedBlocks++
	p.highlightedBytes += len(c.Data)
	var lexer chroma.Lexer
	if lang == "" {
		lexer = lexers.Analyse(c.Data)
	} else {
		lexer = lexers.Get(lang)
	}
	if lexer == nil {
		return ""
	}
	tokens, err := chroma.Coalesce(lexer).Tokenise(nil, c.Data)
	if err != nil {
		return ""
	}
	var out strings.Builder
	remaining := c.Data
	for token := tokens(); token != chroma.EOF; token = tokens() {
		// Fall back to the original text if a lexer changes the source.
		var ok bool
		remaining, ok = strings.CutPrefix(remaining, token.Value)
		if !ok {
			return ""
		}
		text := html.EscapeString(token.Value)
		if class := tokenClass(token.Type); class != "" {
			out.WriteString(`<span class="` + class + `">` + text + "</span>")
		} else {
			out.WriteString(text)
		}
	}
	if remaining != "" {
		return ""
	}
	return out.String()
}

func tokenClass(t chroma.TokenType) string {
	switch t.Category() {
	case chroma.Keyword:
		return "keyword"
	case chroma.Comment:
		return "comment"
	}
	switch t.SubCategory() {
	case chroma.LiteralNumber, chroma.NameVariable:
		return "number"
	case chroma.LiteralString:
		return "string"
	case chroma.NameFunction:
		return "function"
	case chroma.NameBuiltin:
		return "builtin"
	}
	switch t {
	case chroma.NameAttribute, chroma.NameConstant:
		return "number"
	case chroma.NameClass, chroma.GenericHeading:
		return "function"
	case chroma.NameTag, chroma.GenericInserted:
		return "tag"
	case chroma.GenericDeleted:
		return "keyword"
	}
	return ""
}
