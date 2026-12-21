package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"sparkkeep/internal/config"
	"sparkkeep/internal/core"
	"sparkkeep/internal/port"
	"sparkkeep/internal/store"
)

func testHandler(t *testing.T, uploadDir string) (http.Handler, *store.Store) {
	t.Helper()
	st, err := store.New(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	ctx := t.Context()
	svc := core.New(ctx, st, config.Config{
		LLMModel: "m", LLMBase: "http://127.0.0.1:1/v1",
		ASRURL: "", HeadlessEnabled: false,
		UploadDir: uploadDir, // core retains uploads itself, not the web layer
	}, t.Logf)
	cfg := config.Config{UploadDir: uploadDir, MaxUploadMB: 1}
	return New(st, svc, cfg), st
}

func multipartBody(t *testing.T, fields map[string]string, fileField, fileName, fileMime string, fileData []byte) (io.Reader, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if fileField != "" {
		fw, err := mw.CreateFormFile(fileField, fileName)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(fileData); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf, mw.FormDataContentType()
}

func TestCaptureRejectsEmpty(t *testing.T) {
	h, _ := testHandler(t, t.TempDir())
	req := httptest.NewRequest("POST", "/api/v1/capture", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("code = %d, want 400", rec.Code)
	}
}

func TestCaptureRejectsOversizedUpload(t *testing.T) {
	dir := t.TempDir()
	h, _ := testHandler(t, dir)
	body, ct := multipartBody(t, nil, "file", "big.bin", "application/octet-stream", make([]byte, 2<<20))
	req := httptest.NewRequest("POST", "/api/v1/capture", body)
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("code = %d, want 413", rec.Code)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Errorf("oversized upload left %d files on disk", len(entries))
	}
}

func TestCaptureUnknownFieldRejected(t *testing.T) {
	h, _ := testHandler(t, t.TempDir())
	body, ct := multipartBody(t, map[string]string{"notes": "hi"}, "", "", "", nil)
	req := httptest.NewRequest("POST", "/api/v1/capture", body)
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("code = %d, want 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "provide a file, url, or text") {
		t.Errorf("body = %s, want the provide-a-file message", rec.Body.String())
	}
}

func TestCaptureTextAndURL(t *testing.T) {
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, "<html><title>Local</title><body>A local page about Go.</body></html>")
	}))
	defer page.Close()
	for _, tc := range []struct{ name, field, value string }{
		{"text", "text", "a note about Go"},
		{"url", "url", page.URL + "/post"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := testHandler(t, t.TempDir())
			body, ct := multipartBody(t, map[string]string{tc.field: tc.value}, "", "", "", nil)
			req := httptest.NewRequest("POST", "/api/v1/capture", body)
			req.Header.Set("Content-Type", ct)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("code = %d, body = %s", rec.Code, rec.Body.String())
			}
			var out struct {
				OK      bool    `json:"ok"`
				CardIDs []int64 `json:"card_ids"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
				t.Fatalf("json: %v", err)
			}
			if !out.OK || len(out.CardIDs) != 1 {
				t.Errorf("body = %s, want ok + one card id", rec.Body.String())
			}
		})
	}
}

func TestCaptureJSON(t *testing.T) {
	h, _ := testHandler(t, t.TempDir())
	req := httptest.NewRequest("POST", "/api/v1/capture",
		strings.NewReader(`{"url":"https://example.com/test","caption":"read later"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d, body = %s", rec.Code, rec.Body.String())
	}
	var out struct {
		OK      bool    `json:"ok"`
		CardIDs []int64 `json:"card_ids"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("json: %v", err)
	}
	if !out.OK {
		t.Errorf("body = %s, want ok: true", rec.Body.String())
	}
}

// The PWA share_target posts a form-encoded title/text/url from the OS share
// sheet. There is no page to render a response in, so it must bounce the user
// back to the dashboard with ?captured=true.
func TestCaptureWebShareTargetFormUrlencoded(t *testing.T) {
	h, _ := testHandler(t, t.TempDir())
	req := httptest.NewRequest("POST", "/api/v1/capture",
		strings.NewReader("url=https://example.com/test&title=Test+Title&text=Check+this+out"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("code = %d, want 303; body = %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Location"); got != "/?captured=true" {
		t.Errorf("Location = %q, want /?captured=true", got)
	}
}

func TestMediaServesUploadedFile(t *testing.T) {
	dir := t.TempDir()
	h, _ := testHandler(t, dir)
	if err := os.WriteFile(filepath.Join(dir, "abc.jpg"), []byte("JPEGDATA"), 0o644); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/api/v1/media/abc.jpg", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d, want 200", rec.Code)
	}
	if rec.Body.String() != "JPEGDATA" {
		t.Errorf("body = %q", rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/jpeg" {
		t.Errorf("content-type = %q, want image/jpeg", ct)
	}
}

// A single file over the cap is rejected per-file (MaxBytesReader only bounds
// the whole request, so several small files could still slip past it).
func TestCaptureRejectsOversizedSingleFile(t *testing.T) {
	dir := t.TempDir()
	h, _ := testHandler(t, dir)
	body, ct := multipartBody(t, nil, "file", "one.bin", "application/octet-stream", make([]byte, 1500<<10))
	req := httptest.NewRequest("POST", "/api/v1/capture", body)
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("code = %d, want 413", rec.Code)
	}
}

// An upload runs the pipeline (LLM unreachable -> "Analysis failed" card) and
// the retained upload is then served back by the media endpoint.
func TestCaptureFileIsRetainedAndServed(t *testing.T) {
	dir := t.TempDir()
	h, _ := testHandler(t, dir)
	body, ct := multipartBody(t, nil, "file", "shot.jpg", "image/jpeg", []byte("JPEGDATA"))
	req := httptest.NewRequest("POST", "/api/v1/capture", body)
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d, body = %s", rec.Code, rec.Body.String())
	}
	var out struct {
		OK      bool    `json:"ok"`
		CardIDs []int64 `json:"card_ids"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("json: %v", err)
	}
	if !out.OK || len(out.CardIDs) != 1 {
		t.Fatalf("body = %s, want ok + one card id", rec.Body.String())
	}

	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("uploads on disk = %d (%v), want 1", len(entries), err)
	}
	mreq := httptest.NewRequest("GET", "/api/v1/media/"+entries[0].Name(), nil)
	mrec := httptest.NewRecorder()
	h.ServeHTTP(mrec, mreq)
	if mrec.Code != http.StatusOK || mrec.Body.String() != "JPEGDATA" {
		t.Errorf("media: code = %d, body = %q; want 200 JPEGDATA", mrec.Code, mrec.Body.String())
	}
}

func TestMediaRejectsTraversal(t *testing.T) {
	dir := t.TempDir()
	h, _ := testHandler(t, dir)
	req := httptest.NewRequest("GET", "/api/v1/media/..%2F..%2Fetc%2Fpasswd", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("code = %d, want 404", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "root:") {
		t.Error("traversal leaked file contents")
	}
}

// An unknown extension must not be sniffed into an executable inline type.
func TestMediaUnknownTypeIsAttachment(t *testing.T) {
	dir := t.TempDir()
	h, _ := testHandler(t, dir)
	if err := os.WriteFile(filepath.Join(dir, "evil.svg"),
		[]byte(`<svg onload="alert(1)"></svg>`), 0o644); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/api/v1/media/evil.svg", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if ct := rec.Header().Get("Content-Type"); ct != "application/octet-stream" {
		t.Errorf("content-type = %q, want application/octet-stream", ct)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := rec.Header().Get("Content-Disposition"); !strings.Contains(got, "attachment") {
		t.Errorf("Content-Disposition = %q, want attachment", got)
	}
}

func testHandlerWithLLM(t *testing.T, uploadDir string, llmURL string) (http.Handler, *store.Store) {
	t.Helper()
	st, err := store.New(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	ctx := t.Context()
	svc := core.New(ctx, st, config.Config{
		LLMModel: "stub", LLMBase: llmURL,
		ASRURL: "", HeadlessEnabled: false,
		UploadDir: uploadDir,
	}, t.Logf)
	cfg := config.Config{UploadDir: uploadDir, MaxUploadMB: 1}
	return New(st, svc, cfg), st
}

func TestCaptureNoiseGateDiscard(t *testing.T) {
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"choices":[{"message":{"content":%s}}]}`, strconv.Quote(`{
			"discarded": true,
			"discard_reason": "engagement bait or promotional hype with zero technical substance",
			"cards": []
		}`))
	}))
	defer llm.Close()

	h, _ := testHandlerWithLLM(t, t.TempDir(), llm.URL)

	// 1. JSON capture
	req := httptest.NewRequest("POST", "/api/v1/capture",
		strings.NewReader(`{"url":"https://x.com/hype/status/123"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("JSON capture code = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	var out struct {
		OK        bool    `json:"ok"`
		CardIDs   []int64 `json:"card_ids"`
		Discarded bool    `json:"discarded"`
		Reason    string  `json:"reason"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("json: %v", err)
	}
	if !out.OK {
		t.Errorf("out.OK = false, want true")
	}
	if !out.Discarded {
		t.Errorf("out.Discarded = false, want true")
	}
	if out.Reason != "engagement bait or promotional hype with zero technical substance" {
		t.Errorf("out.Reason = %q, want expected discard reason", out.Reason)
	}
	if len(out.CardIDs) != 0 {
		t.Errorf("out.CardIDs = %v, want empty", out.CardIDs)
	}

	// 2. Multipart form capture
	body, ct := multipartBody(t, map[string]string{"url": "https://x.com/hype/status/456"}, "", "", "", nil)
	mreq := httptest.NewRequest("POST", "/api/v1/capture", body)
	mreq.Header.Set("Content-Type", ct)
	mrec := httptest.NewRecorder()
	h.ServeHTTP(mrec, mreq)

	if mrec.Code != http.StatusOK {
		t.Fatalf("multipart capture code = %d, want 200; body = %s", mrec.Code, mrec.Body.String())
	}
	var mout struct {
		OK        bool    `json:"ok"`
		CardIDs   []int64 `json:"card_ids"`
		Discarded bool    `json:"discarded"`
		Reason    string  `json:"reason"`
	}
	if err := json.Unmarshal(mrec.Body.Bytes(), &mout); err != nil {
		t.Fatalf("json: %v", err)
	}
	if !mout.OK || !mout.Discarded || len(mout.CardIDs) != 0 {
		t.Errorf("multipart response = %+v, want discarded true with 0 card IDs", mout)
	}
}

func TestCaptureMultipleImageUploadsSetsKindImage(t *testing.T) {
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"choices":[{"message":{"content":%s}}]}`, strconv.Quote(`[
			{"title":"Multi Image Idea","summary":"extracted from slides","horizon":"short-term","tags":[],"links":[]}
		]`))
	}))
	defer llm.Close()

	uploadDir := t.TempDir()
	h, st := testHandlerWithLLM(t, uploadDir, llm.URL)

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for i, name := range []string{"slide1.png", "slide2.jpg"} {
		mime := "image/png"
		if strings.HasSuffix(name, ".jpg") {
			mime = "image/jpeg"
		}
		partHeader := make(map[string][]string)
		partHeader["Content-Disposition"] = []string{fmt.Sprintf(`form-data; name="file"; filename=%q`, name)}
		partHeader["Content-Type"] = []string{mime}
		part, err := mw.CreatePart(partHeader)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = part.Write([]byte(fmt.Sprintf("imagedata%d", i+1)))
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest("POST", "/api/v1/capture", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	var out struct {
		OK      bool    `json:"ok"`
		CardIDs []int64 `json:"card_ids"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("json: %v", err)
	}
	if !out.OK || len(out.CardIDs) != 1 {
		t.Fatalf("out = %+v, want OK with 1 card ID", out)
	}

	card, err := st.GetCard(context.Background(), out.CardIDs[0])
	if err != nil {
		t.Fatalf("GetCard: %v", err)
	}
	if card.CaptureID == nil {
		t.Fatalf("expected card to have CaptureID")
	}
	cap, err := st.GetCapture(context.Background(), *card.CaptureID)
	if err != nil {
		t.Fatalf("GetCapture: %v", err)
	}
	if cap.Kind != "image" {
		t.Errorf("cap.Kind = %q, want 'image'", cap.Kind)
	}
}

func TestCaptureArticleHTMLJSONAccepted(t *testing.T) {
	h, st := testHandler(t, t.TempDir())
	htmlBody := "<h1>Hello</h1><p onclick=\"x()\">World <script>bad()</script></p><img src=\"https://cdn.example.com/a.png\" alt=\"a\" />"
	payload := map[string]any{
		"url":          "https://example.com/article-html-clip",
		"title":        "Example Article",
		"article_html": htmlBody,
		"horizon":      "short-term",
		"tags":         []string{"reading"},
		"text":         "Note: keep me",
	}
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/api/v1/capture", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	// Without a real LLM the pipeline may fail after accepting JSON; the important
	// contract is that article_html / title / tags are not rejected as unknown fields.
	if w.Code == http.StatusBadRequest && strings.Contains(w.Body.String(), "unknown") {
		t.Fatalf("article_html rejected as unknown field: %s", w.Body.String())
	}
	if w.Code == http.StatusBadRequest && strings.Contains(strings.ToLower(w.Body.String()), "bad json") {
		t.Fatalf("article_html JSON failed to decode: %s", w.Body.String())
	}

	// Direct store path: sanitize + persist round-trip used by the clipper pipeline.
	clean := "<h1>Hello</h1><p>World</p><img src=\"https://cdn.example.com/a.png\" alt=\"a\" />"
	created, err := st.CreateCapture(context.Background(), port.Capture{
		Kind:        "link",
		SourceURL:   "https://example.com/article-html-store",
		Title:       "Example Article",
		ArticleHTML: clean,
		Text:        "Hello World",
		Caption:     "Note: keep me",
	})
	if err != nil {
		t.Fatalf("CreateCapture: %v", err)
	}
	got, err := st.GetCapture(context.Background(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ArticleHTML != clean {
		t.Fatalf("stored article_html = %q, want %q", got.ArticleHTML, clean)
	}

	// Legacy clients sending title (previously ignored) must still not get 400.
	body2, _ := json.Marshal(map[string]any{"url": "https://example.com/legacy-title", "title": "Legacy", "text": "hi"})
	req2 := httptest.NewRequest("POST", "/api/v1/capture", bytes.NewReader(body2))
	req2.Header.Set("Content-Type", "application/json")
	w2 := httptest.NewRecorder()
	h.ServeHTTP(w2, req2)
	if w2.Code == http.StatusBadRequest && strings.Contains(w2.Body.String(), "unknown") {
		t.Fatalf("title field unexpectedly rejected: %s", w2.Body.String())
	}
}
