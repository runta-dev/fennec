// fennec.runta.com: the static site (ASSETS) plus release downloads from the
// fennec-releases R2 bucket (RELEASES), which scripts/sync-release-r2.sh fills.
//
//   /download/<product>/latest[/<kind>]       302 to the newest version's file
//   /download/<product>/v<version>/<file>     the file itself (ranges supported)
//
// Products and the files their latest.json names:
//   fennec        dmg (default), zip, checksums
//   computer-use  dmg (default), full, core, checksums
//   fen           linux-amd64, linux-arm64, darwin-amd64, darwin-arm64,
//                 checksums (no default; stable only, /install.sh reads it)
//
// /api/push/* sends Fennec for iPhone notifications through APNs (push.js,
// FEN-830).
// /api/telemetry takes Fennec's usage events (telemetry.js,
// docs/telemetry.md). /api/preparation-failure is the older diagnostic report
// that v0.5.36 to v0.5.38 send; later versions send preparation_failed to
// /api/telemetry instead.

import { sshTunnel } from './ssh-tunnel.js';
import { handleTelemetry } from './telemetry.js';
import { handlePush, limited } from './push.js';

// The push rate limiter's Durable Object class (FEN-849).
export { PushLimiter } from './push.js';

const PRODUCTS = {
  fennec: { '': 'dmg', dmg: 'dmg', zip: 'zip', checksums: 'checksums' },
  'computer-use': { '': 'dmg', dmg: 'dmg', full: 'full', core: 'core', checksums: 'checksums' },
  fen: {
    'linux-amd64': 'linux-amd64', 'linux-arm64': 'linux-arm64',
    'darwin-amd64': 'darwin-amd64', 'darwin-arm64': 'darwin-arm64',
    checksums: 'checksums',
  },
};
// Download rate limits (FEN-876). Each caller IP (an IPv6 caller by its /64)
// gets three budgets per 60 s window, counted by the PushLimiter Durable
// Object (FEN-849 found Workers' rate-limiting binding counts per machine).
// Over a budget the request gets 429 with retry-after and never reaches R2.
//
//   meta   latest.json, latest/nightly redirects, SHA256SUMS and other
//          checksum/provenance files. A Mac checks every 5 minutes with two
//          requests (latest.json, SHA256SUMS): 0.4 a minute. 300 a minute is
//          about 750 Macs behind one address (an office NAT).
//   file   versioned DMG, ZIP and fen archives. One install or update is 1 to
//          3 requests (a 302 plus the file, a retried range). 30 a minute lets
//          a shared address start 30 installs a minute; past that the updater
//          falls back to GitHub (fallback_urls below) and install.sh retries.
//   cloud  fennec-terminal-linux-*.gz. Every cloud computer leaves through the
//          same Runta egress address and fetches one when its Mac's version
//          changes, so a release makes a burst; over the limit preparation
//          falls back to uploading from the Mac (FEN-792), slower but whole.
//
// The free zone WAF rule (scripts/cloudflare-waf.sh) is a coarser ceiling in
// front of this one that stops floods before they cost a Worker request.
export const DOWNLOAD_LIMITS = { meta: 300, file: 30, cloud: 300 };
export const DOWNLOAD_PERIOD = 60;
const CLOUD_BINARY = /^fennec-terminal-linux-(amd64|arm64)\.gz$/;
const SMALL_FILE = /(^|-)SHA256SUMS$|\.sha256$|\.json$/;

// downloadBudget names the budget a /download/ request counts against.
export function downloadBudget(parts) {
  const name = parts.length === 3 ? parts[2] : '';
  if (!name || name === 'latest.json' || parts[1] === 'latest' || parts[1] === 'nightly') return 'meta';
  if (CLOUD_BINARY.test(name)) return 'cloud';
  return SMALL_FILE.test(name) ? 'meta' : 'file';
}

// clientKey is the caller's address; IPv6 callers count by their /64, which
// one machine can otherwise rotate through freely.
export function clientKey(ip) {
  if (!ip || !ip.includes(':')) return ip || 'unknown';
  const [head, tail = ''] = ip.toLowerCase().split('::');
  const left = head ? head.split(':') : [];
  const right = tail ? tail.split(':') : [];
  const groups = ip.includes('::') ? [...left, ...Array(Math.max(0, 8 - left.length - right.length)).fill('0'), ...right] : left;
  return groups.slice(0, 4).map(g => g.replace(/^0+(?=.)/, '')).join(':') + '::/64';
}

function tooManyDownloads(budget) {
  return new Response('Too many requests; retry later\n', {
    status: 429,
    headers: {
      'content-type': 'text/plain; charset=utf-8',
      'cache-control': 'no-store',
      'retry-after': String(DOWNLOAD_PERIOD),
      'x-fennec-limit': budget,
    },
  });
}

const VERSION = /^v[0-9]+\.[0-9]+\.[0-9]+(-nightly\.[0-9]{8}\.[0-9a-f]{12})?$/;
const FILE = /^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$/;

function notFound() {
  return new Response('Not found\n', { status: 404, headers: { 'content-type': 'text/plain; charset=utf-8', 'cache-control': 'no-store' } });
}

async function latest(env, url, product, kind, channel = 'latest') {
  const name = Object.hasOwn(PRODUCTS[product], kind ?? '') && PRODUCTS[product][kind ?? ''];
  if (!name) return notFound();
  const obj = await env.RELEASES.get(`${product}/${channel}.json`);
  if (!obj) return notFound();
  const info = await obj.json();
  // 0.1.0 of computer-use has no disk image: its default is the full archive.
  const file = info && info.files && (info.files[name] || (!kind && info.files.full));
  if (!file || !VERSION.test('v' + info.version) || !FILE.test(file)) return notFound();
  if (info.version.includes('-nightly.') !== (channel === 'nightly')) return notFound();
  const to = new URL(`/download/${product}/v${info.version}/${file}`, url);
  return new Response(null, { status: 302, headers: { location: to.toString(), 'cache-control': 'no-store' } });
}

async function updateFeed(env, request) {
  const obj = await env.RELEASES.get('fennec/latest.json');
  if (!obj) return notFound();
  const info = await obj.json();
  if (!info || !/^\d+\.\d+\.\d+$/.test(info.version)
    || info.files?.zip !== `Fennec-${info.version}-macos-arm64.zip`
    || info.files?.checksums !== 'SHA256SUMS') return notFound();
  const base = `https://runfennec.com/download/fennec/v${info.version}`;
  const github = `https://github.com/runta-dev/fennec/releases/download/v${info.version}`;
  const assets = {};
  // GitHub holds the same release files: a client limited (429) or failing
  // here retries them there (FEN-876).
  for (const name of [info.files.zip, info.files.checksums]) {
    assets[name] = { url: `${base}/${name}`, fallback_urls: [`${github}/${name}`] };
  }
  const body = JSON.stringify({
    version: info.version,
    url: `https://github.com/runta-dev/fennec/releases/tag/v${info.version}`,
    assets,
  });
  return new Response(request.method === 'HEAD' ? null : body, {
    headers: { 'content-type': 'application/json; charset=utf-8', 'cache-control': 'no-store' },
  });
}

async function file(env, request, key, name) {
  const head = request.method === 'HEAD';
  const obj = head
    ? await env.RELEASES.head(key)
    : await env.RELEASES.get(key, { range: request.headers, onlyIf: request.headers });
  if (!obj) return notFound();
  const headers = new Headers();
  obj.writeHttpMetadata(headers);
  headers.set('etag', obj.httpEtag);
  headers.set('accept-ranges', 'bytes');
  headers.set('cache-control', 'public, max-age=31536000, immutable');
  headers.set('content-disposition', `attachment; filename="${name}"`);
  headers.set('x-content-type-options', 'nosniff');
  if (head) {
    headers.set('content-length', String(obj.size));
    return new Response(null, { status: 200, headers });
  }
  if (!('body' in obj) || obj.body === undefined) {
    // An If-None-Match or If-Modified-Since precondition held: no body.
    return new Response(null, { status: 304, headers });
  }
  let status = 200;
  if (obj.range && request.headers.has('range')) {
    const offset = obj.range.offset ?? (obj.range.suffix !== undefined ? obj.size - obj.range.suffix : 0);
    const length = obj.range.length ?? obj.size - offset;
    headers.set('content-range', `bytes ${offset}-${offset + length - 1}/${obj.size}`);
    headers.set('content-length', String(length));
    status = 206;
  } else {
    headers.set('content-length', String(obj.size));
  }
  return new Response(obj.body, { status, headers });
}

const MAX_DIAGNOSTIC_BYTES = 4096;

function clipString(value, limit) {
  if (typeof value !== 'string') return undefined;
  const trimmed = value.trim();
  if (!trimmed) return undefined;
  return trimmed.length > limit ? trimmed.slice(0, limit) : trimmed;
}

export async function handlePreparationFailure(request, logFn = console.log) {
  if (request.method !== 'POST') {
    return new Response('Method not allowed\n', { status: 405, headers: { allow: 'POST', 'cache-control': 'no-store' } });
  }
  const raw = await request.text();
  if (raw.length > MAX_DIAGNOSTIC_BYTES) {
    return new Response('Payload too large\n', { status: 413, headers: { 'cache-control': 'no-store' } });
  }
  let parsed;
  try {
    parsed = JSON.parse(raw);
  } catch {
    return new Response('Invalid JSON\n', { status: 400, headers: { 'cache-control': 'no-store' } });
  }
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    return new Response('Invalid payload\n', { status: 400, headers: { 'cache-control': 'no-store' } });
  }
  const step = clipString(parsed.step, 64);
  if (!step) {
    return new Response('Missing step\n', { status: 400, headers: { 'cache-control': 'no-store' } });
  }
  const entry = {
    event: 'preparation_failure',
    step,
    runtime_id: clipString(parsed.runtime_id, 64),
    exit_code: Number.isInteger(parsed.exit_code) ? parsed.exit_code : undefined,
    reason: clipString(parsed.reason, 256),
    stderr: clipString(parsed.stderr, 540),
    os: clipString(parsed.os, 32),
    arch: clipString(parsed.arch, 32),
    env: clipString(parsed.env, 32),
    timestamp: clipString(parsed.timestamp, 40),
    cf_ray: clipString(request.headers.get('cf-ray') || '', 64),
  };
  logFn(JSON.stringify(entry));
  return new Response(null, { status: 204, headers: { 'cache-control': 'no-store' } });
}

export default {
  async fetch(request, env) {
    const url = new URL(request.url);
    if (url.pathname === '/api/telemetry') {
      return handleTelemetry(request, env);
    }
    if (url.pathname.startsWith('/api/push/')) {
      return handlePush(request, env);
    }
    if (url.pathname === '/api/preparation-failure') {
      return handlePreparationFailure(request);
    }
    if (url.pathname.startsWith('/connect/ssh')) {
      const { connect } = await import('cloudflare:sockets');
      return sshTunnel(request, connect);
    }
    if (!url.pathname.startsWith('/download/')) return env.ASSETS.fetch(request);
    if (request.method !== 'GET' && request.method !== 'HEAD') {
      return new Response('Method not allowed\n', { status: 405, headers: { allow: 'GET, HEAD' } });
    }
    const parts = url.pathname.slice('/download/'.length).split('/').filter(Boolean);
    const product = parts[0];
    if (!Object.hasOwn(PRODUCTS, product)) return notFound();
    const budget = downloadBudget(parts);
    const caller = clientKey(request.headers.get('cf-connecting-ip'));
    if (await limited(env.PUSH_LIMITER, `download:${budget}:${caller}`, DOWNLOAD_LIMITS[budget], DOWNLOAD_PERIOD)) {
      return tooManyDownloads(budget);
    }
    if (product === 'fennec' && parts[1] === 'latest.json' && parts.length === 2) return updateFeed(env, request);
    if (parts[1] === 'latest' && parts.length <= 3) return latest(env, url, product, parts[2]);
    if (product === 'fennec' && parts[1] === 'nightly' && parts.length <= 3) return latest(env, url, product, parts[2], 'nightly');
    if (parts.length === 3 && VERSION.test(parts[1]) && FILE.test(parts[2])) {
      return file(env, request, parts.join('/'), parts[2]);
    }
    return notFound();
  },
};
