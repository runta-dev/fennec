import assert from 'node:assert/strict';
import test from 'node:test';
import worker from '../../website/deploy/worker.js';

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
