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

// 6. Cover image extraction: WeChat, Zhihu, X, Generic, relative URL, filtering.
{
  // WeChat: og:image first
  const wxOg = loadExtractor(
    '<html><head><meta property="og:image" content="https://mmbiz.qpic.cn/og.jpg"></head><body><div id="js_content"><p>hello</p><img data-src="https://mmbiz.qpic.cn/body.jpg" width="800" height="450"></div></body></html>',
    'https://mp.weixin.qq.com/s?__biz=123'
  ).__sparkkeepExtractArticle();
  check('wechat prefers og:image', wxOg.coverImage === 'https://mmbiz.qpic.cn/og.jpg', wxOg.coverImage);

  // WeChat: fallback to #js_content data-src
  const wxBody = loadExtractor(
    '<html><body><div id="js_content"><p>hello</p><img data-src="https://mmbiz.qpic.cn/small.png" width="40" height="40"><img data-src="https://mmbiz.qpic.cn/body.jpg" width="800" height="450"></div></body></html>',
    'https://mp.weixin.qq.com/s?__biz=123'
  ).__sparkkeepExtractArticle();
  check('wechat falls back to #js_content large data-src', wxBody.coverImage === 'https://mmbiz.qpic.cn/body.jpg', wxBody.coverImage);

  // Zhihu: og:image, else .TitleImage, else body data-actualsrc
  const zhTitle = loadExtractor(
    '<html><body><img class="TitleImage" data-original="https://picx.zhimg.com/title.jpg" width="900" height="500"><div class="Post-RichText"><p>text</p></div></body></html>',
    'https://zhuanlan.zhihu.com/p/12345'
  ).__sparkkeepExtractArticle();
  check('zhihu picks TitleImage when no og:image', zhTitle.coverImage === 'https://picx.zhimg.com/title.jpg', zhTitle.coverImage);

  const zhBody = loadExtractor(
    '<html><body><div class="Post-RichText"><p>text</p><img data-actualsrc="https://picx.zhimg.com/body.jpg" width="600" height="400"></div></body></html>',
    'https://zhuanlan.zhihu.com/p/12345'
  ).__sparkkeepExtractArticle();
  check('zhihu falls back to body data-actualsrc', zhBody.coverImage === 'https://picx.zhimg.com/body.jpg', zhBody.coverImage);

  // X: text-only tweet returns empty even if og:image is avatar
  const xTextOnly = loadExtractor(
    '<html><head><meta property="og:image" content="https://pbs.twimg.com/profile_images/1/avatar.jpg"></head><body><article data-testid="tweet"><div data-testid="User-Name"><a href="/alice"><span>alice</span></a></div><a href="/alice/status/10"><time>t</time></a><div data-testid="tweetText">Pure text tweet</div><img src="https://pbs.twimg.com/profile_images/1/avatar.jpg"></article></body></html>',
    'https://x.com/alice/status/10'
  ).__sparkkeepExtractArticle();
  check('x text-only tweet has no cover', xTextOnly.coverImage === '', xTextOnly.coverImage);

  // X: tweet with media returns media URL
  const xMedia = loadExtractor(
    '<html><body><article data-testid="tweet"><div data-testid="User-Name"><a href="/alice"><span>alice</span></a></div><a href="/alice/status/11"><time>t</time></a><div data-testid="tweetText">Photo tweet</div><img src="https://pbs.twimg.com/media/AbCdEf.jpg" width="1200" height="675"></article></body></html>',
    'https://x.com/alice/status/11'
  ).__sparkkeepExtractArticle();
  check('x media tweet extracts media url', xMedia.coverImage === 'https://pbs.twimg.com/media/AbCdEf.jpg', xMedia.coverImage);

  // Generic: relative og:image resolved against location.href
  const genRel = loadExtractor(
    '<html><head><meta property="og:image" content="/img/hero.webp"></head><body><article><p>hello</p></article></body></html>',
    'https://example.com/blog/post-1'
  ).__sparkkeepExtractArticle();
  check('generic resolves relative og:image', genRel.coverImage === 'https://example.com/img/hero.webp', genRel.coverImage);

  // Generic: filters out data:, small images, and avatars/logos in body fallback
  const genFilter = loadExtractor(
    '<html><body><article><p>hello</p>' +
    '<img src="data:image/png;base64,iVBORw0KGgo=">' +
    '<img src="https://example.com/icon.png" width="64" height="64">' +
    '<img class="author-avatar" src="https://example.com/pic1.jpg" width="400" height="400">' +
    '<img src="/uploads/real-hero.jpg" width="800" height="420">' +
    '</article></body></html>',
    'https://example.com/blog/post-2'
  ).__sparkkeepExtractArticle();
  // Generic: keyword-looking host names must not disqualify a body image
  const genHost = loadExtractor(
    '<html><body><article><p>hello</p>' +
    '<img src="https://pixel.icon-cdn.example/uploads/photo.jpg" width="900" height="500">' +
    '</article></body></html>',
    'https://example.com/blog/post-3'
  ).__sparkkeepExtractArticle();
  check('generic keeps image on host containing pixel/icon', genHost.coverImage === 'https://pixel.icon-cdn.example/uploads/photo.jpg', genHost.coverImage);

  // ...but keyword in the path is still filtered.
  const genPath = loadExtractor(
    '<html><body><article><p>hello</p>' +
    '<img src="https://cdn.example.com/assets/site-logo.png" width="400" height="300">' +
    '<img src="https://cdn.example.com/uploads/hero2.jpg" width="900" height="500">' +
    '</article></body></html>',
    'https://example.com/blog/post-4'
  ).__sparkkeepExtractArticle();
  check('generic still filters keyword in path', genPath.coverImage === 'https://cdn.example.com/uploads/hero2.jpg', genPath.coverImage);

  check('generic filters data/small/avatar and picks real hero', genFilter.coverImage === 'https://example.com/uploads/real-hero.jpg', genFilter.coverImage);
}

console.log(failures ? failures + ' failure(s)' : 'ALL PASS');
process.exit(failures ? 1 : 0);
