package sanitizehtml

import (
	"strings"
	"testing"
)

func TestSanitizeStripsScriptsAndHandlers(t *testing.T) {
	in := "<p onclick=\"alert(1)\">Hello <script>alert(2)</script><strong>world</strong></p>" +
		"<a href=\"javascript:alert(3)\">bad</a><a href=\"https://example.com/x\">ok</a>" +
		"<img src=\"https://cdn.example.com/a.png\" onerror=\"alert(4)\" alt=\"pic\" />" +
		"<iframe src=\"https://evil.test\"></iframe><form action=\"/x\"><input name=\"q\" /></form>"
	out := Sanitize(in)
	lower := strings.ToLower(out)
	for _, bad := range []string{"<script", "onclick", "onerror", "javascript:", "<iframe", "<form", "<input"} {
		if strings.Contains(lower, bad) {
			t.Fatalf("sanitized HTML still contains %q:\n%s", bad, out)
		}
	}
	if !strings.Contains(out, "Hello") || !strings.Contains(out, "world") {
		t.Fatalf("lost body text: %s", out)
	}
	if !strings.Contains(out, "href=\"https://example.com/x\"") {
		t.Fatalf("lost safe link: %s", out)
	}
	if !strings.Contains(out, "src=\"https://cdn.example.com/a.png\"") {
		t.Fatalf("lost safe image: %s", out)
	}
}

func TestSanitizeKeepsStructure(t *testing.T) {
	in := "<h2>Title</h2><p>Para</p><ul><li>One</li></ul><blockquote>Q</blockquote>" +
		"<pre><code>x = 1</code></pre><table><tr><th>A</th></tr><tr><td>1</td></tr></table>"
	out := Sanitize(in)
	for _, want := range []string{"<h2>", "<p>", "<ul>", "<li>", "<blockquote>", "<pre>", "<code>", "<table>", "<th>", "<td>"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %s in %s", want, out)
		}
	}
}

func TestPlainText(t *testing.T) {
	got := PlainText("<h1>Hi</h1><p>There <script>secret()</script>friend</p>")
	if !strings.Contains(got, "Hi") || !strings.Contains(got, "There") || !strings.Contains(got, "friend") {
		t.Fatalf("unexpected plain text: %q", got)
	}
	if strings.Contains(got, "secret") {
		t.Fatalf("script leaked into plain text: %q", got)
	}
}

func TestSanitizeEmpty(t *testing.T) {
	if Sanitize("") != "" || Sanitize("   ") != "" {
		t.Fatal("expected empty")
	}
}
