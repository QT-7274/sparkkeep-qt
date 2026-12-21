package store

import (
	"context"
	"path/filepath"
	"testing"

	"sparkkeep/internal/port"
)

func TestCaptureNormalizedURLAndTruncatedFlag(t *testing.T) {
	s, ctx := newTestStore(t)

	c, err := s.CreateCapture(ctx, port.Capture{
		Kind:             "link",
		SourceURL:        "https://Example.COM/post/?utm_source=twitter&id=42#top",
		Title:            "My Post",
		Text:             "深入理解分布式共识算法与 SQLite WAL 架构",
		ArticleHTML:      "<p>深入理解分布式共识算法</p>",
		ArticleTruncated: true,
	})
	if err != nil {
		t.Fatalf("CreateCapture: %v", err)
	}
	if !c.ArticleTruncated {
		t.Fatalf("ArticleTruncated = false, want true")
	}
	if c.NormalizedURL != "https://example.com/post?id=42" {
		t.Fatalf("NormalizedURL = %q, want %q", c.NormalizedURL, "https://example.com/post?id=42")
	}

	got, err := s.GetCaptureByNormalizedURL(ctx, "https://example.com/post?id=42&fbclid=xyz#section")
	if err != nil {
		t.Fatalf("GetCaptureByNormalizedURL: %v", err)
	}
	if got.ID != c.ID || !got.ArticleTruncated {
		t.Fatalf("got capture %+v, want ID=%d ArticleTruncated=true", got, c.ID)
	}

	// Update capture clears truncated flag and updates article_html
	got.ArticleHTML = "<p>完整正文</p>"
	got.ArticleTruncated = false
	updated, err := s.UpdateCapture(ctx, got)
	if err != nil {
		t.Fatalf("UpdateCapture: %v", err)
	}
	if updated.ArticleTruncated || updated.ArticleHTML != "<p>完整正文</p>" {
		t.Fatalf("updated capture = %+v, want truncated=false and new HTML", updated)
	}

	// Second capture with same URL is allowed (supports duplicate_mode="new")
	c2, err := s.CreateCapture(ctx, port.Capture{
		Kind:      "link",
		SourceURL: "https://Example.COM/post/?utm_source=twitter&id=42#top",
		Title:     "My Post Copy",
	})
	if err != nil {
		t.Fatalf("second CreateCapture for same URL should succeed: %v", err)
	}
	if c2.ID == c.ID {
		t.Fatalf("expected distinct capture IDs")
	}
}

func TestListCardsSearchesCaptureTextIncludingChinese(t *testing.T) {
	s, ctx := newTestStore(t)

	capRec, err := s.CreateCapture(ctx, port.Capture{
		Kind:      "link",
		SourceURL: "https://mp.weixin.qq.com/s?__biz=MzA1&mid=1&idx=1&sn=abc",
		Title:     "WeChat Article",
		Text:      "这篇文章详细拆解了腾讯云对象存储与边缘代理的 100%_性能优化方案。",
	})
	if err != nil {
		t.Fatalf("CreateCapture: %v", err)
	}
	card, err := s.CreateCard(ctx, port.Card{
		CaptureID: &capRec.ID,
		Title:     "Generic Card Title",
		Summary:   "Short summary without keywords",
		Horizon:   port.HorizonShortTerm,
		Status:    port.StatusInbox,
		SourceURL: capRec.SourceURL,
	})
	if err != nil {
		t.Fatalf("CreateCard: %v", err)
	}

	// GetCardByCaptureID
	byCap, err := s.GetCardByCaptureID(ctx, capRec.ID)
	if err != nil {
		t.Fatalf("GetCardByCaptureID: %v", err)
	}
	if byCap.ID != card.ID {
		t.Fatalf("GetCardByCaptureID = %d, want %d", byCap.ID, card.ID)
	}

	// Chinese substring search in capture.text
	found, err := s.ListCards(ctx, port.CardFilter{Query: "边缘代理"})
	if err != nil {
		t.Fatalf("ListCards Chinese query: %v", err)
	}
	if len(found) != 1 || found[0].ID != card.ID {
		t.Fatalf("ListCards('边缘代理') = %d cards, want card %d", len(found), card.ID)
	}

	// Escaped LIKE wildcard search ("100%_")
	foundWild, err := s.ListCards(ctx, port.CardFilter{Query: "100%_性能"})
	if err != nil {
		t.Fatalf("ListCards wildcard query: %v", err)
	}
	if len(foundWild) != 1 || foundWild[0].ID != card.ID {
		t.Fatalf("ListCards('100%%_性能') = %d cards, want card %d", len(foundWild), card.ID)
	}

	// Non-matching query returns 0
	notFound, err := s.ListCards(ctx, port.CardFilter{Query: "不存在的关键词"})
	if err != nil {
		t.Fatalf("ListCards missing query: %v", err)
	}
	if len(notFound) != 0 {
		t.Fatalf("ListCards missing = %d cards, want 0", len(notFound))
	}
}

func TestBackfillNormalizedURLForLegacyRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	s, err := New(path)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx := context.Background()
	c, err := s.CreateCapture(ctx, port.Capture{
		Kind:      "link",
		SourceURL: "https://X.com/p/?utm_source=newsletter#frag",
		Title:     "Legacy",
	})
	if err != nil {
		t.Fatalf("CreateCapture: %v", err)
	}
	// Simulate a row written before v23 (normalized_url left empty).
	if _, err := s.db.Exec("UPDATE captures SET normalized_url = '' WHERE id = ?", c.ID); err != nil {
		t.Fatalf("clear normalized_url: %v", err)
	}
	s.Close()

	s2, err := New(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s2.Close()
	got, err := s2.GetCaptureByNormalizedURL(ctx, "https://x.com/p")
	if err != nil {
		t.Fatalf("GetCaptureByNormalizedURL clean URL: %v", err)
	}
	if got.ID != c.ID {
		t.Fatalf("got id %d, want %d", got.ID, c.ID)
	}
	if got.NormalizedURL != "https://x.com/p" {
		t.Fatalf("backfilled normalized_url = %q, want %q", got.NormalizedURL, "https://x.com/p")
	}
}
