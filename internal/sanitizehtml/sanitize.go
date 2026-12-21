// Package sanitizehtml strips active content from clipped article HTML while
// keeping a readable semantic subset (headings, paragraphs, lists, quotes,
// code, tables, links, and images).
package sanitizehtml

import (
	"bytes"
	"net/url"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
)

const (
	// DefaultMaxBytes is the default sanitized HTML size cap (500 KB).
	DefaultMaxBytes = 500_000
	// DefaultMaxDataImageBytes is the maximum allowed byte length for inline data:image URIs (8 KB).
	DefaultMaxDataImageBytes = 8192
)

// ImageProcessor validates or rewrites an image src URL during sanitization.
// Returning (_, false) drops the image element from the sanitized output.
// This seam allows v2 image persistence (e.g. COS upload) to swap in cleanly.
type ImageProcessor interface {
	Process(src string) (string, bool)
}

// ImageProcessorFunc adapts a plain function to ImageProcessor.
type ImageProcessorFunc func(src string) (string, bool)

// Process implements ImageProcessor.
func (f ImageProcessorFunc) Process(src string) (string, bool) {
	return f(src)
}

// DefaultImageProcessor keeps valid http(s) URLs and small data:image URIs,
// while stripping oversized base64 images and unsafe schemes.
type DefaultImageProcessor struct {
	MaxDataImageBytes int
}

// Process implements ImageProcessor.
func (p DefaultImageProcessor) Process(src string) (string, bool) {
	src = strings.TrimSpace(src)
	if src == "" {
		return "", false
	}
	lower := strings.ToLower(src)
	if strings.HasPrefix(lower, "data:image/") {
		limit := p.MaxDataImageBytes
		if limit <= 0 {
			limit = DefaultMaxDataImageBytes
		}
		if len(src) > limit {
			return "", false
		}
		return src, true
	}
	if safeHTTPURL(src) {
		return src, true
	}
	return "", false
}

// Option configures sanitization behavior.
type Option func(*options)

type options struct {
	imgProc ImageProcessor
}

// WithImageProcessor sets a custom ImageProcessor for handling <img src>.
func WithImageProcessor(p ImageProcessor) Option {
	return func(o *options) {
		if p != nil {
			o.imgProc = p
		}
	}
}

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

// Sanitize returns a safe HTML fragment without truncation. Scripts, event
// handlers, iframes, forms, oversized data:image URIs, and javascript: URLs
// are removed. Empty input returns "".
func Sanitize(raw string) string {
	out, _ := SanitizeAndTruncate(raw, 0)
	return out
}

// SanitizeAndTruncate sanitizes raw HTML and safely truncates the output to at
// most maxBytes bytes (when maxBytes > 0) without splitting UTF-8 characters,
// HTML entities, or leaving unclosed tags.
func SanitizeAndTruncate(raw string, maxBytes int, opts ...Option) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	cfg := options{
		imgProc: DefaultImageProcessor{MaxDataImageBytes: DefaultMaxDataImageBytes},
	}
	for _, o := range opts {
		if o != nil {
			o(&cfg)
		}
	}
	doc, err := html.Parse(strings.NewReader("<div id=\"sparkkeep-root\">" + raw + "</div>"))
	if err != nil {
		return "", false
	}
	root := findID(doc, "sparkkeep-root")
	if root == nil {
		return "", false
	}
	bw := &boundedWriter{
		maxBytes: maxBytes,
		imgProc:  cfg.imgProc,
	}
	for c := root.FirstChild; c != nil && !bw.truncated; c = c.NextSibling {
		bw.writeNode(c)
	}
	return strings.TrimSpace(bw.buf.String()), bw.truncated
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

type boundedWriter struct {
	buf          bytes.Buffer
	maxBytes     int
	closingBytes int
	truncated    bool
	imgProc      ImageProcessor
}

func (bw *boundedWriter) remaining() int {
	if bw.maxBytes <= 0 {
		return -1
	}
	rem := bw.maxBytes - bw.buf.Len() - bw.closingBytes
	if rem < 0 {
		return 0
	}
	return rem
}

func (bw *boundedWriter) writeNode(n *html.Node) {
	if bw.truncated {
		return
	}
	switch n.Type {
	case html.TextNode:
		escaped := html.EscapeString(n.Data)
		if bw.maxBytes <= 0 {
			bw.buf.WriteString(escaped)
			return
		}
		rem := bw.remaining()
		if len(escaped) <= rem {
			bw.buf.WriteString(escaped)
			return
		}
		cut := safeCutEscapedUTF8(escaped, rem)
		if cut > 0 {
			bw.buf.WriteString(escaped[:cut])
		}
		bw.truncated = true

	case html.ElementNode:
		tag := strings.ToLower(n.Data)
		if tag == "script" || tag == "style" || tag == "noscript" || tag == "iframe" ||
			tag == "object" || tag == "embed" || tag == "form" || tag == "input" ||
			tag == "button" || tag == "textarea" || tag == "select" || tag == "option" ||
			tag == "svg" || tag == "math" || tag == "link" || tag == "meta" || tag == "base" {
			return
		}
		if !allowedTags[tag] {
			for c := n.FirstChild; c != nil && !bw.truncated; c = c.NextSibling {
				bw.writeNode(c)
			}
			return
		}

		openTag, ok := bw.buildOpenTag(tag, n.Attr)
		if !ok {
			return
		}

		if voidTags[tag] {
			if bw.maxBytes > 0 && len(openTag) > bw.remaining() {
				bw.truncated = true
				return
			}
			bw.buf.WriteString(openTag)
			return
		}

		closeTag := "</" + tag + ">"
		if bw.maxBytes > 0 && len(openTag)+len(closeTag) > bw.remaining() {
			bw.truncated = true
			return
		}
		bw.buf.WriteString(openTag)
		bw.closingBytes += len(closeTag)
		for c := n.FirstChild; c != nil && !bw.truncated; c = c.NextSibling {
			bw.writeNode(c)
		}
		bw.closingBytes -= len(closeTag)
		bw.buf.WriteString(closeTag)
	}
}

func (bw *boundedWriter) buildOpenTag(tag string, attrs []html.Attribute) (string, bool) {
	var b strings.Builder
	b.WriteByte('<')
	b.WriteString(tag)
	hasValidImgSrc := false
	for _, a := range attrs {
		key := strings.ToLower(a.Key)
		if strings.HasPrefix(key, "on") || key == "style" || key == "srcdoc" || key == "xlink:href" {
			continue
		}
		val := strings.TrimSpace(a.Val)
		switch key {
		case "href":
			if tag != "a" || !safeHrefURL(val) {
				continue
			}
		case "src":
			if tag != "img" {
				continue
			}
			processed, keep := bw.imgProc.Process(val)
			if !keep || processed == "" {
				continue
			}
			val = processed
			hasValidImgSrc = true
		case "alt", "title", "colspan", "rowspan":
			// allowed plain attributes
		default:
			continue
		}
		b.WriteByte(' ')
		b.WriteString(key)
		b.WriteString("=\"")
		b.WriteString(html.EscapeString(val))
		b.WriteByte('"')
	}
	if tag == "img" {
		if !hasValidImgSrc {
			return "", false
		}
		b.WriteString(" loading=\"lazy\"")
	}
	if tag == "a" {
		b.WriteString(" target=\"_blank\" rel=\"noopener noreferrer\"")
	}
	b.WriteByte('>')
	return b.String(), true
}

// safeCutEscapedUTF8 returns the largest byte index <= limit that does not
// split a multi-byte UTF-8 rune or an HTML character entity (&...;).
func safeCutEscapedUTF8(s string, limit int) int {
	if limit <= 0 {
		return 0
	}
	if limit >= len(s) {
		return len(s)
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	if amp := strings.LastIndexByte(s[:cut], '&'); amp >= 0 {
		if !strings.ContainsRune(s[amp:cut], ';') && cut-amp < 12 {
			cut = amp
		}
	}
	return cut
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

func safeHTTPURL(raw string) bool {
	if raw == "" {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return (scheme == "http" || scheme == "https") && u.Host != ""
}

func safeHrefURL(raw string) bool {
	if raw == "" {
		return false
	}
	if strings.HasPrefix(raw, "#") || strings.HasPrefix(raw, "/") {
		return !strings.HasPrefix(raw, "//")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return scheme == "http" || scheme == "https" || scheme == "mailto"
}

func stripTagsFallback(s string) string {
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch r {
		case '<':
			inTag = true
		case '>':
			inTag = false
			b.WriteByte(' ')
		default:
			if !inTag {
				b.WriteRune(r)
			}
		}
	}
	return strings.TrimSpace(b.String())
}
