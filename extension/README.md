# Sparkkeep Web Clipper

Capture the **readable article body** from the current tab (Cubox-style) into your private Sparkkeep instance.

## What it captures

- Page title, canonical URL
- Optional selected quote + personal note + horizon/tags
- **Readable article HTML** extracted from the logged-in browser DOM (headings, paragraphs, lists, quotes, code, tables, links, images)
- Images stay as original remote URLs (not re-hosted in v1)

## Install (unpacked)

1. Open `chrome://extensions` (or Edge/Brave equivalent)
2. Enable **Developer mode**
3. **Load unpacked** → select this `extension/` folder

## Connect

1. Open `https://spark.qblog.top` in this browser and unlock the EdgeOne password gate
2. Pair via **Settings → Integrations → 1-Click Pair Extension**, or enter Server URL + Master Token manually
3. Click the extension icon on any article → preview word count → **Capture Spark**

### Edge gate note

Public access goes through an EdgeOne cookie gate (`sk_gate`). The extension sends `credentials: 'include'` so that cookie is attached. If capture fails with "Gate locked", unlock the site in the same browser profile first. The gate is not weakened; no secrets are stored in the extension package.

## Shortcut

- `Alt+Shift+S` opens the clipper popup
