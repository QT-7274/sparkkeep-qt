package sanitizehtml

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSanitizeRemovesActiveContent(t *testing.T) {
	raw := "<article><h1>Title</h1><script>alert(1)</script><p onclick=\"evil()\" style=\"color:red\">Hello <a href=\"javascript:alert(1)\">bad</a> and <a href=\"https://example.com/a\">good</a></p><iframe src=\"https://evil.test\"></iframe><img src=\"https://cdn.example.com/pic.png\" onerror=\"evil()\" alt=\"Pic\" /><img src=\"javascript:alert(2)\" alt=\"Bad\" /><form action=\"/steal\"><input type=\"text\"></form></article>"
	got := Sanitize(raw)
	for _, forbidden := range []string{"<script", "alert(", "onclick", "onerror", "javascript:", "<iframe", "<form", "<input", "style="} {
		if strings.Contains(strings.ToLower(got), forbidden) {
			t.Errorf("sanitized output still contains %q:\n%s", forbidden, got)
		}
	}
	for _, want := range []string{"<h1>Title</h1>", "https://example.com/a", "rel=\"noopener noreferrer\"", "https://cdn.example.com/pic.png", "alt=\"Pic\""} {
		if !strings.Contains(got, want) {
			t.Errorf("sanitized output missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "alt=\"Bad\"") {
		t.Errorf("expected img with invalid src to be dropped completely:\n%s", got)
	}
}

func TestSanitizeImageProcessorAndDataURI(t *testing.T) {
	smallData := "data:image/png;base64," + strings.Repeat("A", 100)
	bigData := "data:image/png;base64," + strings.Repeat("B", 9000)
	raw := "<p><img src=\"" + smallData + "\" alt=\"small\"/><img src=\"" + bigData + "\" alt=\"big\"/><img src=\"https://img.example.com/1.jpg\" alt=\"remote\"/></p>"

	got := Sanitize(raw)
	if !strings.Contains(got, smallData) {
		t.Errorf("expected small data:image URI to be preserved, got:\n%s", got)
	}
	if strings.Contains(got, "alt=\"big\"") || strings.Contains(got, bigData[:40]) {
		t.Errorf("expected oversized data:image URI (>8KB) to be stripped, got:\n%s", got)
	}
	if !strings.Contains(got, "https://img.example.com/1.jpg") {
		t.Errorf("expected https image to be preserved, got:\n%s", got)
	}

	custom := ImageProcessorFunc(func(src string) (string, bool) {
		if strings.HasPrefix(src, "https://img.example.com/") {
			return "https://cos.example.com/rewritten.jpg", true
		}
		return "", false
	})
	rewritten, truncated := SanitizeAndTruncate(raw, DefaultMaxBytes, WithImageProcessor(custom))
	if truncated {
		t.Errorf("expected truncated=false")
	}
	if !strings.Contains(rewritten, "https://cos.example.com/rewritten.jpg") {
		t.Errorf("expected custom ImageProcessor rewrite, got:\n%s", rewritten)
	}
	if strings.Contains(rewritten, smallData) {
		t.Errorf("expected custom ImageProcessor to drop rejected image, got:\n%s", rewritten)
	}
}

func TestSanitizeAndTruncateUTF8AndHTMLSafe(t *testing.T) {
	para := "<p>这是一段用于测试安全截断的中文长段落内容，包含多字节字符与<strong>加粗文字</strong>。</p>"
	raw := "<div>" + strings.Repeat(para, 40) + "</div>"

	got, truncated := SanitizeAndTruncate(raw, 400)
	if !truncated {
		t.Fatalf("expected truncated=true")
	}
	if len(got) > 400 {
		t.Fatalf("len(got) = %d, want <= 400", len(got))
	}
	if !utf8.ValidString(got) {
		t.Fatalf("truncated output is not valid UTF-8")
	}
	if !strings.HasSuffix(got, "</div>") {
		t.Fatalf("expected properly closed outer </div>, got tail: %q", got[max(0, len(got)-40):])
	}
	if strings.LastIndex(got, "<") > strings.LastIndex(got, ">") {
		t.Fatalf("truncated output has broken HTML tag: %q", got)
	}

	shortHTML, shortTrunc := SanitizeAndTruncate("<p>短文本</p>", 400)
	if shortTrunc {
		t.Fatalf("expected truncated=false for short HTML")
	}
	if shortHTML != "<p>短文本</p>" {
		t.Fatalf("shortHTML = %q, want <p>短文本</p>", shortHTML)
	}
}

func TestPlainTextAndTables(t *testing.T) {
	raw := "<h2>Heading</h2><p>First para.</p><pre><code>fmt.Println(1)</code></pre><table><tr><th>A</th><td>1</td></tr></table>"
	clean := Sanitize(raw)
	if !strings.Contains(clean, "<table>") || !strings.Contains(clean, "<pre><code>") {
		t.Fatalf("table or code stripped: %s", clean)
	}
	plain := PlainText(clean)
	for _, want := range []string{"Heading", "First para.", "fmt.Println(1)"} {
		if !strings.Contains(plain, want) {
			t.Errorf("PlainText missing %q: %q", want, plain)
		}
	}
}
