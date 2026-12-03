import assert from 'node:assert/strict';
import test from 'node:test';
import worker from '../../website/deploy/worker.js';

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
