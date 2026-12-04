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
// Send through the workers.dev address: on the custom domains the fetch to
// APNs fails with Cloudflare 520 (FEN-830, 2026-12-04). Register works on both.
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

export async function handlePush(request, env, fetchFn = fetch) {
  const path = new URL(request.url).pathname;
  if (path !== '/api/push/register' && path !== '/api/push/send') return reply(404, { error: 'not found' });
  if (!configured(env)) return reply(503, { error: 'push is not configured' });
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
