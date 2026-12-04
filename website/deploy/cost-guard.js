// Daily cost guard for runfennec.com downloads (FEN-876).
//
// R2 egress is free; what abuse costs is requests. Prices (Workers Paid and
// R2 Paid, checked against developers.cloudflare.com on 2026-12-04), USD per
// million, ignoring the monthly free allowances so the estimate errs high:
//
//   Worker invocation            0.30   every request the Worker sees
//   R2 Class B (Get/HeadObject)  0.36   every file, pointer or feed read
//   Durable Object request       0.15   every per-IP limiter check
//   Workers KV read              0.50   the override switch, once a minute
//   meter flush                  1.15   one DO request + one SQLite row write
//
// Each isolate counts these in memory and adds them to one UsageMeter Durable
// Object every FLUSH_EVERY requests or FLUSH_MS, never per request. The
// meter keeps the UTC day's totals and answers with the day's estimated
// spend; the isolate keeps that answer and picks a mode for /download/:
//
//   normal   below GUARD_GITHUB_USD: per-IP limits, files from R2
//   github   from GUARD_GITHUB_USD: every download is a 302 to the same file
//            on GitHub; no limiter, no R2 read (latest/nightly pointers are
//            read from R2 at most once per isolate every 5 minutes)
//   closed   from GUARD_CLOSED_USD: the first thing the Worker does is a
//            302 to GitHub built from the path alone; nothing else runs
//
// A Worker cannot stop its own invocation fee, so past the github threshold
// each request still costs about $0.30 per million: from $800, reaching
// $1000 takes another ~660 million requests the same day. The optional free
// zone WAF rule (scripts/cloudflare-waf.sh) would block floods before they
// are billed at all.
//
// The KV key "override" in DOWNLOAD_GUARD forces a mode:
//   {"mode":"github"|"closed"|"normal", "ips":["…"]?, "until":"<ISO time>"?}
// With ips it applies to those callers only (a production test); without
// until it lasts until removed. wrangler kv key put/delete sets it.

export const PRICES = { worker: 0.30, r2: 0.36, limiter: 0.15, kv: 0.50, flush: 1.15 };
export const DEFAULT_GITHUB_USD = 800;
export const DEFAULT_CLOSED_USD = 900;
export const FLUSH_EVERY = 500;
export const FLUSH_MS = 10_000;
const OVERRIDE_MS = 60_000;
const POINTER_MS = 5 * 60_000;
const MODES = new Set(['normal', 'github', 'closed']);
const REPO = 'https://github.com/runta-dev/fennec';
const FEED = 'https://api.github.com/repos/runta-dev/fennec/releases/latest';

const zero = () => ({ worker: 0, r2: 0, limiter: 0, kv: 0 });

export function costOf(counts, flushes = 0) {
  let usd = flushes * PRICES.flush;
  for (const kind of Object.keys(zero())) usd += (counts[kind] || 0) * PRICES[kind];
  return usd / 1e6;
}

export function thresholds(env) {
  const github = Number(env?.GUARD_GITHUB_USD) || DEFAULT_GITHUB_USD;
  const closed = Number(env?.GUARD_CLOSED_USD) || DEFAULT_CLOSED_USD;
  return { github, closed };
}

export function modeFor(cost, limits) {
  if (cost >= limits.closed) return 'closed';
  if (cost >= limits.github) return 'github';
  return 'normal';
}

const utcDay = now => new Date(now).toISOString().slice(0, 10);

// One isolate's view: what it counted since its last flush, and the mode the
// meter last implied.
let state;
export function resetGuard() {
  state = { counts: zero(), pending: 0, lastFlush: 0, flushing: false, day: '', mode: 'normal', override: null, overrideRead: 0, pointers: new Map() };
}
resetGuard();

export function count(kind, n = 1) {
  state.counts[kind] += n;
  state.pending += n;
}

function parseOverride(raw) {
  if (!raw) return null;
  try {
    const o = JSON.parse(raw);
    if (!MODES.has(o.mode)) return null;
    return { mode: o.mode, ips: Array.isArray(o.ips) ? o.ips.map(String) : null, until: o.until ? Date.parse(o.until) : null };
  } catch {
    return null;
  }
}

// guardMode is the mode for a caller now, from memory only.
export function guardMode(ip, now = Date.now()) {
  const o = state.override;
  if (o && (!o.until || o.until > now) && (!o.ips || o.ips.includes(ip))) return o.mode;
  return state.day === utcDay(now) ? state.mode : 'normal';
}

// maybeFlush sends this isolate's counts to the meter when FLUSH_EVERY have
// built up, FLUSH_MS have passed, or the isolate has never asked (so a new
// isolate learns the mode at once). It never delays the request.
export function maybeFlush(env, ctx, now = Date.now()) {
  if (state.flushing) return;
  if (state.lastFlush && state.pending < FLUSH_EVERY && now - state.lastFlush < FLUSH_MS) return;
  state.flushing = true;
  state.lastFlush = now;
  const counts = state.counts;
  state.counts = zero();
  state.pending = 0;
  const done = flush(env, counts, now).finally(() => { state.flushing = false; });
  if (ctx && typeof ctx.waitUntil === 'function') ctx.waitUntil(done);
  return done;
}

async function flush(env, counts, now) {
  if (env.DOWNLOAD_GUARD && now - state.overrideRead >= OVERRIDE_MS) {
    state.overrideRead = now;
    count('kv');
    try {
      state.override = parseOverride(await env.DOWNLOAD_GUARD.get('override', { cacheTtl: 60 }));
    } catch {
      // Keep the last override.
    }
  }
  if (!env.USAGE_METER) return;
  try {
    const stub = env.USAGE_METER.get(env.USAGE_METER.idFromName('daily'));
    const res = await stub.fetch('https://usage-meter/', {
      method: 'POST',
      body: JSON.stringify({ day: utcDay(now), counts, limits: thresholds(env) }),
    });
    const { day, mode } = await res.json();
    if (MODES.has(mode)) {
      state.day = day;
      state.mode = mode;
    }
  } catch {
    // The meter is unreachable: keep the counts for the next flush and the
    // last mode (fail open in normal, stay protective once switched).
    for (const kind of Object.keys(counts)) count(kind, counts[kind]);
  }
}

// UsageMeter holds the UTC day's totals in one row. A flush from a day that
// is already over is dropped.
export class UsageMeter {
  constructor(state) {
    this.storage = state.storage;
    this.today = undefined;
  }

  async fetch(request) {
    const { day, counts, limits } = await request.json();
    if (this.today === undefined) this.today = (await this.storage.get('today')) ?? null;
    if (!this.today || this.today.day < day) {
      this.today = { day, counts: zero(), flushes: 0, mode: 'normal' };
    }
    if (day === this.today.day) {
      for (const kind of Object.keys(zero())) {
        const n = Math.floor(Number(counts?.[kind]) || 0);
        if (n > 0) this.today.counts[kind] += n;
      }
    }
    this.today.flushes++;
    const cost = costOf(this.today.counts, this.today.flushes);
    const mode = modeFor(cost, limits || thresholds());
    if (mode !== this.today.mode) {
      // Workers Logs keeps this (observability is on).
      console.log(JSON.stringify({ event: 'download_guard', day: this.today.day, from: this.today.mode, to: mode, cost_usd: Number(cost.toFixed(2)), counts: this.today.counts }));
      this.today.mode = mode;
    }
    await this.storage.put('today', this.today);
    return Response.json({ day: this.today.day, cost, mode });
  }
}

// DownloadLimiter counts one caller's requests in a fixed window, in memory
// only: no storage writes, so a check costs one DO request. If the object is
// evicted its count restarts, which only matters to a caller already over.
export class DownloadLimiter {
  constructor() {
    this.window = null;
  }

  async fetch(request) {
    const { limit, period } = await request.json();
    const now = Date.now();
    if (!this.window || now - this.window.start >= period * 1000) this.window = { start: now, count: 0 };
    this.window.count++;
    return Response.json({ success: this.window.count <= limit });
  }
}

// githubFile is the GitHub copy of a versioned release file: every file the
// R2 sync publishes comes from the GitHub release of the same tag.
export function githubFile(product, version, name) {
  const tag = product === 'computer-use' ? `fennec-cua-${version}` : version;
  return `${REPO}/releases/download/${tag}/${name}`;
}

// closedTarget sends a /download/ path to GitHub from the path alone.
export function closedTarget(parts, versionPattern, filePattern) {
  const [product, second, name] = parts;
  if (parts.length === 3 && versionPattern.test(second) && filePattern.test(name)) return githubFile(product, second, name);
  if (product === 'fennec' && second === 'latest.json' && parts.length === 2) return FEED;
  if (product === 'fennec' && second === 'latest') return `${REPO}/releases/latest`;
  return `${REPO}/releases`;
}

export const githubFeed = FEED;

// cachedPointer reads a latest/nightly pointer at most once per isolate every
// POINTER_MS (github mode only; normal mode always reads it fresh).
export async function cachedPointer(key, read, now = Date.now()) {
  const hit = state.pointers.get(key);
  if (hit && now - hit.at < POINTER_MS) return hit.info;
  const info = await read();
  state.pointers.set(key, { info, at: now });
  return info;
}

export function redirect(location, mode) {
  return new Response(null, {
    status: 302,
    headers: { location, 'cache-control': 'no-store', 'x-fennec-guard': mode },
  });
}
