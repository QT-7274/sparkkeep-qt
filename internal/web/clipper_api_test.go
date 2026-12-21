package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"sparkkeep/internal/config"
	"sparkkeep/internal/core"
	"sparkkeep/internal/port"
	"sparkkeep/internal/store"
)

func TestClipperAuthCheckEndpoint(t *testing.T) {
	st, err := store.New(t.TempDir() + "/auth.db")
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	svc := core.New(t.Context(), st, config.Config{LLMModel: "m", LLMBase: "http://127.0.0.1:1/v1"}, t.Logf)
	h := New(st, svc, config.Config{AuthToken: "secret-master-token"})

	// Missing token -> 401
	req := httptest.NewRequest("GET", "/api/v1/auth/check", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing token code = %d, want 401", rec.Code)
	}

	// Wrong token -> 401
	reqBad := httptest.NewRequest("GET", "/api/v1/auth/check", nil)
	reqBad.Header.Set("Authorization", "Bearer wrong")
	recBad := httptest.NewRecorder()
	h.ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token code = %d, want 401", recBad.Code)
	}

	// Valid token -> 200
	reqOK := httptest.NewRequest("GET", "/api/v1/auth/check", nil)
	reqOK.Header.Set("Authorization", "Bearer secret-master-token")
	recOK := httptest.NewRecorder()
	h.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusOK {
		t.Fatalf("valid token code = %d, want 200 (body=%s)", recOK.Code, recOK.Body.String())
	}
}

func TestClipperLookupUpdateAndDuplicateNew(t *testing.T) {
	h, st := testHandler(t, t.TempDir())
	ctx := t.Context()

	// 1. Lookup non-existent URL -> found: false
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/captures/lookup?url="+url.QueryEscape("https://example.com/article?utm_source=x"), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("lookup empty code = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var lookupResp struct {
		OK         bool   `json:"ok"`
		Found      bool   `json:"found"`
		CaptureID  int64  `json:"capture_id"`
		CardID     int64  `json:"card_id"`
		Title      string `json:"title"`
		HasArticle bool   `json:"has_article"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &lookupResp); err != nil {
		t.Fatalf("unmarshal lookup: %v", err)
	}
	if !lookupResp.OK || lookupResp.Found {
		t.Fatalf("expected ok=true found=false, got %+v", lookupResp)
	}

	// Seed an existing capture (no article_html yet) and card with user note & tags
	capRec, err := st.CreateCapture(ctx, port.Capture{
		Kind:      "link",
		SourceURL: "https://example.com/article?id=7",
		Title:     "Original Title",
	})
	if err != nil {
		t.Fatalf("CreateCapture: %v", err)
	}
	card, err := st.CreateCard(ctx, port.Card{
		CaptureID:  &capRec.ID,
		Title:      "Original Title",
		Summary:    "Existing summary",
		SourceURL:  capRec.SourceURL,
		SourceNote: "My hand-written note",
		Tags:       []string{"existing-tag"},
		Horizon:    port.HorizonShortTerm,
		Status:     port.StatusInbox,
	})
	if err != nil {
		t.Fatalf("CreateCard: %v", err)
	}

	// 2. Lookup with tracking params -> found: true, has_article: false
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, httptest.NewRequest("GET", "/api/v1/captures/lookup?url="+url.QueryEscape("https://EXAMPLE.com/article/?id=7&utm_campaign=abc#frag"), nil))
	if rec2.Code != http.StatusOK {
		t.Fatalf("lookup found code = %d, want 200", rec2.Code)
	}
	lookupResp = struct {
		OK         bool   `json:"ok"`
		Found      bool   `json:"found"`
		CaptureID  int64  `json:"capture_id"`
		CardID     int64  `json:"card_id"`
		Title      string `json:"title"`
		HasArticle bool   `json:"has_article"`
	}{}
	if err := json.Unmarshal(rec2.Body.Bytes(), &lookupResp); err != nil {
		t.Fatalf("unmarshal lookup2: %v", err)
	}
	if !lookupResp.Found || lookupResp.CaptureID != capRec.ID || lookupResp.CardID != card.ID || lookupResp.HasArticle {
		t.Fatalf("unexpected lookup2: %+v", lookupResp)
	}

	// 3. POST /api/v1/capture with duplicate_mode="update", reanalyze=false, new tags
	updateBody := `{"url":"https://example.com/article?id=7&utm_source=clipper","title":"Updated Title","article_html":"<article><h1>Updated</h1><p>中文正文内容测试</p></article>","tags":["clipped-tag"],"duplicate_mode":"update","reanalyze":false}`
	reqUpd := httptest.NewRequest("POST", "/api/v1/capture", strings.NewReader(updateBody))
	reqUpd.Header.Set("Content-Type", "application/json")
	recUpd := httptest.NewRecorder()
	h.ServeHTTP(recUpd, reqUpd)
	if recUpd.Code != http.StatusOK {
		t.Fatalf("update capture code = %d, want 200 (body=%s)", recUpd.Code, recUpd.Body.String())
	}
	var updResp struct {
		OK               bool    `json:"ok"`
		CardIDs          []int64 `json:"card_ids"`
		Updated          bool    `json:"updated"`
		ArticleTruncated bool    `json:"article_truncated"`
	}
	if err := json.Unmarshal(recUpd.Body.Bytes(), &updResp); err != nil {
		t.Fatalf("unmarshal updResp: %v", err)
	}
	if !updResp.OK || !updResp.Updated || len(updResp.CardIDs) != 1 || updResp.CardIDs[0] != card.ID {
		t.Fatalf("unexpected updResp: %+v", updResp)
	}

	// Verify capture updated & card notes/tags preserved + merged
	gotCap, err := st.GetCapture(ctx, capRec.ID)
	if err != nil {
		t.Fatalf("GetCapture: %v", err)
	}
	if !strings.Contains(gotCap.ArticleHTML, "中文正文内容测试") || !strings.Contains(gotCap.Text, "中文正文内容测试") {
		t.Fatalf("capture not updated properly: html=%q text=%q", gotCap.ArticleHTML, gotCap.Text)
	}
	gotCard, err := st.GetCard(ctx, card.ID)
	if err != nil {
		t.Fatalf("GetCard: %v", err)
	}
	if gotCard.SourceNote != "My hand-written note" {
		t.Fatalf("SourceNote overwritten: %q", gotCard.SourceNote)
	}
	tagSet := map[string]bool{}
	for _, tg := range gotCard.Tags {
		tagSet[tg] = true
	}
	if !tagSet["existing-tag"] || !tagSet["clipped-tag"] {
		t.Fatalf("expected merged tags [existing-tag, clipped-tag], got %v", gotCard.Tags)
	}

	// 4. POST /api/v1/capture with duplicate_mode="new" creates a second card
	newBody := `{"url":"https://example.com/article?id=7","title":"Second Copy","article_html":"<p>Second copy body</p>","duplicate_mode":"new"}`
	reqNew := httptest.NewRequest("POST", "/api/v1/capture", strings.NewReader(newBody))
	reqNew.Header.Set("Content-Type", "application/json")
	recNew := httptest.NewRecorder()
	h.ServeHTTP(recNew, reqNew)
	if recNew.Code != http.StatusOK {
		t.Fatalf("duplicate_mode=new code = %d, want 200 (body=%s)", recNew.Code, recNew.Body.String())
	}
	var newResp struct {
		OK      bool    `json:"ok"`
		CardIDs []int64 `json:"card_ids"`
	}
	if err := json.Unmarshal(recNew.Body.Bytes(), &newResp); err != nil {
		t.Fatalf("unmarshal newResp: %v", err)
	}
	if !newResp.OK || len(newResp.CardIDs) == 0 || newResp.CardIDs[0] == card.ID {
		t.Fatalf("expected new distinct card ID, got %+v (old=%d)", newResp, card.ID)
	}
}

func clipperPost(t *testing.T, h http.Handler, body string) map[string]any {
	t.Helper()
	req := httptest.NewRequest("POST", "/api/v1/capture", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("capture code = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("unmarshal: %v (%s)", err, rec.Body.String())
	}
	return out
}

func seedClipperDuplicate(t *testing.T, st *store.Store, note string) (port.Capture, port.Card) {
	t.Helper()
	ctx := t.Context()
	capRec, err := st.CreateCapture(ctx, port.Capture{Kind: "link", SourceURL: "https://example.com/dup?id=1", Title: "Dup"})
	if err != nil {
		t.Fatalf("CreateCapture: %v", err)
	}
	card, err := st.CreateCard(ctx, port.Card{
		CaptureID: &capRec.ID, Title: "Dup", Summary: "s", SourceURL: capRec.SourceURL, SourceNote: note,
		Horizon: port.HorizonShortTerm, Status: port.StatusInbox,
	})
	if err != nil {
		t.Fatalf("CreateCard: %v", err)
	}
	return capRec, card
}

func TestClipperAutoDuplicateIsReportedNotSilentlyDropped(t *testing.T) {
	h, st := testHandler(t, t.TempDir())
	_, card := seedClipperDuplicate(t, st, "old note")

	out := clipperPost(t, h, "{\"url\":\"https://example.com/dup?id=1&utm_source=x\",\"article_html\":\"<p>new body</p>\",\"duplicate_mode\":\"auto\"}")
	if out["duplicate"] != true {
		t.Fatalf("auto duplicate response = %v, want duplicate:true", out)
	}
	ids, _ := out["card_ids"].([]any)
	if len(ids) != 1 || int64(ids[0].(float64)) != card.ID {
		t.Fatalf("auto duplicate card_ids = %v, want [%d]", out["card_ids"], card.ID)
	}
	got, _ := st.GetCapture(t.Context(), *card.CaptureID)
	if strings.Contains(got.ArticleHTML, "new body") {
		t.Fatalf("auto duplicate must not overwrite article, got %q", got.ArticleHTML)
	}

	legacy := clipperPost(t, h, "{\"url\":\"https://example.com/dup?id=1\",\"text\":\"again\"}")
	if _, has := legacy["duplicate"]; has {
		t.Fatalf("legacy response unexpectedly includes duplicate: %v", legacy)
	}
	if legacy["ok"] != true {
		t.Fatalf("legacy response = %v", legacy)
	}

	fresh := clipperPost(t, h, "{\"url\":\"https://example.com/fresh-one\",\"text\":\"fresh text\",\"duplicate_mode\":\"auto\"}")
	if fresh["duplicate"] == true {
		t.Fatalf("fresh capture reported duplicate: %v", fresh)
	}
}

func TestClipperUpdateAppendsNewNote(t *testing.T) {
	h, st := testHandler(t, t.TempDir())
	_, card := seedClipperDuplicate(t, st, "old note")

	out := clipperPost(t, h, "{\"url\":\"https://example.com/dup?id=1\",\"caption\":\"new clipper note\",\"article_html\":\"<p>updated body</p>\",\"duplicate_mode\":\"update\",\"reanalyze\":false}")
	if out["updated"] != true {
		t.Fatalf("update response = %v", out)
	}
	got, err := st.GetCard(t.Context(), card.ID)
	if err != nil {
		t.Fatalf("GetCard: %v", err)
	}
	if !strings.Contains(got.SourceNote, "old note") || !strings.Contains(got.SourceNote, "new clipper note") {
		t.Fatalf("SourceNote = %q, want old note preserved and new note appended", got.SourceNote)
	}
	if strings.Index(got.SourceNote, "old note") > strings.Index(got.SourceNote, "new clipper note") {
		t.Fatalf("SourceNote order wrong: %q", got.SourceNote)
	}

	clipperPost(t, h, "{\"url\":\"https://example.com/dup?id=1\",\"caption\":\"new clipper note\",\"article_html\":\"<p>updated body</p>\",\"duplicate_mode\":\"update\",\"reanalyze\":false}")
	got2, _ := st.GetCard(t.Context(), card.ID)
	if strings.Count(got2.SourceNote, "new clipper note") != 1 {
		t.Fatalf("note duplicated: %q", got2.SourceNote)
	}
}
