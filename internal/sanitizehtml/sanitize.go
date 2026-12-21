// Package sanitizehtml strips active content from clipped article HTML while
// keeping a readable semantic subset (headings, paragraphs, lists, quotes,
// code, tables, links, and images).
package sanitizehtml

import (
	"bytes"
	"io"
	"net/url"
	"strings"

	"golang.org/x/net/html"
)

var allowedTags = map[string]bool{
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"p": true, "br": true, "hr": true,
	"ul": true, "ol": true, "li": true,
	"blockquote": true, "pre": true, "code": true,
	"table": true, "thead": true, "tbody": true, "tfoot": true, "tr": true, "th": true, "td": true, "caption": true,
	"a": true, "img": true,
	"strong": true, "b": true, "em": true, "i": true, "u": true, "s": true, "mark": true,
	"sub": true, "sup": true,
	"figure": true, "figcaption": true,
	"div": true, "span": true, "section": true, "article": true,
}

var voidTags = map[string]bool{
	"br": true, "hr": true, "img": true,
}

// Sanitize returns a safe HTML fragment. Scripts, event handlers, iframes,
// forms, and javascript: URLs are removed. Empty input returns "".
func Sanitize(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	doc, err := html.Parse(strings.NewReader("<div id=\"sparkkeep-root\">" + raw + "</div>"))
	if err != nil {
		return ""
	}
	root := findID(doc, "sparkkeep-root")
	if root == nil {
		return ""
	}
	var buf bytes.Buffer
	for c := root.FirstChild; c != nil; c = c.NextSibling {
		writeNode(&buf, c)
	}
	return strings.TrimSpace(buf.String())
}

// PlainText extracts visible text from HTML for triage / search.
func PlainText(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	doc, err := html.Parse(strings.NewReader("<div>" + raw + "</div>"))
	if err != nil {
		return stripTagsFallback(raw)
	}
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			t := strings.TrimSpace(n.Data)
			if t != "" {
				if b.Len() > 0 {
					b.WriteByte(' ')
				}
				b.WriteString(t)
			}
			return
		}
		if n.Type == html.ElementNode {
			switch strings.ToLower(n.Data) {
			case "script", "style", "noscript":
				return
			case "br", "p", "div", "li", "tr", "h1", "h2", "h3", "h4", "h5", "h6", "blockquote":
				if b.Len() > 0 {
					b.WriteByte('\n')
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return strings.TrimSpace(b.String())
}

func findID(n *html.Node, id string) *html.Node {
	if n.Type == html.ElementNode {
		for _, a := range n.Attr {
			if a.Key == "id" && a.Val == id {
				return n
			}
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if found := findID(c, id); found != nil {
			return found
		}
	}
	return nil
}

func writeNode(w io.Writer, n *html.Node) {
	switch n.Type {
	case html.TextNode:
		io.WriteString(w, html.EscapeString(n.Data))
	case html.ElementNode:
		tag := strings.ToLower(n.Data)
		if tag == "script" || tag == "style" || tag == "noscript" || tag == "iframe" ||
			tag == "object" || tag == "embed" || tag == "form" || tag == "input" ||
			tag == "button" || tag == "textarea" || tag == "select" || tag == "option" ||
			tag == "svg" || tag == "math" || tag == "link" || tag == "meta" || tag == "base" {
			return
		}
		if !allowedTags[tag] {
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				writeNode(w, c)
			}
			return
		}
		io.WriteString(w, "<"+tag)
		for _, a := range n.Attr {
			key := strings.ToLower(a.Key)
			if strings.HasPrefix(key, "on") {
				continue
			}
			if key == "style" || key == "srcdoc" || key == "xlink:href" {
				continue
			}
			val := strings.TrimSpace(a.Val)
			switch key {
			case "href":
				if !safeURL(val, true) {
					continue
				}
			case "src":
				if tag != "img" || !safeURL(val, false) {
					continue
				}
			case "alt", "title", "width", "height", "colspan", "rowspan", "scope", "headers", "cite":
				// keep
			case "class", "id":
				continue
			default:
				continue
			}
			io.WriteString(w, " "+key+"=\""+html.EscapeString(val)+"\"")
		}
		if voidTags[tag] {
			io.WriteString(w, " />")
			return
		}
		io.WriteString(w, ">")
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			writeNode(w, c)
		}
		io.WriteString(w, "</"+tag+">")
	case html.DocumentNode, html.DoctypeNode, html.CommentNode:
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			writeNode(w, c)
		}
	}
}

func safeURL(raw string, allowHash bool) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	if allowHash && strings.HasPrefix(raw, "#") {
		return true
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "javascript:") || strings.HasPrefix(lower, "vbscript:") || strings.HasPrefix(lower, "data:text/html") {
		return false
	}
	if strings.HasPrefix(lower, "data:image/") {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "", "http", "https", "mailto":
		return true
	default:
		return false
	}
}

func stripTagsFallback(s string) string {
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch {
		case r == '<':
			inTag = true
		case r == '>':
			inTag = false
		case !inTag:
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}
