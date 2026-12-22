// SparkKeep readable article extractor (Cubox-style DOM clip).
// Runs in the page context via chrome.scripting.executeScript.
(function () {
  const MAX_HTML_BYTES = 750000; // Keeps total JSON payload safely <= 900 KB (under Makers 1 MB edge limit)
  const MAX_DATA_IMAGE_BYTES = 8192;
  const MAX_COVER_URL_LEN = 2048;
  const MIN_COVER_DIM = 200;

  const REMOVE_SELECTOR = [
    'script', 'style', 'noscript', 'iframe', 'object', 'embed', 'form',
    'nav', 'footer', 'header', 'aside', 'button', 'input', 'textarea', 'select',
    '[role="navigation"]', '[role="banner"]', '[role="contentinfo"]',
    '.nav', '.navbar', '.menu', '.sidebar', '.footer', '.header', '.ads',
    '.advertisement', '.cookie', '.modal', '.popup', '.share', '.social',
    '.comment', '.comments', '#comments', '.related', '.newsletter'
  ].join(',');

  const CONTENT_SELECTORS = [
    'article', '[role="main"]', 'main',
    '.post-content', '.article-content', '.entry-content', '.post-body',
    '.article-body', '.story-body', '.content__body', '.RichTextStoryBody',
    '#article-body', '#content', '.markdown-body', '.prose'
  ];

  const ALLOWED_TAGS = new Set([
    'H1', 'H2', 'H3', 'H4', 'H5', 'H6', 'P', 'BR', 'HR', 'UL', 'OL', 'LI',
    'BLOCKQUOTE', 'PRE', 'CODE', 'TABLE', 'THEAD', 'TBODY', 'TFOOT', 'TR', 'TH', 'TD', 'CAPTION',
    'A', 'IMG', 'STRONG', 'B', 'EM', 'I', 'U', 'S', 'MARK', 'SUB', 'SUP',
    'FIGURE', 'FIGCAPTION', 'DIV', 'SPAN', 'SECTION', 'ARTICLE'
  ]);
  const VOID_TAGS = new Set(['BR', 'HR', 'IMG']);

  function absURL(u) {
    if (!u) return '';
    const trimmed = String(u).trim();
    if (!trimmed) return '';
    if (/^data:image\//i.test(trimmed)) return trimmed;
    try {
      const parsed = new URL(trimmed, document.baseURI);
      if (parsed.protocol === 'http:' || parsed.protocol === 'https:') {
        return parsed.href;
      }
      return '';
    } catch {
      return '';
    }
  }

  function isValidImageSrc(src) {
    if (!src) return false;
    if (/^data:image\//i.test(src)) {
      return src.length <= MAX_DATA_IMAGE_BYTES;
    }
    return /^https?:\/\//i.test(src);
  }

  function resolveLazyImageSrc(img) {
    const candidates = [
      img.getAttribute('data-actualsrc'),
      img.getAttribute('data-original'),
      img.getAttribute('data-src'),
      img.getAttribute('data-lazy-src'),
      img.getAttribute('src'),
    ];
    for (const c of candidates) {
      if (!c) continue;
      const trimmed = c.trim();
      if (!trimmed) continue;
      // Skip tiny placeholder SVGs/GIFs when a real lazy-load URL exists
      if (/^data:image\/(svg\+xml|gif)/i.test(trimmed) && candidates.some((x) => x && /^https?:\/\//i.test(x.trim()))) {
        continue;
      }
      const resolved = absURL(trimmed);
      if (isValidImageSrc(resolved)) return resolved;
    }
    return '';
  }

  function charCount(text) {
    const t = (text || '').replace(/\s+/g, ' ').trim();
    return t.length;
  }

  function wordScore(text) {
    const t = (text || '').replace(/\s+/g, ' ').trim();
    if (!t) return 0;
    const cjk = t.match(/[぀-ヿ㐀-鿿豈-﫿]/g);
    const cjkCount = cjk ? cjk.length : 0;
    const latin = t.replace(/[぀-ヿ㐀-鿿豈-﫿]/g, ' ')
      .split(/\s+/).filter(Boolean).length;
    return cjkCount + latin;
  }

  function meta(name) {
    const el = document.querySelector(`meta[name="${name}"], meta[property="${name}"], meta[property="og:${name}"]`);
    return el ? (el.getAttribute('content') || '').trim() : '';
  }

  function normalizeCoverUrl(raw) {
    if (!raw) return '';
    const trimmed = String(raw).trim();
    if (!trimmed || trimmed.length > MAX_COVER_URL_LEN) return '';
    if (/^(data|javascript|file|blob|vbscript):/i.test(trimmed)) return '';
    try {
      const parsed = new URL(trimmed, location.href);
      if ((parsed.protocol !== 'http:' && parsed.protocol !== 'https:') || !parsed.hostname) {
        return '';
      }
      if (parsed.href.length > MAX_COVER_URL_LEN) return '';
      return parsed.href;
    } catch {
      return '';
    }
  }

  function measurableDim(img, axis) {
    const attrName = axis === 'w' ? 'width' : 'height';
    const natName = axis === 'w' ? 'naturalWidth' : 'naturalHeight';
    const nat = Number(img[natName]) || 0;
    if (nat > 0) return nat;
    const attrRaw = img.getAttribute(attrName);
    if (attrRaw != null && /^\d+(?:\.\d+)?(?:px)?$/i.test(String(attrRaw).trim())) {
      const parsed = parseFloat(String(attrRaw).trim());
      if (parsed > 0) return parsed;
    }
    const prop = Number(img[attrName]) || 0;
    if (prop > 0) return prop;
    if (typeof img.getBoundingClientRect === 'function') {
      const rect = img.getBoundingClientRect();
      const val = axis === 'w' ? rect.width : rect.height;
      if (val > 0) return val;
    }
    return 0;
  }

  function isLikelyNonCoverImage(img, resolvedUrl) {
    // Check the path only, so hosts such as pixel.example.com or icon.example.com
    // do not disqualify an otherwise valid image.
    let pathLower = '';
    try {
      pathLower = new URL(resolvedUrl).pathname.toLowerCase();
    } catch {
      pathLower = resolvedUrl.toLowerCase();
    }
    if (
      pathLower.includes('/profile_images/') ||
      pathLower.includes('/emoji/') ||
      pathLower.includes('twemoji') ||
      pathLower.includes('favicon') ||
      /(?:^|[\/._-])(avatar|logo|icon|emoji|badge|spinner|pixel|tracking|1x1)(?:$|[\/._-])/i.test(pathLower)
    ) {
      return true;
    }
    if (img) {
      const hint = [
        img.getAttribute('class') || '',
        img.getAttribute('id') || '',
        img.getAttribute('alt') || '',
      ].join(' ');
      if (/(?:^|[\s_-])(avatar|logo|icon|emoji|badge|favicon|spinner|tracking|pixel)(?:$|[\s_-])/i.test(hint)) {
        return true;
      }
      const w = measurableDim(img, 'w');
      const h = measurableDim(img, 'h');
      if ((w > 0 && w < MIN_COVER_DIM) || (h > 0 && h < MIN_COVER_DIM)) {
        return true;
      }
    }
    return false;
  }

  function extractImageCandidate(img, attrOrder) {
    if (!img) return '';
    for (const attr of attrOrder) {
      const raw = img.getAttribute(attr);
      if (!raw) continue;
      const url = normalizeCoverUrl(raw);
      if (!url) continue;
      if (isLikelyNonCoverImage(img, url)) continue;
      return url;
    }
    return '';
  }

  function pickFirstLargeImage(container, attrOrder) {
    if (!container || typeof container.querySelectorAll !== 'function') return '';
    const imgs = container.querySelectorAll('img');
    for (const img of imgs) {
      const url = extractImageCandidate(img, attrOrder);
      if (url) return url;
    }
    return '';
  }

  function extractMetaCover(selectors) {
    for (const sel of selectors) {
      const els = document.querySelectorAll(sel);
      for (const el of els) {
        const raw = el.tagName === 'LINK' ? el.getAttribute('href') : el.getAttribute('content');
        const url = normalizeCoverUrl(raw);
        if (url) return url;
      }
    }
    return '';
  }

  function extractCoverImage(host, adapter, pickedRoot) {
    if (host === 'mp.weixin.qq.com' || adapter === 'wechat') {
      const og = extractMetaCover(['meta[property="og:image"]', 'meta[name="og:image"]']);
      if (og) return og;
      const body = document.querySelector('#js_content') || pickedRoot;
      return pickFirstLargeImage(body, ['data-src', 'data-original', 'src']);
    }
    if (host === 'zhihu.com' || host.endsWith('.zhihu.com') || (adapter && adapter.startsWith('zhihu'))) {
      const og = extractMetaCover(['meta[property="og:image"]', 'meta[name="og:image"]']);
      if (og) return og;
      const titleImg = document.querySelector('img.TitleImage, .TitleImage img');
      const titleCand = extractImageCandidate(titleImg, ['data-actualsrc', 'data-original', 'src']);
      if (titleCand) return titleCand;
      return pickFirstLargeImage(pickedRoot, ['data-actualsrc', 'data-original', 'data-src', 'src']);
    }
    if (host === 'x.com' || host === 'twitter.com' || host.endsWith('.x.com') || host.endsWith('.twitter.com') || adapter === 'x-thread') {
      // Only take tweet media images; exclude avatars/emojis; text-only tweets return "".
      if (!pickedRoot) return '';
      const imgs = pickedRoot.querySelectorAll('img');
      for (const img of imgs) {
        const url = extractImageCandidate(img, ['src']);
        if (url) return url;
      }
      return '';
    }
    const metaCover = extractMetaCover([
      'meta[property="og:image"]',
      'meta[name="og:image"]',
      'meta[name="twitter:image"]',
      'meta[property="twitter:image"]',
      'link[rel="image_src"]',
    ]);
    if (metaCover) return metaCover;
    return pickFirstLargeImage(pickedRoot, ['data-actualsrc', 'data-original', 'data-src', 'data-lazy-src', 'src']);
  }

  function extractWeChat() {
    const content = document.querySelector('#js_content');
    if (!content) return null;
    const titleEl = document.querySelector('#activity-name');
    const title = (titleEl && titleEl.innerText ? titleEl.innerText.trim() : '') || meta('title') || document.title;
    return { root: content, title, adapter: 'wechat' };
  }

  function extractZhihu() {
    const host = (location.hostname || '').toLowerCase();
    if (host === 'zhuanlan.zhihu.com') {
      const root = document.querySelector('.Post-RichTextContainer') ||
        document.querySelector('.Post-RichText') ||
        document.querySelector('.RichText');
      if (root) {
        const titleEl = document.querySelector('.Post-Title');
        const title = (titleEl && titleEl.innerText ? titleEl.innerText.trim() : '') || meta('title') || document.title;
        return { root, title, adapter: 'zhihu-zhuanlan' };
      }
    }
    // Question / Answer page: prefer focused answer container first
    const focused = document.querySelector('.QuestionAnswer-content .RichContent-inner') ||
      document.querySelector('.AnswerItem .RichContent-inner') ||
      document.querySelector('.RichText');
    if (focused) {
      const titleEl = document.querySelector('.QuestionHeader-title');
      const title = (titleEl && titleEl.innerText ? titleEl.innerText.trim() : '') || meta('title') || document.title;
      return { root: focused, title, adapter: 'zhihu-answer' };
    }
    return null;
  }

  function extractXAuthorHandle(tweetEl) {
    const userLinks = tweetEl.querySelectorAll('div[data-testid="User-Name"] a[href^="/"]');
    for (const a of userLinks) {
      const href = (a.getAttribute('href') || '').trim();
      if (/^\/[A-Za-z0-9_]+$/.test(href)) {
        return href.toLowerCase();
      }
    }
    return '';
  }

  function extractX() {
    const tweets = Array.from(document.querySelectorAll('article[data-testid="tweet"]'));
    if (tweets.length === 0) return null;

    // Identify main tweet (status URL match or first tweet)
    const statusMatch = (location.pathname || '').match(/\/status\/(\d+)/);
    let mainIdx = 0;
    if (statusMatch) {
      const sid = statusMatch[1];
      const foundIdx = tweets.findIndex((t) => t.querySelector(`a[href*="/status/${sid}"]`));
      if (foundIdx >= 0) mainIdx = foundIdx;
    }

    const mainAuthor = extractXAuthorHandle(tweets[mainIdx]);
    const threadTweets = [tweets[mainIdx]];
    if (mainAuthor) {
      // Collect contiguous same-author thread tweets preceding the main tweet
      // (kept in chronological order, above the main tweet).
      const before = [];
      for (let i = mainIdx - 1; i >= 0; i--) {
        const author = extractXAuthorHandle(tweets[i]);
        if (author === mainAuthor) {
          before.unshift(tweets[i]);
        } else {
          break;
        }
      }
      threadTweets.unshift(...before);
      // Collect contiguous same-author thread tweets following the main tweet
      for (let i = mainIdx + 1; i < tweets.length; i++) {
        const author = extractXAuthorHandle(tweets[i]);
        if (author === mainAuthor) {
          threadTweets.push(tweets[i]);
        } else {
          break;
        }
      }
    }

    const container = document.createElement('article');
    threadTweets.forEach((tw, idx) => {
      const sec = document.createElement('section');
      const textEl = tw.querySelector('[data-testid="tweetText"]');
      if (textEl) {
        const p = document.createElement('p');
        p.innerHTML = textEl.innerHTML;
        sec.appendChild(p);
      }
      const imgs = tw.querySelectorAll('img[src*="pbs.twimg.com/media"]');
      imgs.forEach((img) => {
        const src = absURL(img.getAttribute('src'));
        if (isValidImageSrc(src)) {
          const fig = document.createElement('figure');
          const im = document.createElement('img');
          im.setAttribute('src', src);
          if (img.getAttribute('alt')) im.setAttribute('alt', img.getAttribute('alt'));
          fig.appendChild(im);
          sec.appendChild(fig);
        }
      });
      if (idx < threadTweets.length - 1) {
        sec.appendChild(document.createElement('hr'));
      }
      if (sec.childNodes.length > 0) container.appendChild(sec);
    });

    if (container.childNodes.length === 0) return null;
    const title = meta('title') || document.title;
    return { root: container, title, adapter: 'x-thread', prebuilt: true };
  }

  function scoreNode(el) {
    const text = (el.innerText || '').replace(/\s+/g, ' ').trim();
    const wc = wordScore(text);
    const ps = el.querySelectorAll('p').length;
    const links = el.querySelectorAll('a').length;
    return wc + ps * 30 - links * 5;
  }

  function pickGenericRoot() {
    for (const sel of CONTENT_SELECTORS) {
      const el = document.querySelector(sel);
      if (el && wordScore(el.innerText) > 80) return el;
    }
    let best = null;
    let bestScore = 0;
    document.querySelectorAll('div, section, article').forEach((el) => {
      const s = scoreNode(el);
      if (s > bestScore) {
        best = el;
        bestScore = s;
      }
    });
    return best || document.body;
  }

  function cleanClone(root, prebuilt) {
    const clone = prebuilt ? root : root.cloneNode(true);
    if (!prebuilt) {
      clone.querySelectorAll(REMOVE_SELECTOR).forEach((n) => n.remove());
    }
    clone.querySelectorAll('*').forEach((el) => {
      [...el.attributes].forEach((attr) => {
        const name = attr.name.toLowerCase();
        if (name.startsWith('on') || name === 'style' || name === 'srcdoc') {
          el.removeAttribute(attr.name);
        }
      });
      if (el.tagName === 'A' && el.getAttribute('href')) {
        const href = el.getAttribute('href');
        if (/^\s*javascript:/i.test(href)) {
          el.removeAttribute('href');
        } else {
          const resolved = absURL(href);
          if (resolved) el.setAttribute('href', resolved);
          else el.removeAttribute('href');
        }
      }
      if (el.tagName === 'IMG') {
        const src = resolveLazyImageSrc(el);
        if (src) {
          el.setAttribute('src', src);
        } else {
          el.remove();
          return;
        }
        ['srcset', 'data-src', 'data-actualsrc', 'data-original', 'data-lazy-src', 'loading'].forEach((a) => el.removeAttribute(a));
      }
    });
    return clone;
  }

  function utf8ByteLen(str) {
    try {
      return new TextEncoder().encode(str).length;
    } catch {
      return str.length * 3;
    }
  }

  function esc(s) {
    return String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
  }

  // Safely serialize DOM to clean HTML with strict UTF-8 byte budget so
  // tags and multi-byte characters are never broken.
  function serializeBounded(root, maxBytes) {
    const parts = [];
    let usedBytes = 0;
    let closingBytes = 0;
    let truncated = false;
    let imageCount = 0;

    function remaining() {
      return Math.max(0, maxBytes - usedBytes - closingBytes);
    }

    function appendText(raw) {
      const escaped = esc(raw);
      const bLen = utf8ByteLen(escaped);
      const rem = remaining();
      if (bLen <= rem) {
        parts.push(escaped);
        usedBytes += bLen;
        return;
      }
      // Binary-search safe cut in UTF-16 code points without splitting surrogates or entities
      let lo = 0;
      let hi = escaped.length;
      while (lo < hi) {
        const mid = (lo + hi + 1) >> 1;
        if (utf8ByteLen(escaped.slice(0, mid)) <= rem) lo = mid;
        else hi = mid - 1;
      }
      let cut = lo;
      // Avoid splitting a surrogate pair
      if (cut > 0 && escaped.charCodeAt(cut - 1) >= 0xd800 && escaped.charCodeAt(cut - 1) <= 0xdbff) {
        cut--;
      }
      // Avoid splitting an HTML entity
      const amp = escaped.lastIndexOf('&', cut - 1);
      if (amp >= 0 && !escaped.slice(amp, cut).includes(';') && cut - amp < 12) {
        cut = amp;
      }
      if (cut > 0) {
        const slice = escaped.slice(0, cut);
        parts.push(slice);
        usedBytes += utf8ByteLen(slice);
      }
      truncated = true;
    }

    function walk(n) {
      if (truncated || !n) return;
      if (n.nodeType === 3) {
        const v = n.nodeValue || '';
        if (v.trim()) appendText(v);
        return;
      }
      if (n.nodeType !== 1) return;
      const tag = n.tagName.toUpperCase();
      if (!ALLOWED_TAGS.has(tag)) {
        for (const child of Array.from(n.childNodes)) {
          if (truncated) break;
          walk(child);
        }
        return;
      }

      const lower = tag.toLowerCase();
      let attrs = '';
      if (tag === 'A') {
        const href = n.getAttribute('href');
        if (href) attrs += ` href="${esc(href)}"`;
      } else if (tag === 'IMG') {
        const src = n.getAttribute('src');
        if (!src || !isValidImageSrc(src)) return;
        attrs += ` src="${esc(src)}"`;
        const alt = n.getAttribute('alt');
        if (alt) attrs += ` alt="${esc(alt)}"`;
      } else if (tag === 'TD' || tag === 'TH') {
        const cs = n.getAttribute('colspan');
        const rs = n.getAttribute('rowspan');
        if (cs) attrs += ` colspan="${esc(cs)}"`;
        if (rs) attrs += ` rowspan="${esc(rs)}"`;
      }

      const openTag = `<${lower}${attrs}>`;
      const openLen = utf8ByteLen(openTag);

      if (VOID_TAGS.has(tag)) {
        if (openLen > remaining()) {
          truncated = true;
          return;
        }
        parts.push(openTag);
        usedBytes += openLen;
        if (tag === 'IMG') imageCount++;
        return;
      }

      const closeTag = `</${lower}>`;
      const closeLen = utf8ByteLen(closeTag);
      if (openLen + closeLen > remaining()) {
        truncated = true;
        return;
      }

      parts.push(openTag);
      usedBytes += openLen;
      closingBytes += closeLen;
      for (const child of Array.from(n.childNodes)) {
        if (truncated) break;
        walk(child);
      }
      closingBytes -= closeLen;
      parts.push(closeTag);
      usedBytes += closeLen;
    }

    for (const child of Array.from(root.childNodes)) {
      if (truncated) break;
      walk(child);
    }

    return {
      html: parts.join('').trim(),
      truncated,
      imageCount,
    };
  }

  window.__sparkkeepExtractArticle = function () {
    const selectedText = (window.getSelection ? String(window.getSelection()) : '').trim();
    const host = (location.hostname || '').toLowerCase();
    try {
      let picked = null;
      if (host === 'mp.weixin.qq.com') {
        picked = extractWeChat();
      } else if (host === 'zhihu.com' || host.endsWith('.zhihu.com')) {
        picked = extractZhihu();
      } else if (host === 'x.com' || host === 'twitter.com' || host.endsWith('.x.com') || host.endsWith('.twitter.com')) {
        picked = extractX();
      }
      if (!picked) {
        const root = pickGenericRoot();
        const title = meta('title') || document.title || '';
        picked = { root, title, adapter: 'generic', prebuilt: false };
      }

      const coverImage = extractCoverImage(host, picked.adapter, picked.root);
      const cleaned = cleanClone(picked.root, Boolean(picked.prebuilt));
      const text = (cleaned.innerText || cleaned.textContent || '').replace(/\n{3,}/g, '\n\n').trim();
      const { html, truncated, imageCount } = serializeBounded(cleaned, MAX_HTML_BYTES);
      const count = charCount(text);
      const qualityWarning = count < 100 || !html;

      return {
        title: (picked.title || document.title || '').trim(),
        url: location.href,
        coverImage,
        html,
        text: text.slice(0, 600),
        charCount: count,
        imageCount,
        truncated,
        qualityWarning,
        selectedText,
        adapter: picked.adapter,
      };
    } catch (err) {
      return {
        title: document.title || '',
        url: location.href,
        coverImage: '',
        html: '',
        text: '',
        charCount: 0,
        imageCount: 0,
        truncated: false,
        qualityWarning: true,
        selectedText,
        adapter: 'error',
        error: String(err && err.message ? err.message : err),
      };
    }
  };
})();
