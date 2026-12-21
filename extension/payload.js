// SparkKeep clipper payload helpers (shared by popup.js and background.js).
// Loaded as a classic script in the popup and via importScripts in the service worker.
(function (root) {
  const MAX_REQUEST_BYTES = 900 * 1024; // stay under the Makers 1 MB edge body limit
  const te = typeof TextEncoder !== 'undefined' ? new TextEncoder() : null;

  function utf8Len(str) {
    if (te) return te.encode(str).length;
    return unescape(encodeURIComponent(str)).length;
  }

  function jsonBytes(payload) {
    return utf8Len(JSON.stringify(payload));
  }

  function isVoid(tag) {
    return ['area', 'base', 'br', 'col', 'embed', 'hr', 'img', 'input', 'link', 'meta', 'source', 'track', 'wbr'].includes(tag);
  }

  // Returns the largest prefix of sanitized HTML within maxBytes (UTF-8),
  // never cutting inside a tag, an entity, or a surrogate pair, and closing
  // any elements left open at the cut.
  function truncateHtmlSafe(html, maxBytes) {
    if (maxBytes <= 0) return '';
    if (utf8Len(html) <= maxBytes) return html;
    const stack = [];
    let out = '';
    let used = 0;
    let i = 0;
    const closingCost = () => stack.reduce((n, t) => n + t.length + 3, 0);

    while (i < html.length) {
      const ch = html[i];
      if (ch === '<') {
        const end = html.indexOf('>', i);
        if (end < 0) break;
        const tagText = html.slice(i, end + 1);
        const m = /^<\s*(\/?)\s*([a-zA-Z0-9]+)/.exec(tagText);
        const extraClose = [];
        if (m) {
          const name = m[2].toLowerCase();
          if (m[1] === '/') {
            const idx = stack.lastIndexOf(name);
            if (idx >= 0) stack.length = idx;
          } else if (!isVoid(name) && !/\/\s*>$/.test(tagText)) {
            extraClose.push(name);
          }
        }
        const len = utf8Len(tagText);
        const futureClose = closingCost() + extraClose.reduce((n, t) => n + t.length + 3, 0);
        if (used + len + futureClose > maxBytes) break;
        out += tagText;
        used += len;
        if (m && m[1] !== '/' && extraClose.length) stack.push(extraClose[0]);
        i = end + 1;
        continue;
      }
      let unit;
      if (ch === '&') {
        const semi = html.indexOf(';', i);
        unit = semi > i && semi - i < 12 ? html.slice(i, semi + 1) : '&';
      } else {
        const cp = html.codePointAt(i);
        unit = String.fromCodePoint(cp);
      }
      const len = utf8Len(unit);
      if (used + len + closingCost() > maxBytes) break;
      out += unit;
      used += len;
      i += unit.length;
    }
    for (let k = stack.length - 1; k >= 0; k--) out += '</' + stack[k] + '>';
    return out;
  }

  // Ensures JSON.stringify(payload) is <= MAX_REQUEST_BYTES by trimming
  // payload.article_html safely. Marks payload.article_truncated when trimmed.
  // Returns { payload, bytes, fits }.
  function fitPayloadToLimit(payload, limit = MAX_REQUEST_BYTES) {
    let bytes = jsonBytes(payload);
    if (bytes <= limit || !payload.article_html) {
      return { payload, bytes, fits: bytes <= limit };
    }
    const html = String(payload.article_html);
    let lo = 0;
    let hi = utf8Len(html);
    let best = '';
    while (lo <= hi) {
      const mid = (lo + hi) >> 1;
      const candidate = truncateHtmlSafe(html, mid);
      const trial = { ...payload, article_html: candidate, article_truncated: true };
      if (jsonBytes(trial) <= limit) {
        best = candidate;
        lo = mid + 1;
      } else {
        hi = mid - 1;
      }
    }
    const fitted = { ...payload, article_html: best, article_truncated: true };
    if (!best) delete fitted.article_html;
    bytes = jsonBytes(fitted);
    return { payload: fitted, bytes, fits: bytes <= limit, truncated: true };
  }

  root.SparkkeepPayload = { MAX_REQUEST_BYTES, utf8Len, jsonBytes, truncateHtmlSafe, fitPayloadToLimit };
})(typeof self !== 'undefined' ? self : globalThis);
