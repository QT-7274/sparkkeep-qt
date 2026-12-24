// SparkKeep Makers gate + reverse proxy (GitHub version, no secrets in code).
// - Cookie password gate (no HTTP Basic Auth, so Authorization stays free for SparkKeep itself).
// - Only requests carrying a valid gate cookie are proxied to the origin.
// - The origin gate key is injected here; any client-supplied copy is dropped.
//
// All deployment-specific values come from EdgeOne Makers project environment variables:
//   SPARKKEEP_ORIGIN_URL        required, e.g. http://<origin-host>/_sparkkeep
//   SPARKKEEP_ORIGIN_PROXY_KEY  required, the key checked by the origin Nginx
//   SPARKKEEP_GATE_PASSWORD     required, the access password shown on the login page
//   SPARKKEEP_COOKIE_SECRET     optional, cookie signing secret; if omitted it is derived
//                               from SPARKKEEP_GATE_PASSWORD with HMAC-SHA256
// If any required variable is missing or invalid, every request fails closed with HTTP 503.

const PROXY_GATE_HEADER = 'X-SparkKeep-Proxy-Key';
const COOKIE_NAME = 'sk_gate';
const COOKIE_MAX_AGE = 60 * 60 * 24 * 30;
const LOGIN_PATH = '/__sparkkeep_gate/login';
const LOGOUT_PATH = '/__sparkkeep_gate/logout';

// ---- configuration from environment variables ----

function readEnvVar(env, name) {
  const sources = [];
  if (env && typeof env === 'object') sources.push(env);
  try { if (typeof process !== 'undefined' && process && process.env) sources.push(process.env); } catch (e) {}
  try {
    if (typeof globalThis !== 'undefined') {
      if (globalThis.env && typeof globalThis.env === 'object') sources.push(globalThis.env);
      sources.push(globalThis);
    }
  } catch (e) {}
  for (const src of sources) {
    try {
      const v = src[name];
      if (typeof v === 'string' && v.trim().length > 0) return v.trim();
    } catch (e) {}
  }
  return null;
}

function parseOriginUrl(raw) {
  let u;
  try { u = new URL(raw); } catch (e) { return null; }
  if (u.protocol !== 'http:' && u.protocol !== 'https:') return null;
  if (u.username || u.password) return null;
  const prefix = u.pathname.replace(/\/+$/, '');
  return { origin: u.origin, host: u.host, prefix };
}

// Returns the resolved config, or null when a required variable is missing/invalid.
async function loadConfig(env) {
  const originRaw = readEnvVar(env, 'SPARKKEEP_ORIGIN_URL');
  const proxyKey = readEnvVar(env, 'SPARKKEEP_ORIGIN_PROXY_KEY');
  const password = readEnvVar(env, 'SPARKKEEP_GATE_PASSWORD');
  if (!originRaw || !proxyKey || !password) return null;
  const parsed = parseOriginUrl(originRaw);
  if (!parsed) return null;
  let cookieSecret = readEnvVar(env, 'SPARKKEEP_COOKIE_SECRET');
  if (!cookieSecret) {
    cookieSecret = await hmacHex(password, 'sparkkeep-gate-cookie-secret-derived-v1');
  }
  return {
    origin: parsed.origin,
    originHost: parsed.host,
    originPrefix: parsed.prefix,
    proxyKey,
    password,
    cookieSecret,
  };
}

function notConfigured() {
  return new Response(JSON.stringify({ ok: false, error: 'gate_not_configured' }), {
    status: 503,
    headers: { 'content-type': 'application/json; charset=utf-8', 'cache-control': 'no-store', 'x-robots-tag': 'noindex, nofollow' },
  });
}

const enc = new TextEncoder();

function hexToBytes(hex) {
  const out = new Uint8Array(hex.length / 2);
  for (let i = 0; i < out.length; i++) out[i] = parseInt(hex.substr(i * 2, 2), 16);
  return out;
}
function bytesToHex(buf) {
  return Array.from(new Uint8Array(buf)).map((b) => b.toString(16).padStart(2, '0')).join('');
}
function timingSafeEqualStr(a, b) {
  if (typeof a !== 'string' || typeof b !== 'string') return false;
  let diff = a.length ^ b.length;
  const n = Math.max(a.length, b.length);
  for (let i = 0; i < n; i++) diff |= (a.charCodeAt(i) || 0) ^ (b.charCodeAt(i) || 0);
  return diff === 0;
}
async function sha256Hex(s) {
  return bytesToHex(await crypto.subtle.digest('SHA-256', enc.encode(s)));
}
async function pbkdf2Hex(password, saltHex, iterations) {
  const km = await crypto.subtle.importKey('raw', enc.encode(password), 'PBKDF2', false, ['deriveBits']);
  const bits = await crypto.subtle.deriveBits(
    { name: 'PBKDF2', hash: 'SHA-256', salt: hexToBytes(saltHex), iterations },
    km,
    256
  );
  return bytesToHex(bits);
}
async function hmacHex(secret, msg) {
  const k = await crypto.subtle.importKey('raw', enc.encode(secret), { name: 'HMAC', hash: 'SHA-256' }, false, ['sign']);
  return bytesToHex(await crypto.subtle.sign('HMAC', k, enc.encode(msg)));
}

// Identifier of the currently active password; changing the password invalidates old cookies.
async function activePasswordId(cfg) {
  return await sha256Hex('gate-password-v1:' + cfg.password);
}

async function checkPassword(input, cfg) {
  if (typeof input !== 'string' || input.length === 0 || input.length > 512) return false;
  const a = await sha256Hex('cmp:' + input);
  const b = await sha256Hex('cmp:' + cfg.password);
  return timingSafeEqualStr(a, b);
}

async function expectedCookie(cfg) {
  const id = await activePasswordId(cfg);
  return hmacHex(cfg.cookieSecret, 'sparkkeep-gate-cookie-v1|' + id);
}

function getCookie(request, name) {
  const raw = request.headers.get('cookie') || '';
  for (const part of raw.split(';')) {
    const i = part.indexOf('=');
    if (i < 0) continue;
    if (part.slice(0, i).trim() === name) return part.slice(i + 1).trim();
  }
  return null;
}

async function isAuthorized(request, cfg) {
  const c = getCookie(request, COOKIE_NAME);
  if (!c) return false;
  return timingSafeEqualStr(c, await expectedCookie(cfg));
}

function cookieHeader(value, maxAge) {
  return COOKIE_NAME + '=' + value + '; Path=/; Max-Age=' + maxAge + '; HttpOnly; Secure; SameSite=Lax';
}

function escapeHtml(s) {
  return String(s).replace(/[&<>"']/g, (ch) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[ch]));
}

function safeNext(n) {
  if (typeof n !== 'string' || !n.startsWith('/') || n.startsWith('//') || n.startsWith('/__sparkkeep_gate')) return '/';
  return n;
}

function loginPage(opts) {
  const status = opts.status || 200;
  const next = escapeHtml(safeNext(opts.next));
  const msg = opts.error ? '<p class="err">' + escapeHtml(opts.error) + '</p>' : '';
  const html = '<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">' +
    '<meta name="viewport" content="width=device-width,initial-scale=1"><meta name="robots" content="noindex,nofollow">' +
    '<title>SparkKeep 访问验证</title><style>' +
    'body{font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif;background:#0f1115;color:#e6e6e6;display:flex;align-items:center;justify-content:center;min-height:100vh;margin:0}' +
    'form{background:#181b22;padding:28px 26px;border-radius:12px;width:min(340px,90vw);box-shadow:0 8px 30px rgba(0,0,0,.4)}' +
    'h1{font-size:18px;margin:0 0 16px}input{width:100%;box-sizing:border-box;padding:10px;border-radius:8px;border:1px solid #333;background:#0f1115;color:#fff;font-size:16px}' +
    'button{margin-top:14px;width:100%;padding:10px;border:0;border-radius:8px;background:#4f7cff;color:#fff;font-size:15px;cursor:pointer}.err{color:#ff6b6b;font-size:14px}' +
    '</style></head><body><form method="post" action="' + LOGIN_PATH + '">' +
    '<h1>SparkKeep 访问验证</h1>' + msg +
    '<input type="hidden" name="next" value="' + next + '">' +
    '<input type="password" name="password" placeholder="访问密码" autocomplete="current-password" autofocus required>' +
    '<button type="submit">进入</button></form></body></html>';
  return new Response(html, {
    status,
    headers: { 'content-type': 'text/html; charset=utf-8', 'cache-control': 'no-store', 'x-robots-tag': 'noindex, nofollow' },
  });
}

function denyApi(status) {
  return new Response(JSON.stringify({ ok: false, error: 'gate_password_required' }), {
    status,
    headers: { 'content-type': 'application/json; charset=utf-8', 'cache-control': 'no-store' },
  });
}

function wantsHtml(request) {
  if (request.method !== 'GET' && request.method !== 'HEAD') return false;
  const accept = request.headers.get('accept') || '';
  return accept.includes('text/html');
}

async function handleLogin(request, cfg) {
  if (request.method !== 'POST') return loginPage({ next: '/' });
  let password = '';
  let next = '/';
  try {
    const ct = request.headers.get('content-type') || '';
    if (ct.includes('application/json')) {
      const j = await request.json();
      password = typeof j.password === 'string' ? j.password : '';
      next = typeof j.next === 'string' ? j.next : '/';
    } else {
      const form = await request.formData();
      password = String(form.get('password') || '');
      next = String(form.get('next') || '/');
    }
  } catch (e) {}
  const ok = await checkPassword(password, cfg);
  if (!ok) {
    // Small delay to slow down guessing.
    await new Promise((r) => setTimeout(r, 800));
    return loginPage({ status: 401, next, error: '密码错误，请重试' });
  }
  return new Response(null, {
    status: 303,
    headers: {
      location: safeNext(next),
      'set-cookie': cookieHeader(await expectedCookie(cfg), COOKIE_MAX_AGE),
      'cache-control': 'no-store',
    },
  });
}

function handleLogout() {
  return new Response(null, {
    status: 303,
    headers: { location: '/', 'set-cookie': cookieHeader('', 0), 'cache-control': 'no-store' },
  });
}

const HOP_BY_HOP = new Set([
  'connection', 'keep-alive', 'proxy-authenticate', 'proxy-authorization', 'te', 'trailers',
  'transfer-encoding', 'upgrade', 'host', 'content-length',
]);

function filterRequestHeaders(headers, cfg) {
  const out = new Headers();
  for (const [k, v] of headers.entries()) {
    const lk = k.toLowerCase();
    if (HOP_BY_HOP.has(lk)) continue;
    if (lk === 'accept-encoding') continue;
    if (lk === PROXY_GATE_HEADER.toLowerCase()) continue;
    out.set(k, v);
  }
  // Do not forward the gate login cookie to the origin.
  const cookie = headers.get('cookie');
  if (cookie) {
    const kept = cookie.split(';').map((s) => s.trim()).filter((s) => s && !s.startsWith(COOKIE_NAME + '='));
    if (kept.length) out.set('cookie', kept.join('; '));
    else out.delete('cookie');
  }
  out.set('Host', cfg.originHost);
  out.set('X-Forwarded-Proto', 'https');
  out.set(PROXY_GATE_HEADER, cfg.proxyKey);
  return out;
}

function rewriteLocation(value, cfg) {
  if (!value) return value;
  // Strip an absolute origin URL (http or https form of the configured origin host).
  for (const pre of [cfg.origin, 'http://' + cfg.originHost, 'https://' + cfg.originHost]) {
    if (value === pre) { value = '/'; break; }
    if (value.startsWith(pre + '/')) { value = value.slice(pre.length); break; }
  }
  const pfx = cfg.originPrefix;
  if (pfx) {
    if (value === pfx) return '/';
    if (value.startsWith(pfx + '/')) return value.slice(pfx.length);
    if (value.startsWith(pfx + '?')) return '/' + value.slice(pfx.length);
  }
  return value;
}

function filterResponseHeaders(headers, cfg) {
  const out = new Headers();
  for (const [k, v] of headers.entries()) {
    const lk = k.toLowerCase();
    if (HOP_BY_HOP.has(lk)) continue;
    if (lk === 'content-encoding') continue;
    if (lk === PROXY_GATE_HEADER.toLowerCase() || lk === 'x-proxy-origin' || lk === 'x-proxy-target') continue;
    if (lk === 'location') {
      out.append(k, rewriteLocation(v, cfg));
      continue;
    }
    out.append(k, v);
  }
  return out;
}

async function proxyToOrigin(request, pathname, cfg) {
  const incoming = new URL(request.url);
  const qs = new URLSearchParams(incoming.search);
  qs.delete('eo_token');
  qs.delete('eo_time');
  const search = qs.toString();
  const sub = pathname === '/' ? '/' : pathname;
  const targetUrl = cfg.origin + cfg.originPrefix + sub + (search ? '?' + search : '');
  const method = request.method.toUpperCase();
  const init = {
    method,
    headers: filterRequestHeaders(request.headers, cfg),
    redirect: 'manual',
    eo: { timeoutSetting: { connectTimeout: 10000, readTimeout: 120000, writeTimeout: 300000 } },
  };
  if (!['GET', 'HEAD'].includes(method)) {
    // Buffer the body (edge request bodies are limited to 1 MB) to avoid stream duplex issues.
    const buf = await request.arrayBuffer();
    if (buf.byteLength > 0) init.body = buf;
  }
  try {
    const upstream = await fetch(targetUrl, init);
    return new Response(method === 'HEAD' ? null : upstream.body, {
      status: upstream.status,
      statusText: upstream.statusText,
      headers: filterResponseHeaders(upstream.headers, cfg),
    });
  } catch (e) {
    return new Response(JSON.stringify({ ok: false, error: 'origin_unreachable' }), {
      status: 502,
      headers: { 'content-type': 'application/json; charset=utf-8', 'cache-control': 'no-store' },
    });
  }
}

// Agent bypass: only /api/v1/... and /mcp (or /mcp/...) with "Authorization: Bearer lgk_...".
function isAgentBearerPath(path) {
  return path.startsWith('/api/v1/') || path === '/mcp' || path.startsWith('/mcp/');
}

function hasAgentBearer(request) {
  const auth = request.headers.get('authorization') || '';
  return auth.startsWith('Bearer lgk_');
}

export async function handleGated(request, env) {
  const cfg = await loadConfig(env);
  if (!cfg) return notConfigured();
  const url = new URL(request.url);
  const path = url.pathname;
  if (path === LOGIN_PATH) return handleLogin(request, cfg);
  if (path === LOGOUT_PATH) return handleLogout();
  if (!(await isAuthorized(request, cfg))) {
    // Agent API / MCP calls carrying an agent Bearer token skip the password gate;
    // the SparKeeps backend validates the token itself. Everything else stays gated.
    if (!(isAgentBearerPath(path) && hasAgentBearer(request))) {
      if (wantsHtml(request)) return loginPage({ status: 401, next: path + (url.search || '') });
      return denyApi(401);
    }
  }
  return proxyToOrigin(request, path, cfg);
}
