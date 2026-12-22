import assert from 'node:assert/strict';
import test from 'node:test';
import worker, { clientKey, DOWNLOAD_LIMITS, downloadBudget } from '../../website/deploy/worker.js';
import { costOf, DownloadLimiter, PRICES, resetGuard, UsageMeter } from '../../website/deploy/cost-guard.js';

test('update metadata uses the stable R2 pointer and version-pinned checksums', async () => {
  const reads = [];
  const env = { RELEASES: { async get(key) {
    reads.push(key);
    return { json: async () => ({ version: '0.5.38', files: { zip: 'Fennec-0.5.38-macos-arm64.zip', checksums: 'SHA256SUMS' } }) };
  } } };
  for (const method of ['GET', 'HEAD']) {
    const response = await worker.fetch(new Request('https://runfennec.com/download/fennec/latest.json', { method }), env);
    assert.equal(response.status, 200);
    assert.equal(response.headers.get('cache-control'), 'no-store');
    assert.match(response.headers.get('content-type'), /application\/json/);
    if (method === 'HEAD') {
      assert.equal(await response.text(), '');
    } else {
      const feed = await response.json();
      assert.equal(feed.version, '0.5.38');
      assert.equal(feed.assets.SHA256SUMS.url, 'https://runfennec.com/download/fennec/v0.5.38/SHA256SUMS');
      assert.equal(feed.assets['Fennec-0.5.38-macos-arm64.zip'].url, 'https://runfennec.com/download/fennec/v0.5.38/Fennec-0.5.38-macos-arm64.zip');
      // FEN-876: a limited or failing runfennec.com falls back to GitHub.
      assert.deepEqual(feed.assets['Fennec-0.5.38-macos-arm64.zip'].fallback_urls, ['https://github.com/runta-dev/fennec/releases/download/v0.5.38/Fennec-0.5.38-macos-arm64.zip']);
      assert.deepEqual(feed.assets.SHA256SUMS.fallback_urls, ['https://github.com/runta-dev/fennec/releases/download/v0.5.38/SHA256SUMS']);
    }
  }
  assert.deepEqual(reads, ['fennec/latest.json', 'fennec/latest.json']);
});

test('update metadata rejects missing, nightly, and unsafe pointers', async () => {
  for (const info of [null, { version: '0.5.38' },
    { version: '0.5.38-nightly.20261203.123456789abc', files: { zip: 'nightly.zip', checksums: 'SHA256SUMS' } },
    { version: '0.5.38', files: { zip: '../other.zip', checksums: 'SHA256SUMS' } },
    { version: '0.5.38', files: { zip: 'Fennec-0.5.38-macos-arm64.zip', checksums: 'https://evil.test/sums' } }]) {
    const env = { RELEASES: { get: async () => info && ({ json: async () => info }) } };
    const response = await worker.fetch(new Request('https://runfennec.com/download/fennec/latest.json'), env);
    assert.equal(response.status, 404);
  }
});

const nightly = '0.5.27-nightly.20261202.123456789abc';
function environment(stableVersion = '0.5.27') {
  const reads = [];
  return {
    reads,
    RELEASES: {
      async get(key) {
        reads.push(key);
        const version = key.endsWith('/nightly.json') ? nightly : stableVersion;
        return { json: async () => ({ version, files: { dmg: `Fennec-${version}-macos-arm64.dmg`, checksums: 'SHA256SUMS' } }) };
      },
    },
  };
}

test('stable and nightly resolve independent pointers', async () => {
  const env = environment();
  for (const [channel, version] of [['latest', '0.5.27'], ['nightly', nightly]]) {
    const response = await worker.fetch(new Request(`https://runfennec.com/download/fennec/${channel}`), env);
    assert.equal(response.status, 302);
    assert.equal(response.headers.get('location'), `https://runfennec.com/download/fennec/v${version}/Fennec-${version}-macos-arm64.dmg`);
    assert.equal(response.headers.get('cache-control'), 'no-store');
  }
  assert.deepEqual(env.reads, ['fennec/latest.json', 'fennec/nightly.json']);
});

test('stable refuses a nightly pointer even if storage was misconfigured', async () => {
  const response = await worker.fetch(new Request('https://runfennec.com/download/fennec/latest'), environment(nightly));
  assert.equal(response.status, 404);
});

test('nightly supports checksum downloads and HEAD', async () => {
  const response = await worker.fetch(new Request('https://runfennec.com/download/fennec/nightly/checksums', { method: 'HEAD' }), environment());
  assert.equal(response.status, 302);
  assert.equal(response.headers.get('location'), `https://runfennec.com/download/fennec/v${nightly}/SHA256SUMS`);
});

test('unknown channels, products, and malformed versions are rejected', async () => {
  for (const path of ['computer-use/nightly', 'fennec/beta', 'fennec/v0.5.27-nightly.bad/file.dmg', 'fennec/nightly/unknown']) {
    const response = await worker.fetch(new Request(`https://runfennec.com/download/${path}`), environment());
    assert.equal(response.status, 404, path);
  }
});

function fenEnvironment(version = '0.5.28') {
  return {
    RELEASES: {
      async get(key) {
        if (key !== 'fen/latest.json') return null;
        const files = { checksums: `fen-${version}-SHA256SUMS` };
        for (const target of ['linux-amd64', 'linux-arm64', 'darwin-amd64', 'darwin-arm64']) files[target] = `fen-${version}-${target}.tar.gz`;
        return { json: async () => ({ product: 'fen', version, files }) };
      },
    },
  };
}

test('fen CLI resolves every platform and its checksums from the stable pointer', async () => {
  for (const target of ['linux-amd64', 'linux-arm64', 'darwin-amd64', 'darwin-arm64']) {
    const response = await worker.fetch(new Request(`https://fennec.runta.com/download/fen/latest/${target}`), fenEnvironment());
    assert.equal(response.status, 302, target);
    assert.equal(response.headers.get('location'), `https://fennec.runta.com/download/fen/v0.5.28/fen-0.5.28-${target}.tar.gz`);
  }
  const sums = await worker.fetch(new Request('https://fennec.runta.com/download/fen/latest/checksums'), fenEnvironment());
  assert.equal(sums.headers.get('location'), 'https://fennec.runta.com/download/fen/v0.5.28/fen-0.5.28-SHA256SUMS');
});

test('fen CLI has no default file, no nightly channel, and refuses a nightly pointer', async () => {
  for (const path of ['fen/latest', 'fen/latest/windows-amd64', 'fen/latest/toString', 'fen/nightly', 'fen/nightly/linux-amd64']) {
    const response = await worker.fetch(new Request(`https://fennec.runta.com/download/${path}`), fenEnvironment());
    assert.equal(response.status, 404, path);
  }
  const response = await worker.fetch(new Request('https://fennec.runta.com/download/fen/latest/linux-amd64'), fenEnvironment(nightly));
  assert.equal(response.status, 404);
});

// limiterNamespace runs real PushLimiter objects in memory, one per name.
function limiterNamespace() {
  const objects = new Map();
  return {
    names: [],
    idFromName(name) { this.names.push(name); return name; },
    get(id) {
      if (!objects.has(id)) {
        const data = new Map();
        const storage = {
          get: async k => data.get(k), put: async (k, v) => { data.set(k, v); },
          setAlarm: async () => {}, deleteAll: async () => { data.clear(); },
        };
        const limiter = new DownloadLimiter({ storage });
        objects.set(id, { fetch: (url, init) => limiter.fetch(new Request(url, init)) });
      }
      return objects.get(id);
    },
  };
}

function fileEnv() {
  const reads = [];
  return {
    reads,
    DOWNLOAD_LIMITER: limiterNamespace(),
    RELEASES: {
      async get(key) {
        reads.push(key);
        return { json: async () => ({ version: '0.5.39', files: { zip: 'Fennec-0.5.39-macos-arm64.zip', dmg: 'Fennec-0.5.39-macos-arm64.dmg', checksums: 'SHA256SUMS' } }),
          httpEtag: '"e"', size: 1, body: 'x', writeHttpMetadata() {} };
      },
      async head() { return { httpEtag: '"e"', size: 1, writeHttpMetadata() {} }; },
    },
  };
}

const get = (path, ip = '203.0.113.7') => new Request(`https://runfennec.com/download/${path}`, { headers: { 'cf-connecting-ip': ip } });

test('download paths count against the meta, file, and cloud budgets', () => {
  const cases = {
    'fennec/latest.json': 'meta', 'fennec/latest': 'meta', 'fennec/latest/zip': 'meta', 'fennec/nightly/checksums': 'meta',
    'fen/latest/linux-amd64': 'meta', 'fennec/v0.5.39/SHA256SUMS': 'meta', 'fen/v0.5.39/fen-0.5.39-SHA256SUMS': 'meta',
    'computer-use/v0.1.0/Computer-Use-0.1.0-full.zip.sha256': 'meta', 'fennec/v0.5.39/provenance.json': 'meta',
    'fennec/v0.5.39/Fennec-0.5.39-macos-arm64.dmg': 'file', 'fennec/v0.5.39/Fennec-0.5.39-macos-arm64.zip': 'file',
    'fen/v0.5.39/fen-0.5.39-linux-arm64.tar.gz': 'file',
    'fennec/v0.5.38/fennec-terminal-linux-amd64.gz': 'cloud',
    'fennec/v0.5.39/fennec-server-linux-amd64.gz': 'cloud', 'fennec/v0.5.39/fennec-server-linux-arm64.gz': 'cloud',
  };
  for (const [path, budget] of Object.entries(cases)) assert.equal(downloadBudget(path.split('/')), budget, path);
});

test('IPv6 callers count by their /64', () => {
  assert.equal(clientKey('198.51.100.4'), '198.51.100.4');
  assert.equal(clientKey('2001:db8:0:1::5'), clientKey('2001:0db8:0000:0001:ffff:1:2:3'));
  assert.notEqual(clientKey('2001:db8:0:1::5'), clientKey('2001:db8:0:2::5'));
  assert.equal(clientKey(null), 'unknown');
});

test('over a budget a caller gets 429 with retry-after and R2 is not read', async () => {
  resetGuard();
  const env = fileEnv();
  const path = 'fennec/v0.5.39/Fennec-0.5.39-macos-arm64.zip';
  for (let i = 0; i < DOWNLOAD_LIMITS.file; i++) {
    assert.equal((await worker.fetch(get(path), env)).status, 200);
  }
  const reads = env.reads.length;
  const over = await worker.fetch(get(path), env);
  assert.equal(over.status, 429);
  assert.equal(over.headers.get('retry-after'), '60');
  assert.equal(over.headers.get('cache-control'), 'no-store');
  assert.equal(over.headers.get('x-fennec-limit'), 'file');
  assert.equal(env.reads.length, reads, 'nothing over the limit reaches R2');
  // The other budgets and other callers are unaffected.
  assert.equal((await worker.fetch(get('fennec/latest.json'), env)).status, 200);
  assert.equal((await worker.fetch(get('fennec/v0.5.39/fennec-server-linux-amd64.gz'), env)).status, 200);
  assert.equal((await worker.fetch(get(path, '198.51.100.9'), env)).status, 200);
  // Keys are hashes, never the address.
  assert.ok(env.DOWNLOAD_LIMITER.names.every(n => /^[0-9a-f]{64}$/.test(n)));
});

test('the meta budget limits update checks and redirects', async () => {
  resetGuard();
  const env = fileEnv();
  for (let i = 0; i < DOWNLOAD_LIMITS.meta; i++) {
    assert.notEqual((await worker.fetch(get(i % 2 ? 'fennec/latest.json' : 'fennec/latest'), env)).status, 429);
  }
  const over = await worker.fetch(get('fennec/v0.5.39/SHA256SUMS'), env);
  assert.equal(over.status, 429);
  assert.equal(over.headers.get('x-fennec-limit'), 'meta');
});

test('a missing or failing limiter never blocks a download', async () => {
  const env = fileEnv();
  delete env.DOWNLOAD_LIMITER;
  assert.equal((await worker.fetch(get('fennec/latest.json'), env)).status, 200);
  env.DOWNLOAD_LIMITER = { idFromName: n => n, get: () => ({ fetch: async () => { throw new Error('limiter down'); } }) };
  assert.equal((await worker.fetch(get('fennec/v0.5.39/Fennec-0.5.39-macos-arm64.dmg'), env)).status, 200);
});

test('the shared cloud egress address is never limited per IP', async () => {
  resetGuard();
  const env = { ...fileEnv(), UNLIMITED_IPS: '40.160.72.21, 192.0.2.1' };
  for (let i = 0; i < DOWNLOAD_LIMITS.file + 5; i++) {
    assert.equal((await worker.fetch(get('fennec/v0.5.39/Fennec-0.5.39-macos-arm64.zip', '40.160.72.21'), env)).status, 200);
  }
  assert.deepEqual(env.DOWNLOAD_LIMITER.names, [], 'no limiter call for the egress address');
});

// meterNamespace runs one real UsageMeter in memory.
function meterNamespace() {
  const data = new Map();
  const meter = new UsageMeter({ storage: { get: async k => data.get(k), put: async (k, v) => { data.set(k, structuredClone(v)); } } });
  return { meter, data, calls: 0, idFromName: n => n, get() { const ns = this; return { fetch: (u, i) => { ns.calls++; return meter.fetch(new Request(u, i)); } }; } };
}

test('the meter prices a day and switches modes at the thresholds', async () => {
  const meter = meterNamespace().meter;
  const post = (day, counts) => meter.fetch(new Request('https://m/', { method: 'POST', body: JSON.stringify({ day, counts, limits: { github: 400, closed: 500 } }) })).then(r => r.json());
  let r = await post('2026-12-04', { worker: 1e6, r2: 1e6, limiter: 1e6 });
  assert.equal(r.mode, 'normal');
  assert.ok(Math.abs(r.cost - (0.30 + 0.36 + 0.15 + PRICES.flush / 1e6)) < 1e-9);
  r = await post('2026-12-04', { worker: 700e6, r2: 700e6 });
  assert.equal(r.mode, 'github', `${r.cost}`);
  r = await post('2026-12-04', { worker: 200e6 });
  assert.equal(r.mode, 'closed', `${r.cost}`);
  // A late flush from an earlier day is dropped; a new day starts at zero.
  r = await post('2026-12-03', { worker: 1e9 });
  assert.equal(r.day, '2026-12-04');
  r = await post('2026-12-05', { worker: 1 });
  assert.equal(r.mode, 'normal');
  assert.ok(r.cost < 0.001);
  assert.ok(Math.abs(costOf({ worker: 1e6 }) - 0.30) < 1e-12);
});

// guardEnv is fileEnv with a meter whose day already costs `usd`.
async function guardEnv(usd, override) {
  resetGuard();
  const env = { ...fileEnv(), USAGE_METER: meterNamespace(), GUARD_GITHUB_USD: '800', GUARD_CLOSED_USD: '900' };
  if (override) env.DOWNLOAD_GUARD = { get: async () => JSON.stringify(override) };
  const day = new Date().toISOString().slice(0, 10);
  await env.USAGE_METER.meter.fetch(new Request('https://m/', { method: 'POST', body: JSON.stringify({ day, counts: { worker: Math.round(usd / 0.30 * 1e6) }, limits: { github: 800, closed: 900 } }) }));
  // The first request of an isolate asks the meter; wait for that answer.
  const pending = [];
  await worker.fetch(get('fennec/latest.json', '198.51.100.200'), env, { waitUntil: p => pending.push(p) });
  await Promise.all(pending);
  env.reads.length = 0;
  env.DOWNLOAD_LIMITER.names.length = 0;
  return env;
}

test('below the threshold downloads come from R2 as before', async () => {
  const env = await guardEnv(10);
  const res = await worker.fetch(get('fennec/v0.5.39/Fennec-0.5.39-macos-arm64.zip'), env, { waitUntil() {} });
  assert.equal(res.status, 200);
  assert.equal(res.headers.get('x-fennec-guard'), null);
  assert.deepEqual(env.reads, ['fennec/v0.5.39/Fennec-0.5.39-macos-arm64.zip']);
});

test('github mode sends every download to the same file on GitHub without R2 or the limiter', async () => {
  const env = await guardEnv(850);
  const cases = {
    'fennec/v0.5.39/Fennec-0.5.39-macos-arm64.zip': 'https://github.com/runta-dev/fennec/releases/download/v0.5.39/Fennec-0.5.39-macos-arm64.zip',
    'fennec/v0.5.38/fennec-terminal-linux-arm64.gz': 'https://github.com/runta-dev/fennec/releases/download/v0.5.38/fennec-terminal-linux-arm64.gz',
    'fennec/v0.5.39/fennec-server-linux-amd64.gz': 'https://github.com/runta-dev/fennec/releases/download/v0.5.39/fennec-server-linux-amd64.gz',
    'fen/v0.5.39/fen-0.5.39-SHA256SUMS': 'https://github.com/runta-dev/fennec/releases/download/v0.5.39/fen-0.5.39-SHA256SUMS',
    'computer-use/v0.1.0/Computer-Use-0.1.0.dmg': 'https://github.com/runta-dev/fennec/releases/download/fennec-cua-v0.1.0/Computer-Use-0.1.0.dmg',
    'fennec/latest.json': 'https://api.github.com/repos/runta-dev/fennec/releases/latest',
  };
  for (const [path, location] of Object.entries(cases)) {
    const res = await worker.fetch(get(path), env, { waitUntil() {} });
    assert.equal(res.status, 302, path);
    assert.equal(res.headers.get('location'), location, path);
    assert.equal(res.headers.get('x-fennec-guard'), 'github');
  }
  assert.deepEqual(env.reads, []);
  assert.deepEqual(env.DOWNLOAD_LIMITER.names, []);
  // latest reads its pointer once, then serves it from memory.
  for (let i = 0; i < 3; i++) {
    const res = await worker.fetch(get('fennec/latest/zip'), env, { waitUntil() {} });
    assert.equal(res.headers.get('location'), 'https://github.com/runta-dev/fennec/releases/download/v0.5.39/Fennec-0.5.39-macos-arm64.zip');
  }
  assert.deepEqual(env.reads, ['fennec/latest.json']);
});

test('closed mode answers from the path alone', async () => {
  const env = await guardEnv(950);
  const cases = {
    'fennec/v0.5.39/Fennec-0.5.39-macos-arm64.dmg': 'https://github.com/runta-dev/fennec/releases/download/v0.5.39/Fennec-0.5.39-macos-arm64.dmg',
    'fennec/latest': 'https://github.com/runta-dev/fennec/releases/latest',
    'fennec/latest.json': 'https://api.github.com/repos/runta-dev/fennec/releases/latest',
    'fen/latest/checksums': 'https://github.com/runta-dev/fennec/releases',
  };
  for (const [path, location] of Object.entries(cases)) {
    const res = await worker.fetch(get(path), env, { waitUntil() {} });
    assert.equal(res.status, 302, path);
    assert.equal(res.headers.get('location'), location, path);
    assert.equal(res.headers.get('x-fennec-guard'), 'closed');
  }
  assert.deepEqual(env.reads, []);
});

test('the KV override forces a mode, for listed callers only', async () => {
  const env = await guardEnv(1, { mode: 'github', ips: ['203.0.113.50'] });
  const forced = await worker.fetch(get('fennec/v0.5.39/Fennec-0.5.39-macos-arm64.zip', '203.0.113.50'), env, { waitUntil() {} });
  assert.equal(forced.status, 302);
  assert.equal(forced.headers.get('x-fennec-guard'), 'github');
  const others = await worker.fetch(get('fennec/v0.5.39/Fennec-0.5.39-macos-arm64.zip', '203.0.113.51'), env, { waitUntil() {} });
  assert.equal(others.status, 200);
  const expired = await guardEnv(1, { mode: 'closed', until: '2000-01-01T00:00:00Z' });
  assert.equal((await worker.fetch(get('fennec/latest.json'), expired, { waitUntil() {} })).status, 200);
});

test('isolates report to the meter in batches, not per request', async () => {
  resetGuard();
  const env = { ...fileEnv(), USAGE_METER: meterNamespace() };
  const pending = [];
  for (let i = 0; i < 1200; i++) await worker.fetch(get('fennec/latest.json', `198.51.100.${i % 250}`), env, { waitUntil: p => pending.push(p) });
  await Promise.all(pending);
  // Each request here counts 3 units (Worker, limiter, R2 read): one meter
  // call per ~167 requests, never one per request.
  assert.ok(env.USAGE_METER.calls <= 10, `${env.USAGE_METER.calls} meter calls for 1200 requests`);
});
