// website/public/install.sh against the real download worker, with the R2
// bucket served from a temporary directory.
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { createServer } from 'node:http';
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { spawn, spawnSync } from 'node:child_process';
import test from 'node:test';
import worker from '../../website/deploy/worker.js';

const os = { linux: 'linux', darwin: 'darwin' }[process.platform];
const arch = { x64: 'amd64', arm64: 'arm64' }[process.arch];

function bucket(context, versions, pointer, { tamper = false } = {}) {
  const root = mkdtempSync(join(tmpdir(), 'fen-install-test-'));
  context.after(() => rmSync(root, { recursive: true, force: true }));
  const objects = new Map();
  for (const version of versions) {
    const stage = join(root, `stage-${version}`);
    mkdirSync(stage);
    mkdirSync(join(stage, 'bin'));
    mkdirSync(join(stage, 'share', 'fennec'), { recursive: true });
    writeFileSync(join(stage, 'bin', 'fen'), `#!/bin/sh\necho "fen ${version} $*"\n`);
    chmodSync(join(stage, 'bin', 'fen'), 0o755);
    for (const arch of ['amd64', 'arm64']) writeFileSync(join(stage, 'share', 'fennec', `fennec-terminal-linux-${arch}`), `terminal ${version}`);
    const sums = [];
    for (const target of ['linux-amd64', 'linux-arm64', 'darwin-amd64', 'darwin-arm64']) {
      const name = `fen-${version}-${target}.tar.gz`;
      const archive = join(root, name);
      assert.equal(spawnSync('tar', ['-C', stage, '-czf', archive, 'bin', 'share']).status, 0);
      const data = readFileSync(archive);
      objects.set(`fen/v${version}/${name}`, data);
      sums.push(`${createHash('sha256').update(tamper ? Buffer.from('x') : data).digest('hex')}  ${name}\n`);
    }
    objects.set(`fen/v${version}/fen-${version}-SHA256SUMS`, Buffer.from(sums.join('')));
  }
  if (pointer) {
    const files = { checksums: `fen-${pointer}-SHA256SUMS` };
    for (const target of ['linux-amd64', 'linux-arm64', 'darwin-amd64', 'darwin-arm64']) files[target] = `fen-${pointer}-${target}.tar.gz`;
    objects.set('fen/latest.json', Buffer.from(JSON.stringify({ product: 'fen', version: pointer, files })));
  }
  const RELEASES = {
    async get(key) {
      const data = objects.get(key);
      if (!data) return null;
      return { json: async () => JSON.parse(data), body: data, size: data.length, httpEtag: '"x"', writeHttpMetadata() {} };
    },
    async head(key) { return this.get(key); },
  };
  return { root, env: { RELEASES, ASSETS: { fetch: () => new Response('asset') } } };
}

async function serve(context, env) {
  const server = createServer(async (req, res) => {
    const response = await worker.fetch(new Request(`http://${req.headers.host}${req.url}`, { method: req.method }), env);
    res.writeHead(response.status, Object.fromEntries(response.headers));
    res.end(Buffer.from(await response.arrayBuffer()));
  });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  context.after(() => server.close());
  return `http://127.0.0.1:${server.address().port}/download/fen`;
}

function install(base, dir, extra = {}) {
  return new Promise(resolve => {
    const child = spawn('sh', ['website/public/install.sh'], {
      env: { PATH: process.env.PATH, HOME: dir, FEN_DOWNLOAD_URL: base, ...extra },
    });
    let stdout = '', stderr = '';
    child.stdout.on('data', d => { stdout += d; });
    child.stderr.on('data', d => { stderr += d; });
    child.on('close', status => resolve({ status, stdout, stderr }));
  });
}

test('installs the latest stable fen into ~/.local/bin after checking SHA256', { skip: !os || !arch }, async context => {
  const { root, env } = bucket(context, ['0.5.27', '0.5.28'], '0.5.28');
  const base = await serve(context, env);
  const result = await install(base, root);
  assert.equal(result.status, 0, result.stderr);
  assert.match(result.stdout, new RegExp(`Downloading fen 0\\.5\\.28 for ${os}/${arch}`));
  assert.match(result.stdout, /Verified SHA256 [0-9a-f]{64}/);
  assert.match(result.stdout, /is not in your PATH/);
  const run = spawnSync(join(root, '.local/bin/fen'), ['login'], { encoding: 'utf8' });
  assert.equal(run.stdout.trim(), 'fen 0.5.28 login');
  for (const arch of ['amd64', 'arm64']) {
    assert.equal(readFileSync(join(root, '.local/share/fennec', `fennec-terminal-linux-${arch}`), 'utf8'), 'terminal 0.5.28');
  }
});

test('FEN_VERSION pins a stable version and FEN_INSTALL_DIR moves the target', { skip: !os || !arch }, async context => {
  const { root, env } = bucket(context, ['0.5.27', '0.5.28'], '0.5.28');
  const base = await serve(context, env);
  const target = join(root, 'bin');
  const result = await install(base, root, { FEN_VERSION: 'v0.5.27', FEN_INSTALL_DIR: target, PATH: `${target}:${process.env.PATH}` });
  assert.equal(result.status, 0, result.stderr);
  assert.doesNotMatch(result.stdout, /not in your PATH/);
  assert.equal(spawnSync(join(target, 'fen'), [], { encoding: 'utf8' }).stdout.trim(), 'fen 0.5.27');
});

test('a checksum mismatch installs nothing', { skip: !os || !arch }, async context => {
  const { root, env } = bucket(context, ['0.5.28'], '0.5.28', { tamper: true });
  const base = await serve(context, env);
  const result = await install(base, root);
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, /checksum mismatch/);
  assert.equal(existsSync(join(root, '.local/bin/fen')), false);
});

test('nightly versions are refused, from the pointer or FEN_VERSION', { skip: !os || !arch }, async context => {
  const nightly = '0.5.28-nightly.20261202.123456789abc';
  const { root, env } = bucket(context, [], nightly);
  const base = await serve(context, env);
  assert.notEqual((await install(base, root)).status, 0);
  const pinned = await install(base, root, { FEN_VERSION: nightly });
  assert.notEqual(pinned.status, 0);
  assert.match(pinned.stderr, /not a stable version/);
  assert.equal(existsSync(join(root, '.local/bin/fen')), false);
});
