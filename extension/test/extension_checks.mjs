// Node + jsdom checks for the SparkKeep extension (run: node extension/test/extension_checks.mjs)
import fs from 'node:fs';
import path from 'node:path';
import { createRequire } from 'node:module';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const extDir = path.resolve(here, '..');
const require = createRequire(path.join(extDir, '..', 'frontend', 'package.json'));
const { JSDOM } = require('jsdom');

let failures = 0;
function check(name, cond, detail = '') {
  if (cond) console.log('PASS', name);
  else { failures++; console.log('FAIL', name, detail); }
}

function loadExtractor(html, url) {
  const dom = new JSDOM(html, { url, runScripts: 'outside-only' });
  const win = dom.window;
  // jsdom lacks innerText; approximate with textContent.
  Object.defineProperty(win.HTMLElement.prototype, 'innerText', {
    get() { return this.textContent; },
    configurable: true,
  });
  win.eval(fs.readFileSync(path.join(extDir, 'extractor.js'), 'utf8'));
  return win;
}

// 1. Latin word scoring: English article inside <article> must pass the >80 word threshold.
{
  const words = Array.from({ length: 120 }, (_, i) => 'word' + (i % 7)).join(' ');
  const html = '<html><body><div id="x"><p>short</p></div><article><p>' + words + '</p></article></body></html>';
  const win = loadExtractor(html, 'https://blog.example.com/post');
  const res = win.__sparkkeepExtractArticle();
  check('latin word score picks article', res.html.includes('word6') && res.charCount > 100, JSON.stringify({ charCount: res.charCount, adapter: res.adapter }));
  const src = fs.readFileSync(path.join(extDir, 'extractor.js'), 'utf8');
  check('latin split uses whitespace regex', !/\.split\(\/s\+\/\)/.test(src));
}

// 5. X thread: include contiguous same-author tweets above and below, chronological order.
{
  const tweet = (id, author, text) => '<article data-testid="tweet"><div data-testid="User-Name"><a href="/' + author + '"><span>' + author + '</span></a></div>' +
    '<a href="/' + author + '/status/' + id + '"><time>t</time></a><div data-testid="tweetText">' + text + '</div></article>';
  const html = '<html><body>' +
    tweet(1, 'alice', 'THREAD-ONE') +
    tweet(2, 'alice', 'THREAD-TWO-MAIN') +
    tweet(3, 'bob', 'BOB-REPLY') +
    tweet(4, 'alice', 'ALICE-AFTER-BOB') +
    '</body></html>';
  const win = loadExtractor(html, 'https://x.com/alice/status/2');
  const res = win.__sparkkeepExtractArticle();
  const i1 = res.html.indexOf('THREAD-ONE');
  const i2 = res.html.indexOf('THREAD-TWO-MAIN');
  check('x thread includes earlier same-author tweet', i1 >= 0, res.html);
  check('x thread chronological order', i1 >= 0 && i2 > i1, res.html);
  check('x thread stops at other author below', !res.html.includes('ALICE-AFTER-BOB') && !res.html.includes('BOB-REPLY'), res.html);
}

// 3. Serialized JSON payload bound.
{
  const ctx = { self: {} };
  const vm = await import('node:vm');
  vm.createContext(ctx);
  vm.runInContext(fs.readFileSync(path.join(extDir, 'payload.js'), 'utf8'), ctx);
  const P = ctx.self.SparkkeepPayload;
  const para = '<p>"quoted" &amp; 中文内容 with "many" quotes "here" ' + 'x'.repeat(40) + '</p>';
  const html = '<article>' + para.repeat(20000) + '</article>';
  const payload = { url: 'https://example.com/a', title: 'T', caption: '', tags: [], duplicate_mode: 'auto', article_html: html };
  const before = P.jsonBytes(payload);
  const fit = P.fitPayloadToLimit(payload);
  check('payload over limit before fit', before > P.MAX_REQUEST_BYTES, String(before));
  check('payload fits after fit', fit.bytes <= P.MAX_REQUEST_BYTES, String(fit.bytes));
  check('payload marked truncated', fit.payload.article_truncated === true);
  const h = fit.payload.article_html;
  check('trimmed html keeps valid utf8 and tags', !/[\uD800-\uDBFF]$/.test(h) && h.lastIndexOf('<') <= h.lastIndexOf('>') && h.endsWith('</article>'), h.slice(-60));
  const small = { url: 'u', article_html: '<p>ok</p>' };
  const fitSmall = P.fitPayloadToLimit(small);
  check('small payload untouched', fitSmall.payload.article_html === '<p>ok</p>' && !fitSmall.payload.article_truncated);
}

console.log(failures ? failures + ' failure(s)' : 'ALL PASS');
process.exit(failures ? 1 : 0);
