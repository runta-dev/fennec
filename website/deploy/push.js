// Phone notifications for Fennec for iPhone through Apple's push service
// (APNs), FEN-830.
//
//   POST /api/push/register  {token, env}           -> {handle}
//   POST /api/push/send      {handle, title, body, project?, number?}
//
// The APNs key belongs to the Fennec team and stays here as a Worker secret;
// people's cloud computers never hold it. The phone trades its APNs device
// token for a handle: the token sealed with PUSH_SEAL_KEY (AES-GCM), which
// only this Worker can open. The phone gives the handle to its own cloud
// computer, which asks this Worker to notify it (for example when a request
// is waiting for the person's Mac). The raw token never leaves the phone and
// this Worker, and nothing here is stored: a handle carries all there is.
//
// Send through the workers.dev address (or runfennec.com), never
// fennec.runta.com: the runta.com zone has Authenticated Origin Pulls on, so
// Cloudflare presents its origin-pull.cloudflare.net client certificate on
// every outbound TLS connection of a Worker served there, APNs takes it for
// certificate-based provider auth and drops the handshake, and the fetch
// fails with 520 (FEN-849). Register makes no APNs call and works anywhere.
//
// Rate limits (FEN-849): a PushLimiter Durable Object per key counts one
// fixed window. Per phone (APNs token) caps how often one phone is notified
// however many handles or callers it has; per caller IP caps both routes.
// Over either the route answers 429 with retry-after and nothing reaches
// APNs. Keys are SHA-256 hashes and each object deletes its count once its
// window is over, so no token or address is kept. Workers' rate-limiting
// binding was tried first: it counts per machine, and 40 requests a second
// apart on one key all passed. Without the binding (local runs), or if the
// limiter fails, nothing is limited.
//
// Secrets: APNS_KEY (the .p8, PEM), APNS_KEY_ID, APNS_TEAM_ID, PUSH_SEAL_KEY
// (32 random bytes, base64). Without them both routes answer 503.

export const TOPIC = 'com.runta.fennec.ios';
const HOSTS = { sandbox: 'https://api.sandbox.push.apple.com', production: 'https://api.push.apple.com' };
const TOKEN = /^[0-9a-f]{64,200}$/;
const HANDLE = /^[A-Za-z0-9_-]{40,600}$/;
const PROJECT = /^[a-z0-9][a-z0-9-]{0,63}$/;
const MAX_BYTES = 4096;
const MAX_TITLE = 120;
const MAX_BODY = 400;
// APNs accepts a provider token for an hour and rejects one renewed more
// often than every 20 minutes; reuse one for 40.
const JWT_SECONDS = 40 * 60;
// Both limits count per 60 s. A request waits on the person's Mac at most a
// few times a minute; six notifications a minute is already more than anyone
// wants on their Lock Screen.
export const DEVICE_LIMIT = 6;
export const CLIENT_LIMIT = 60;
export const LIMIT_PERIOD = 60;

function reply(status, body) {
  return new Response(body === undefined ? null : JSON.stringify(body), {
    status,
    headers: { 'cache-control': 'no-store', 'content-type': 'application/json' },
  });
}

function base64url(bytes) {
  let s = '';
  for (const b of bytes) s += String.fromCharCode(b);
  return btoa(s).replaceAll('+', '-').replaceAll('/', '_').replace(/=+$/, '');
}

function fromBase64(text) {
  const s = atob(text.replaceAll('-', '+').replaceAll('_', '/'));
  return Uint8Array.from(s, c => c.charCodeAt(0));
}

function configured(env) {
  return Boolean(env && env.APNS_KEY && env.APNS_KEY_ID && env.APNS_TEAM_ID && env.PUSH_SEAL_KEY);
}

async function sealKey(env) {
  const raw = fromBase64(env.PUSH_SEAL_KEY.trim());
  if (raw.length !== 32) throw new Error('PUSH_SEAL_KEY must be 32 bytes');
  return crypto.subtle.importKey('raw', raw, 'AES-GCM', false, ['encrypt', 'decrypt']);
}

export async function seal(env, token, apnsEnv) {
  const iv = crypto.getRandomValues(new Uint8Array(12));
  const plain = new TextEncoder().encode(JSON.stringify({ v: 1, t: token, e: apnsEnv }));
  const sealed = new Uint8Array(await crypto.subtle.encrypt({ name: 'AES-GCM', iv }, await sealKey(env), plain));
  const out = new Uint8Array(iv.length + sealed.length);
  out.set(iv);
  out.set(sealed, iv.length);
  return base64url(out);
}

// open returns {token, env} for a handle this Worker sealed, else undefined.
export async function open(env, handle) {
  if (typeof handle !== 'string' || !HANDLE.test(handle)) return undefined;
  try {
    const raw = fromBase64(handle);
    const plain = await crypto.subtle.decrypt({ name: 'AES-GCM', iv: raw.slice(0, 12) }, await sealKey(env), raw.slice(12));
    const value = JSON.parse(new TextDecoder().decode(plain));
    if (value.v !== 1 || !TOKEN.test(value.t) || !Object.hasOwn(HOSTS, value.e)) return undefined;
    return { token: value.t, env: value.e };
  } catch {
    return undefined;
  }
}

let cachedJWT;

// providerToken is the ES256 JWT APNs takes as authorization.
export async function providerToken(env, now = Date.now()) {
  const iat = Math.floor(now / 1000);
  const age = cachedJWT ? iat - cachedJWT.iat : -1;
  if (cachedJWT && cachedJWT.key === env.APNS_KEY && cachedJWT.kid === env.APNS_KEY_ID && age >= 0 && age < JWT_SECONDS) return cachedJWT.jwt;
  const pem = env.APNS_KEY.replace(/-----[^-]+-----/g, '').replace(/\s+/g, '');
  const key = await crypto.subtle.importKey('pkcs8', fromBase64(pem), { name: 'ECDSA', namedCurve: 'P-256' }, false, ['sign']);
  const encode = value => base64url(new TextEncoder().encode(JSON.stringify(value)));
  const input = `${encode({ alg: 'ES256', kid: env.APNS_KEY_ID })}.${encode({ iss: env.APNS_TEAM_ID, iat })}`;
  const signature = await crypto.subtle.sign({ name: 'ECDSA', hash: 'SHA-256' }, key, new TextEncoder().encode(input));
  const jwt = `${input}.${base64url(new Uint8Array(signature))}`;
  cachedJWT = { jwt, iat, kid: env.APNS_KEY_ID, key: env.APNS_KEY };
  return jwt;
}

function text(value, max) {
  if (typeof value !== 'string') return undefined;
  const trimmed = value.trim();
  return trimmed && [...trimmed].length <= max ? trimmed : undefined;
}

async function body(request) {
  if (request.method !== 'POST') return { error: reply(405, { error: 'method' }) };
  const raw = await request.text();
  if (raw.length > MAX_BYTES) return { error: reply(413, { error: 'too large' }) };
  try {
    const value = JSON.parse(raw);
    if (value && typeof value === 'object' && !Array.isArray(value)) return { value };
  } catch {}
  return { error: reply(400, { error: 'invalid json' }) };
}

// payload is the notification itself: an alert, grouped per thread, that
// opens the thread when the request is named.
export function payload(input) {
  const title = text(input.title, MAX_TITLE);
  const message = text(input.body, MAX_BODY);
  if (!title || !message) return undefined;
  const out = { aps: { alert: { title, body: message }, sound: 'default' } };
  if (input.project !== undefined || input.number !== undefined) {
    if (typeof input.project !== 'string' || !PROJECT.test(input.project) || !Number.isInteger(input.number) || input.number < 1 || input.number > 1e7) {
      return undefined;
    }
    out.aps['thread-id'] = `${input.project}/${input.number}`;
    out.fennec = { project: input.project, number: input.number };
  }
  return out;
}

// PushLimiter counts the requests of one key (the object's name) in a fixed
// window of `period` seconds and answers whether this one is within `limit`.
// An alarm deletes the count when the window is over.
export class PushLimiter {
  constructor(state) {
    this.storage = state.storage;
  }

  async fetch(request) {
    const { limit, period } = await request.json();
    const now = Date.now();
    let window = await this.storage.get('window');
    if (!window || now - window.start >= period * 1000) {
      window = { start: now, count: 0 };
      await this.storage.setAlarm(now + period * 1000);
    }
    window.count++;
    await this.storage.put('window', window);
    return new Response(JSON.stringify({ success: window.count <= limit }), { headers: { 'content-type': 'application/json' } });
  }

  async alarm() {
    await this.storage.deleteAll();
  }
}

async function sha256(text) {
  const digest = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(text));
  return [...new Uint8Array(digest)].map(b => b.toString(16).padStart(2, '0')).join('');
}

// limited asks the PushLimiter for key whether this request is over limit in
// a window of period seconds; a missing binding or a failing limiter lets it
// through (fail open: the limit guards against abuse, not normal use). The
// download limits in worker.js (FEN-876) share it.
export async function limited(namespace, key, limit, period = LIMIT_PERIOD) {
  if (!namespace) return false;
  try {
    const stub = namespace.get(namespace.idFromName(await sha256(key)));
    const res = await stub.fetch('https://push-limiter/', { method: 'POST', body: JSON.stringify({ limit, period }) });
    const { success } = await res.json();
    return success === false;
  } catch {
    return false;
  }
}

function tooMany(scope) {
  const res = reply(429, { error: 'rate limited', scope });
  res.headers.set('retry-after', String(LIMIT_PERIOD));
  return res;
}

export async function handlePush(request, env, fetchFn = fetch) {
  const path = new URL(request.url).pathname;
  if (path !== '/api/push/register' && path !== '/api/push/send') return reply(404, { error: 'not found' });
  if (!configured(env)) return reply(503, { error: 'push is not configured' });
  const client = request.headers.get('cf-connecting-ip') || 'unknown';
  if (await limited(env.PUSH_LIMITER, `client:${client}`, CLIENT_LIMIT)) return tooMany('client');
  const { value, error } = await body(request);
  if (error) return error;
  if (path === '/api/push/register') {
    const token = typeof value.token === 'string' ? value.token.toLowerCase() : '';
    if (!TOKEN.test(token) || !Object.hasOwn(HOSTS, value.env)) return reply(400, { error: 'invalid token or env' });
    return reply(200, { handle: await seal(env, token, value.env) });
  }
  const device = await open(env, value.handle);
  if (!device) return reply(400, { error: 'invalid handle' });
  const notification = payload(value);
  if (!notification) return reply(400, { error: 'invalid notification' });
  if (await limited(env.PUSH_LIMITER, `device:${device.env}:${device.token}`, DEVICE_LIMIT)) return tooMany('device');
  const apns = await fetchFn(`${HOSTS[device.env]}/3/device/${device.token}`, {
    method: 'POST',
    headers: {
      authorization: `bearer ${await providerToken(env)}`,
      'apns-topic': TOPIC,
      'apns-push-type': 'alert',
      'apns-priority': '10',
      'content-type': 'application/json',
    },
    body: JSON.stringify(notification),
  });
  if (apns.ok) return reply(200, { sent: true });
  let reason = '';
  try { reason = (await apns.json()).reason || ''; } catch {}
  // Gone: the app was removed or turned notifications off for good; the
  // cloud computer forgets the handle.
  if (apns.status === 410 || reason === 'BadDeviceToken' || reason === 'Unregistered') return reply(410, { error: 'device gone', reason });
  return reply(502, { error: 'apns', status: apns.status, reason });
}
