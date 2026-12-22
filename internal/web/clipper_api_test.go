package web

import (
	"encoding/json"
	"fmt"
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

func clipperIDs(v any) []int64 {
	var out []int64
	if arr, ok := v.([]any); ok {
		for _, x := range arr {
			out = append(out, int64(x.(float64)))
		}
	}
	return out
}

func TestClipperDuplicateAfterSaveAsNewTargetsNewestCard(t *testing.T) {
	h, st := testHandler(t, t.TempDir())
	ctx := t.Context()
	_, oldest := seedClipperDuplicate(t, st, "oldest note")

	newResp := clipperPost(t, h, `{"url":"https://example.com/dup?id=1","title":"Second Copy","article_html":"<p>Second copy body</p>","duplicate_mode":"new"}`)
	ids := clipperIDs(newResp["card_ids"])
	if len(ids) != 1 || ids[0] == oldest.ID {
		t.Fatalf("save-as-new response = %v", newResp)
	}
	newestID := ids[0]
	newestBefore, _ := st.GetCard(ctx, newestID)

	// Legacy channel (no duplicate_mode) re-submits the same link with a caption.
	clipperPost(t, h, `{"url":"https://example.com/dup?id=1","caption":"repeat note"}`)

	newest, err := st.GetCard(ctx, newestID)
	if err != nil {
		t.Fatalf("GetCard newest: %v", err)
	}
	old, _ := st.GetCard(ctx, oldest.ID)
	if !strings.Contains(newest.SourceNote, "repeat note") {
		t.Fatalf("newest card %d note = %q (before %q), want repeat note appended", newestID, newest.SourceNote, newestBefore.SourceNote)
	}
	if strings.Contains(old.SourceNote, "repeat note") || old.SourceNote != "oldest note" {
		t.Fatalf("oldest card note changed: %q", old.SourceNote)
	}
}

func TestClipperDuplicateByNormalizedURLAppendsNote(t *testing.T) {
	h, st := testHandler(t, t.TempDir())
	ctx := t.Context()
	_, card := seedClipperDuplicate(t, st, "base note")

	clipperPost(t, h, `{"url":"https://example.com/dup?id=1&utm_source=test","caption":"tracking note"}`)

	got, err := st.GetCard(ctx, card.ID)
	if err != nil {
		t.Fatalf("GetCard: %v", err)
	}
	if got.SourceNote != "base note\n\ntracking note" {
		t.Fatalf("SourceNote = %q, want base note + tracking note", got.SourceNote)
	}
}

func TestClipperLegacyCardWithoutCapture(t *testing.T) {
	h, st := testHandler(t, t.TempDir())
	ctx := t.Context()
	legacyURL := "https://legacy.example.com/post?p=3"
	card, err := st.CreateCard(ctx, port.Card{
		Title: "Legacy", Summary: "s", SourceURL: legacyURL, SourceNote: "legacy note",
		Tags: []string{"legacy-tag"}, Horizon: port.HorizonShortTerm, Status: port.StatusInbox,
	})
	if err != nil {
		t.Fatalf("CreateCard: %v", err)
	}
	if card.CaptureID != nil {
		t.Fatalf("seed card unexpectedly linked to capture %v", *card.CaptureID)
	}

	// Lookup (with tracking params) finds the legacy card.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/captures/lookup?url="+url.QueryEscape(legacyURL+"&utm_source=test"), nil))
	var look struct {
		Found      bool  `json:"found"`
		CaptureID  int64 `json:"capture_id"`
		CardID     int64 `json:"card_id"`
		HasArticle bool  `json:"has_article"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &look); err != nil {
		t.Fatalf("unmarshal lookup: %v (%s)", err, rec.Body.String())
	}
	if !look.Found || look.CaptureID != 0 || look.CardID != card.ID || look.HasArticle {
		t.Fatalf("legacy lookup = %+v, want found with capture_id 0 card_id %d", look, card.ID)
	}

	// duplicate_mode=auto reports the duplicate instead of silently dropping it.
	out := clipperPost(t, h, `{"url":"https://legacy.example.com/post?p=3","article_html":"<p>x</p>","duplicate_mode":"auto"}`)
	if out["duplicate"] != true {
		t.Fatalf("legacy auto response = %v, want duplicate:true", out)
	}
	if ids := clipperIDs(out["card_ids"]); len(ids) != 1 || ids[0] != card.ID {
		t.Fatalf("legacy auto card_ids = %v, want [%d]", out["card_ids"], card.ID)
	}

	// duplicate_mode=update backfills a capture and links the legacy card.
	upd := clipperPost(t, h, `{"url":"https://legacy.example.com/post?p=3","title":"Legacy","caption":"clipper note","article_html":"<article><p>legacy article body</p></article>","tags":["clip-tag"],"duplicate_mode":"update","reanalyze":false}`)
	if upd["updated"] != true {
		t.Fatalf("legacy update response = %v, want updated:true", upd)
	}
	if ids := clipperIDs(upd["card_ids"]); len(ids) != 1 || ids[0] != card.ID {
		t.Fatalf("legacy update card_ids = %v, want [%d]", upd["card_ids"], card.ID)
	}
	got, err := st.GetCard(ctx, card.ID)
	if err != nil {
		t.Fatalf("GetCard: %v", err)
	}
	if got.CaptureID == nil || *got.CaptureID == 0 {
		t.Fatalf("legacy card not linked to a capture: %v", got.CaptureID)
	}
	capRec, err := st.GetCapture(ctx, *got.CaptureID)
	if err != nil {
		t.Fatalf("GetCapture: %v", err)
	}
	if !strings.Contains(capRec.ArticleHTML, "legacy article body") || capRec.NormalizedURL == "" {
		t.Fatalf("backfilled capture = %+v", capRec)
	}
	if got.SourceNote != "legacy note\n\nclipper note" {
		t.Fatalf("SourceNote = %q, want legacy note preserved and clipper note appended", got.SourceNote)
	}
	if got.Status != port.StatusInbox || got.Horizon != port.HorizonShortTerm {
		t.Fatalf("status/horizon changed: %s %s", got.Status, got.Horizon)
	}
	tagSet := map[string]bool{}
	for _, tg := range got.Tags {
		tagSet[tg] = true
	}
	if !tagSet["legacy-tag"] || !tagSet["clip-tag"] {
		t.Fatalf("tags = %v, want legacy-tag preserved and clip-tag added", got.Tags)
	}

	// Afterwards the lookup resolves through the new capture.
	look2, err := core.New(ctx, st, config.Config{}, nil).LookupCaptureByURL(ctx, legacyURL)
	if err != nil || !look2.Found || look2.CaptureID != *got.CaptureID || look2.CardID != card.ID || !look2.HasArticle {
		t.Fatalf("lookup after backfill = %+v err=%v", look2, err)
	}
}

func TestCoverImageCaptureUpdateAndPatch(t *testing.T) {
	h, st := testHandler(t, t.TempDir())
	ctx := t.Context()

	// 1. Capture with valid cover_image persists on both card and capture.
	created := clipperPost(t, h, `{"url":"https://cover.example.com/p1","title":"Cover 1","cover_image":"https://cdn.example.com/hero1.jpg","article_html":"<article><p>Body 1</p></article>"}`)
	ids := clipperIDs(created["card_ids"])
	if len(ids) != 1 {
		t.Fatalf("card_ids = %v, want 1 card", created["card_ids"])
	}
	card, err := st.GetCard(ctx, ids[0])
	if err != nil {
		t.Fatalf("GetCard: %v", err)
	}
	if card.CoverImage != "https://cdn.example.com/hero1.jpg" {
		t.Fatalf("card.CoverImage = %q, want https://cdn.example.com/hero1.jpg", card.CoverImage)
	}
	capRec, err := st.GetCapture(ctx, *card.CaptureID)
	if err != nil {
		t.Fatalf("GetCapture: %v", err)
	}
	if capRec.CoverImage != "https://cdn.example.com/hero1.jpg" {
		t.Fatalf("capRec.CoverImage = %q, want https://cdn.example.com/hero1.jpg", capRec.CoverImage)
	}

	// 2. duplicate_mode=update does NOT overwrite an existing card cover_image.
	_ = clipperPost(t, h, `{"url":"https://cover.example.com/p1","cover_image":"https://cdn.example.com/hero2.jpg","article_html":"<article><p>Updated body</p></article>","duplicate_mode":"update","reanalyze":false}`)
	cardAfter, err := st.GetCard(ctx, card.ID)
	if err != nil {
		t.Fatalf("GetCard after update: %v", err)
	}
	if cardAfter.CoverImage != "https://cdn.example.com/hero1.jpg" {
		t.Fatalf("existing card.CoverImage was overwritten: got %q, want hero1.jpg", cardAfter.CoverImage)
	}

	// 3. PATCH /api/v1/cards/:id rejects invalid URLs, allows valid URL, and clears on empty string.
	patchReq := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/v1/cards/%d", card.ID), strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := patchReq(`{"cover_image":"javascript:alert(1)"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("PATCH javascript: status = %d, want 400 (%s)", rec.Code, rec.Body.String())
	}
	if rec := patchReq(`{"cover_image":"data:image/png;base64,abc"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("PATCH data: status = %d, want 400 (%s)", rec.Code, rec.Body.String())
	}
	if rec := patchReq(`{"cover_image":"https://cdn.example.com/manual.png"}`); rec.Code != http.StatusOK {
		t.Fatalf("PATCH valid cover: status = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	cardManual, _ := st.GetCard(ctx, card.ID)
	if cardManual.CoverImage != "https://cdn.example.com/manual.png" {
		t.Fatalf("card.CoverImage after valid PATCH = %q, want manual.png", cardManual.CoverImage)
	}
	if rec := patchReq(`{"cover_image":""}`); rec.Code != http.StatusOK {
		t.Fatalf("PATCH clear cover: status = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	cardCleared, _ := st.GetCard(ctx, card.ID)
	if cardCleared.CoverImage != "" {
		t.Fatalf("card.CoverImage after clear PATCH = %q, want empty", cardCleared.CoverImage)
	}

	// 4. Now that the card has no cover_image, duplicate_mode=update fills it.
	_ = clipperPost(t, h, `{"url":"https://cover.example.com/p1","cover_image":"https://cdn.example.com/refilled.jpg","article_html":"<article><p>Updated body 2</p></article>","duplicate_mode":"update","reanalyze":false}`)
	cardRefilled, _ := st.GetCard(ctx, card.ID)
	if cardRefilled.CoverImage != "https://cdn.example.com/refilled.jpg" {
		t.Fatalf("card.CoverImage after empty update = %q, want refilled.jpg", cardRefilled.CoverImage)
	}

	// 5. Invalid cover_image on capture is silently dropped.
	bad := clipperPost(t, h, `{"url":"https://cover.example.com/p2","title":"Bad Cover","cover_image":"javascript:alert(1)","article_html":"<article><p>Body 2</p></article>"}`)
	badIDs := clipperIDs(bad["card_ids"])
	badCard, _ := st.GetCard(ctx, badIDs[0])
	if badCard.CoverImage != "" {
		t.Fatalf("badCard.CoverImage = %q, want empty", badCard.CoverImage)
	}
}
