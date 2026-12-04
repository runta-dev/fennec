import assert from 'node:assert/strict';
import test from 'node:test';
import { handlePush, open, payload, providerToken, TOPIC } from './push.js';

const TOKEN = 'a1'.repeat(32);

async function testEnv() {
  const pair = await crypto.subtle.generateKey({ name: 'ECDSA', namedCurve: 'P-256' }, true, ['sign', 'verify']);
  const pkcs8 = new Uint8Array(await crypto.subtle.exportKey('pkcs8', pair.privateKey));
  const pem = `-----BEGIN PRIVATE KEY-----\n${btoa(String.fromCharCode(...pkcs8))}\n-----END PRIVATE KEY-----\n`;
  const seal = btoa(String.fromCharCode(...crypto.getRandomValues(new Uint8Array(32))));
  return { env: { APNS_KEY: pem, APNS_KEY_ID: 'TESTKEY123', APNS_TEAM_ID: 'TEAM123456', PUSH_SEAL_KEY: seal }, publicKey: pair.publicKey };
}

function post(path, body) {
  return new Request(`https://runfennec.com${path}`, { method: 'POST', body: typeof body === 'string' ? body : JSON.stringify(body) });
}

async function register(env, token = TOKEN, apnsEnv = 'sandbox') {
  const res = await handlePush(post('/api/push/register', { token, env: apnsEnv }), env);
  assert.equal(res.status, 200);
  return (await res.json()).handle;
}

test('a handle opens only with the Worker key and does not show the token', async () => {
  const { env } = await testEnv();
  const handle = await register(env, TOKEN.toUpperCase());
  assert.ok(!handle.includes(TOKEN));
  assert.deepEqual(await open(env, handle), { token: TOKEN, env: 'sandbox' });
  const { env: other } = await testEnv();
  assert.equal(await open(other, handle), undefined);
  assert.equal(await open(env, handle.slice(0, -4) + 'AAAA'), undefined);
});

test('register rejects bad tokens and environments', async () => {
  const { env } = await testEnv();
  for (const body of [{ token: 'xyz', env: 'sandbox' }, { token: TOKEN, env: 'staging' }, { token: TOKEN }, '[]', 'nope']) {
    assert.equal((await handlePush(post('/api/push/register', body), env)).status, 400, JSON.stringify(body));
  }
  assert.equal((await handlePush(new Request('https://runfennec.com/api/push/register'), env)).status, 405);
});

test('without its secrets push is off', async () => {
  assert.equal((await handlePush(post('/api/push/register', { token: TOKEN, env: 'sandbox' }), {})).status, 503);
});

test('send posts one alert to the device on its APNs host with a signed token', async () => {
  const { env, publicKey } = await testEnv();
  const handle = await register(env, TOKEN, 'production');
  const calls = [];
  const fetchFn = async (url, init) => { calls.push({ url, init }); return new Response(null, { status: 200 }); };
  const res = await handlePush(post('/api/push/send', { handle, title: '在等 Shiqis-MacBook-Pro', body: 'FEN-830：开盖后自动继续', project: 'fennec-c98514', number: 830 }), env, fetchFn);
  assert.equal(res.status, 200);
  assert.equal(calls.length, 1);
  const { url, init } = calls[0];
  assert.equal(url, `https://api.push.apple.com/3/device/${TOKEN}`);
  assert.equal(init.headers['apns-topic'], TOPIC);
  assert.equal(init.headers['apns-push-type'], 'alert');
  const sent = JSON.parse(init.body);
  assert.deepEqual(sent.aps.alert, { title: '在等 Shiqis-MacBook-Pro', body: 'FEN-830：开盖后自动继续' });
  assert.equal(sent.aps['thread-id'], 'fennec-c98514/830');
  assert.deepEqual(sent.fennec, { project: 'fennec-c98514', number: 830 });

  const jwt = init.headers.authorization.replace('bearer ', '');
  const [h, c, s] = jwt.split('.');
  const decode = part => JSON.parse(atob(part.replaceAll('-', '+').replaceAll('_', '/')));
  assert.deepEqual(decode(h), { alg: 'ES256', kid: 'TESTKEY123' });
  assert.equal(decode(c).iss, 'TEAM123456');
  const sig = Uint8Array.from(atob(s.replaceAll('-', '+').replaceAll('_', '/') + '='.repeat((4 - s.length % 4) % 4)), ch => ch.charCodeAt(0));
  assert.ok(await crypto.subtle.verify({ name: 'ECDSA', hash: 'SHA-256' }, publicKey, sig, new TextEncoder().encode(`${h}.${c}`)));
});

test('a sandbox handle goes to the sandbox host', async () => {
  const { env } = await testEnv();
  const handle = await register(env);
  let url;
  await handlePush(post('/api/push/send', { handle, title: 't', body: 'b' }), env, async u => { url = u; return new Response(null, { status: 200 }); });
  assert.ok(url.startsWith('https://api.sandbox.push.apple.com/3/device/'));
});

test('send refuses forged handles and malformed notifications without calling APNs', async () => {
  const { env } = await testEnv();
  const handle = await register(env);
  let called = false;
  const fetchFn = async () => { called = true; return new Response(null, { status: 200 }); };
  const bad = [
    { handle: 'A'.repeat(60), title: 't', body: 'b' },
    { handle, title: '', body: 'b' },
    { handle, title: 't', body: 'x'.repeat(401) },
    { handle, title: 't', body: 'b', project: '../x', number: 1 },
    { handle, title: 't', body: 'b', project: 'fennec', number: 0 },
  ];
  for (const body of bad) {
    assert.equal((await handlePush(post('/api/push/send', body), env, fetchFn)).status, 400, JSON.stringify(body));
  }
  assert.equal(called, false);
});

test('a device APNs no longer knows is reported gone', async () => {
  const { env } = await testEnv();
  const handle = await register(env);
  const gone = await handlePush(post('/api/push/send', { handle, title: 't', body: 'b' }), env,
    async () => new Response(JSON.stringify({ reason: 'Unregistered' }), { status: 410 }));
  assert.equal(gone.status, 410);
  const other = await handlePush(post('/api/push/send', { handle, title: 't', body: 'b' }), env,
    async () => new Response(JSON.stringify({ reason: 'InternalServerError' }), { status: 500 }));
  assert.equal(other.status, 502);
});

test('the provider token is reused, not re-signed on every send', async () => {
  const { env } = await testEnv();
  const now = Date.UTC(2026, 11, 4);
  const first = await providerToken(env, now);
  assert.equal(await providerToken(env, now + 10 * 60 * 1000), first);
  assert.notEqual(await providerToken(env, now + 45 * 60 * 1000), first);
});

test('payload without a thread has no thread fields', () => {
  assert.deepEqual(payload({ title: 't', body: 'b' }), { aps: { alert: { title: 't', body: 'b' }, sound: 'default' } });
});
