# SparkKeep Card Cover / Hero Image Specification

**Date:** 2026-12-22
**Branch:** `feat/cover-images` (branched from `feat/clipper-reader`)
**Status:** Agreed

## 1. Goal & Scope
Extract, store, and display a cover/hero image URL for captured links across both the Chrome extension clipper and backend URL scraping, while keeping existing text-only layouts intact when no cover image is available or when an external image fails to load.

## 2. Database & Models
- Migration `0024_card_cover_image.sql`:
  - `ALTER TABLE cards ADD COLUMN cover_image TEXT NOT NULL DEFAULT '';`
  - `ALTER TABLE captures ADD COLUMN cover_image TEXT NOT NULL DEFAULT '';`
- `port.Card` and `port.Capture`: add `CoverImage string` (`json:"cover_image"`).
- `port.CardPatch`: add `CoverImage *string`.
- Update all `cards` and `captures` SQL queries, inserts, updates, and scans in `internal/store/`.

## 3. URL Validation & Resolution
- Shared helper `urlnorm.NormalizeCoverImageURL(rawURL, baseURL string) string`:
  - Trim whitespace; return `""` if empty.
  - Resolve relative URLs against `baseURL` when provided.
  - Accept only `http://` or `https://` with a non-empty host; reject `data:`, `javascript:`, `file:`, and other schemes.
  - Reject URLs exceeding 2048 bytes/characters.

## 4. Extraction Rules
### Backend (`internal/capture`)
- Static HTML: extract `og:image` then `twitter:image` (supporting both attribute orders, single/double quotes, HTML entity unescaping) and validate/resolve against the page URL.
- Headless (`chromedp`): evaluate `meta[property="og:image"]` then `meta[name="twitter:image"]` and validate/resolve against the page URL.

### Chrome Extension (`extension/`)
- Resolve relative URLs against `location.href`, require `http:`/`https:`, max length 2048.
- Site-specific adapters:
  - **WeChat (`mp.weixin.qq.com`)**: `og:image` first, else first valid large image in `#js_content` (preferring `data-src`).
  - **Zhihu (`zhihu.com` / `zhuanlan.zhihu.com`)**: `og:image` first, else `.TitleImage` image or first valid large `data-actualsrc`/`data-original` image in body.
  - **X (`x.com` / `twitter.com`)**: tweet media images only (excluding `profile_images`, emojis, small icons); text-only tweets return `""`.
  - **Generic**: `og:image` -> `twitter:image` -> `link[rel="image_src"]` -> first valid large body image (skipping <200px width/height when measurable, avatars/logos/icons/emojis/1x1 tracking pixels, and non-http(s) URLs).
- Include `cover_image` in both popup and right-click payloads.
- Popup preview shows a small thumbnail (`referrerPolicy="no-referrer"`, auto-hides on error) with a one-click remove button before saving.

## 5. Core & API Behavior
- `CaptureShare`: prefer validated `share.CoverImage`, fallback to validated `fetched.CoverImage`; persist on `Capture` and created `Card`(s).
- `UpdateCaptureArticle`: when validated `share.CoverImage != ""`, update `Capture.CoverImage`. On the linked card (including legacy-card backfill), set `Card.CoverImage` **only if** the card's current `CoverImage` is empty (never overwrite an existing or manually edited cover).
- `POST /api/capture`: accept optional `cover_image`.
- `PATCH /api/cards/:id`: accept optional `cover_image` (`*string`); empty string clears it, non-empty must pass `NormalizeCoverImageURL(val, "")` or return `400 Bad Request`.

## 6. Frontend UI
- Dedicated stylesheet `frontend/src/styles/cover-image.css`.
- All cover `<img>` elements use `referrerPolicy="no-referrer"` and cleanly collapse on load error via `failedCoverUrl === coverImage` state (no stale state, no lint warnings).
- **Board (`CardItem`)**: `comfortable` mode shows a 136px rounded top banner (`object-cover`, `loading="lazy"`); `compact` mode hides cover images.
- **Detail Modal (`CardModal`)**: top banner above title (`max-height: 220px`, click opens lightbox) + lightweight edit/set/clear cover URL control with validation.
- **Triage (`SwipeCard`)**: bounded top cover banner; `TriageList` remains compact without cover images.
- All locales updated in parity.
