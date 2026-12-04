import assert from 'node:assert/strict';
import test from 'node:test';
import worker, { clientKey, DOWNLOAD_LIMITS, downloadBudget } from '../../website/deploy/worker.js';
import { PushLimiter } from '../../website/deploy/push.js';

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
        const limiter = new PushLimiter({ storage });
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
    PUSH_LIMITER: limiterNamespace(),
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
    'fennec/v0.5.39/fennec-terminal-linux-amd64.gz': 'cloud', 'fennec/v0.5.39/fennec-terminal-linux-arm64.gz': 'cloud',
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
  assert.equal((await worker.fetch(get('fennec/v0.5.39/fennec-terminal-linux-amd64.gz'), env)).status, 200);
  assert.equal((await worker.fetch(get(path, '198.51.100.9'), env)).status, 200);
  // Keys are hashes, never the address.
  assert.ok(env.PUSH_LIMITER.names.every(n => /^[0-9a-f]{64}$/.test(n)));
});

test('the meta budget limits update checks and redirects', async () => {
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
  delete env.PUSH_LIMITER;
  assert.equal((await worker.fetch(get('fennec/latest.json'), env)).status, 200);
  env.PUSH_LIMITER = { idFromName: n => n, get: () => ({ fetch: async () => { throw new Error('limiter down'); } }) };
  assert.equal((await worker.fetch(get('fennec/v0.5.39/Fennec-0.5.39-macos-arm64.dmg'), env)).status, 200);
});
