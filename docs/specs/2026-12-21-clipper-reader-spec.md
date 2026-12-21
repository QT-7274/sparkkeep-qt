# Spec: Cubox-Style Web Clipper & In-App Article Reader

- **Date**: 2026-12-21
- **Branch**: `feat/clipper-reader` (branched from `main` at `9c0cb66`)
- **Scope**: Chrome extension DOM-based web clipping + backend sanitization/dedup/search/AI integration + SparkKeep CardModal in-app original article reader.
- **Out of Scope**: `makers-proxy/` changes, production deployment, COS image uploading (v2 — v1 leaves a clean `ImageProcessor` hook), in-reader text highlighting/annotations (v2).

---

## 1. Backend Requirements

### 1.1 HTML Sanitization, ImageProcessor Hook & Safe Truncation (`internal/sanitizehtml`)
- Define `type ImageProcessor interface { Process(src string) (string, bool) }` with a default v1 implementation:
  - Keeps valid `http://` and `https://` image URLs as-is.
  - Strips `data:image/...` URIs larger than **8 KB** (`8192` bytes) to prevent base64 bloat in SQLite.
  - Rejects non-image `data:`, `javascript:`, `vbscript:`, etc.
  - Allows v2 COS upload to be swapped in cleanly without touching sanitizer internals.
- Replace naive byte slicing (`clipBytes`) with **UTF-8 and HTML-tag-safe truncation** (`SanitizeWithOptions` / `SanitizeAndTruncate`) at **500 KB** (`500_000` bytes) of sanitized HTML, returning `(html string, truncated bool)`:
  - Never splits multi-byte UTF-8 sequences (e.g., Chinese characters).
  - Never leaves unclosed or half-written HTML tags; properly closes all open ancestor tags when truncating.
- Strip active/dangerous content: `<script>`, `<style>`, `<noscript>`, `<iframe>`, `<object>`, `<embed>`, `<form>`, `<input>`, `<button>`, `<textarea>`, `<select>`, `<svg>`, `<math>`, `on*` event handlers, `style`, `srcdoc`, `javascript:` URLs.
- Preserve readable semantic HTML: headings, paragraphs, lists, blockquotes, `<pre>`/`<code>`, tables, links (`target="_blank" rel="noopener noreferrer"`), images (`src`, `alt`, `title`, `loading="lazy"`), figures, inline formatting.

### 1.2 Database Migration (`0023_capture_article_html.sql`) & URL Normalization (`internal/urlnorm`)
- Migration `0023_capture_article_html.sql` (on top of `main` v22):
  - Add `article_html TEXT NOT NULL DEFAULT ''` to `captures`.
  - Add `article_truncated INTEGER NOT NULL DEFAULT 0` to `captures`.
  - Add `normalized_url TEXT NOT NULL DEFAULT ''` to `captures`.
  - Drop unique constraint on `idx_captures_source` and recreate as non-unique `idx_captures_source` on `captures(source_url) WHERE source_url <> ''` so explicit `duplicate_mode="new"` can store a new capture for an already-clipped URL.
  - Create non-unique index `idx_captures_normalized_url` on `captures(normalized_url) WHERE normalized_url <> ''`.
- URL Normalization (`internal/urlnorm`):
  - Lowercase scheme and host.
  - Strip `#fragment`.
  - Strip default ports (`:80` for http, `:443` for https).
  - Strip universal tracking query params: `utm_*`, `fbclid`, `gclid`, `mc_cid`, `mc_eid`, `ref_src`, `ref_url`, `spm`, `igshid`.
  - Preserve content-identifying params (e.g. WeChat `__biz`, `mid`, `idx`, `sn`, Zhihu/X IDs).
  - Sort remaining query parameters canonically.
  - Trim trailing slash on non-root paths.
- Plain text storage & Full-Text Search:
  - Store up to **50,000 runes** of plain text in `captures.text` (increased from 20,000).
  - Extend `Store.ListCards` query filtering so when `f.Query != ""`, in addition to `cards_fts`, `source_url LIKE`, and tag `LIKE`, it matches `EXISTS (SELECT 1 FROM captures cap WHERE cap.id = cards.capture_id AND LOWER(cap.text) LIKE ? ESCAPE '\')` with proper LIKE wildcard escaping for accurate Chinese and English substring recall.
- AI Triage Cap:
  - Keep existing `analyze.PromptForWithTypes` 4,000-char `BODY` truncation untouched (zero regression on Telegram/Slack/other channels).

### 1.3 Dedup Lookup, Overwrite-Update, Tag Merging & Auth Check (`internal/core`, `internal/web`)
- `GET /api/v1/captures/lookup?url=...` (authenticated):
  - Normalizes `url` and looks up the matching capture (by `normalized_url`, falling back to exact `source_url` for pre-v23 rows) and linked card.
  - Returns `{ ok: true, found: bool, capture_id?: int64, card_id?: int64, title?: string, has_article?: bool, created_at?: string }`.
- `GET /api/v1/auth/check` (authenticated):
  - Lightweight endpoint returning `{ ok: true }` behind the auth middleware so the extension's "Test Connection" accurately distinguishes network failure, edge gate `401 gate_password_required`, and invalid Master Token `401`.
- `POST /api/v1/capture` (JSON):
  - Accepts optional `duplicate_mode` (`"auto"` default | `"update"` | `"new"`) and `reanalyze` (`*bool`).
  - Enforces safe JSON body cap (2 MiB on server; extension pre-trims to <= 900 KB for Makers 1 MB edge limit).
  - `duplicate_mode == "update"` when existing capture/card found:
    - Updates `captures.article_html`, `captures.article_truncated`, `captures.text` (up to 50,000 runes), `captures.normalized_url`, and `captures.title` (only if non-empty and old title empty).
    - **Strictly preserves** existing card notes/comments, status, horizon, and existing tags.
    - Merges/appends any plugin-supplied `tags` onto existing card tags (deduplicated, never wiping existing tags).
    - If `reanalyze == true` (or omitted and existing capture had empty `article_html`), runs non-destructive in-place `ReanalyzeCard` (never destructive `Retry`).
    - Returns `{ ok: true, card_ids: [cardID], updated: true, article_truncated: bool }`.
  - `duplicate_mode == "new"`:
    - Bypasses dedup check and creates a new capture and card.
  - For new captures, `applyCapturePrefs` **merges** plugin-supplied `tags` with AI-generated tags instead of replacing them.
- `GET /api/v1/captures/{id}`:
  - Returns `article_html` and `article_truncated` on `data`.

---

## 2. Chrome Extension Requirements (`extension/`)

### 2.1 Content Extractor (`extension/extractor.js`)
- General Readability-style main-content extraction + lightweight site adapters:
  - **WeChat MP (`mp.weixin.qq.com`)**: prefer `#js_content`, restore `data-src` -> `src`.
  - **Zhihu (`zhihu.com`, `zhuanlan.zhihu.com`)**: restore `data-actualsrc` / `data-original` -> `src`; distinguish Zhuanlan (`.Post-RichTextContainer` / `.RichText`) vs Answer (`.AnswerItem .RichContent-inner` / `.RichText`), preferring focused/main answer.
  - **X / Twitter (`x.com`, `twitter.com`)**: extract main tweet (`article[data-testid="tweet"]`) + contiguous same-author thread tweets + attached media images (`img[src*="pbs.twimg.com/media"]`).
- Generic lazy-load image restoration (`data-src`, `data-actualsrc`, `data-original`, `data-lazy-src`) resolved to absolute URLs.
- Strip oversized `data:image` base64 URIs (> 8 KB).
- Pre-trim extracted HTML so serialized JSON payload stays **<= 900 KB** (safe under Makers 1 MB edge limit).
- Return `{ title, url, html, text, charCount, imageCount, truncated, qualityWarning, selectedText }`.
- Set `qualityWarning = true` when extracted text is < 100 chars or extraction failed.

### 2.2 Popup & Background (`extension/popup.*`, `extension/background.js`)
- On popup open: display extracted title, char count, image count, preview snippet, and truncation notice if pre-trimmed. "Save readable article body" checked by default.
- If `qualityWarning` is true: show a clear warning banner with 1-click fallback buttons ("Use selected text" when selection exists; "Save URL only").
- On popup open (when configured): call `GET /api/v1/captures/lookup?url=...` with `credentials: 'include'`. If found, show duplicate banner letting the user choose:
  - **Update existing article** (preserving notes & tags), with a "Re-run AI triage" checkbox (checked by default if `!has_article`, unchecked if `has_article`).
  - **Save as new**.
- All API calls use `credentials: 'include'`. Distinguish:
  - `401` with `error === "gate_password_required"` -> "Site gate locked — unlock in this browser first"
  - `401` invalid token -> "Invalid Master Token — check settings or re-pair"
  - Network error -> "Server unreachable"
- "Test Connection" calls `GET /api/v1/auth/check` so it validates both reachability, edge gate, and Master Token.

---

## 3. Frontend Article Reader Requirements (`frontend/`)
- Clear toggle between **Card Summary** view and **Original Article** view in `CardModal.tsx` (no duplicate rendering in raw-data view).
- Dark mode & typography polish using existing CSS variables.
- Horizontal scroll containers for both `<pre>` code blocks and `<table>` elements so wide content never breaks modal width.
- `referrerPolicy="no-referrer"` on article `<img>` tags + click-to-zoom lightbox overlay.
- When `article_truncated` is true, show a clear top banner linking to `source_url` (localized across all 7 locales: `en`, `zh`, `de`, `es`, `fr`, `pt-BR`, `ro`).
- Preserve external link to original `source_url`.
