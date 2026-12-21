// SparkKeep readable article extractor (Cubox-style DOM clip).
// Runs in the page context via chrome.scripting.executeScript.
(function () {
  if (window.__sparkkeepExtractArticle) return;

  const REMOVE_SELECTOR = [
    'script', 'style', 'noscript', 'iframe', 'object', 'embed', 'form',
    'nav', 'footer', 'header', 'aside', 'button', 'input', 'textarea', 'select',
    '[role="navigation"]', '[role="banner"]', '[role="contentinfo"]',
    '.nav', '.navbar', '.menu', '.sidebar', '.footer', '.header', '.ads',
    '.advertisement', '.cookie', '.modal', '.popup', '.share', '.social',
    '.comment', '.comments', '#comments', '.related', '.newsletter'
  ].join(",");

  const CONTENT_SELECTORS = [
    'article', '[role="main"]', 'main',
    '.post-content', '.article-content', '.entry-content', '.post-body',
    '.article-body', '.story-body', '.content__body', '.RichTextStoryBody',
    '#article-body', '#content', '.markdown-body', '.prose'
  ];

  function absURL(u) {
    try { return new URL(u, document.baseURI).href; } catch { return u; }
  }

  function wordCount(text) {
    const t = (text || '').replace(/\s+/g, ' ').trim();
    if (!t) return 0;
    // CJK characters count individually; otherwise split on whitespace.
    const cjk = t.match(/[\u3040-\u30ff\u3400-\u9fff\uf900-\ufaff]/g);
    const cjkCount = cjk ? cjk.length : 0;
    const latin = t.replace(/[\u3040-\u30ff\u3400-\u9fff\uf900-\ufaff]/g, ' ')
      .split(/\s+/).filter(Boolean).length;
    return cjkCount + latin;
  }

  function meta(name) {
    const el = document.querySelector(`meta[name="${name}"], meta[property="${name}"], meta[property="og:${name}"]`);
    return el ? (el.getAttribute('content') || '').trim() : '';
  }

  function cleanClone(root) {
    const clone = root.cloneNode(true);
    clone.querySelectorAll(REMOVE_SELECTOR).forEach((n) => n.remove());
    clone.querySelectorAll('*').forEach((el) => {
      [...el.attributes].forEach((attr) => {
        const name = attr.name.toLowerCase();
        if (name.startsWith('on') || name === 'style' || name === 'srcdoc') {
          el.removeAttribute(attr.name);
        }
      });
      if (el.tagName === 'A' && el.getAttribute('href')) {
        const href = el.getAttribute('href');
        if (/^\s*javascript:/i.test(href)) el.removeAttribute('href');
        else el.setAttribute("href", absURL(href));
      }
      if (el.tagName === 'IMG') {
        const src = el.getAttribute('src') || el.getAttribute('data-src') || el.getAttribute('data-original');
        if (src) el.setAttribute("src", absURL(src));
        ['srcset', 'data-src', 'data-original', 'loading'].forEach((a) => el.removeAttribute(a));
      }
    });
    return clone;
  }

  function scoreNode(el) {
    const text = (el.innerText || '').replace(/\s+/g, ' ').trim();
    const wc = wordCount(text);
    const ps = el.querySelectorAll('p').length;
    const links = el.querySelectorAll('a').length;
    return wc + ps * 30 - links * 5;
  }

  function pickRoot() {
    for (const sel of CONTENT_SELECTORS) {
      const el = document.querySelector(sel);
      if (el && wordCount(el.innerText) > 80) return el;
    }
    let best = null, bestScore = 0;
    document.querySelectorAll('div, section, article').forEach((el) => {
      const s = scoreNode(el);
      if (s > bestScore) { best = el; bestScore = s; }
    });
    return best || document.body;
  }

  function serialize(node) {
    const allowed = new Set([
      'H1','H2','H3','H4','H5','H6','P','BR','HR','UL','OL','LI',
      'BLOCKQUOTE','PRE','CODE','TABLE','THEAD','TBODY','TFOOT','TR','TH','TD','CAPTION',
      'A','IMG','STRONG','B','EM','I','U','S','MARK','SUB','SUP',
      'FIGURE','FIGCAPTION','DIV','SPAN','SECTION','ARTICLE'
    ]);
    const voidTags = new Set(["BR","HR","IMG"]);

    function esc(s) {
      return String(s).replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;').replace(/"/g,'&quot;');
    }

    function walk(n) {
      if (n.nodeType === Node.TEXT_NODE) return esc(n.nodeValue || "");
      if (n.nodeType !== Node.ELEMENT_NODE) return "";
      const tag = n.tagName;
      if (!allowed.has(tag)) {
        return Array.from(n.childNodes).map(walk).join('');
      }
      let attrs = '';
      if (tag === 'A' && n.getAttribute('href')) attrs += ` href="${esc(n.getAttribute('href'))}"`;
      if (tag === 'IMG') {
        if (n.getAttribute('src')) attrs += ` src="${esc(n.getAttribute('src'))}"`;
        if (n.getAttribute('alt')) attrs += ` alt="${esc(n.getAttribute('alt'))}"`;
      }
      if (['TH','TD'].includes(tag)) {
        if (n.getAttribute('colspan')) attrs += ` colspan="${esc(n.getAttribute('colspan'))}"`;
        if (n.getAttribute('rowspan')) attrs += ` rowspan="${esc(n.getAttribute('rowspan'))}"`;
      }
      if (voidTags.has(tag)) return `<${tag.toLowerCase()}${attrs} />`;
      const inner = Array.from(n.childNodes).map(walk).join('');
      return `<${tag.toLowerCase()}${attrs}>${inner}</${tag.toLowerCase()}>`;
    }

    return Array.from(node.childNodes).map(walk).join('');
  }

  window.__sparkkeepExtractArticle = function extractArticle() {
    const root = pickRoot();
    const cleaned = cleanClone(root);
    const html = serialize(cleaned);
    const text = (cleaned.innerText || '').replace(/\s+/g, ' ').trim();
    const title = (document.querySelector('meta[property="og:title"]')?.content ||
      document.querySelector('h1')?.innerText ||
      document.title ||
      '').trim();
    const byline = meta('author') || meta('article:author') || '';
    const siteName = meta('og:site_name') || location.hostname;
    const wc = wordCount(text);
    return {
      title,
      byline,
      siteName,
      html,
      text,
      wordCount: wc,
      excerpt: text.slice(0, 280),
      url: location.href,
    };
  };
})();
