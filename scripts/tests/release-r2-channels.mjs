import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { mkdtempSync, mkdirSync, writeFileSync, readFileSync, existsSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { spawnSync } from 'node:child_process';
import test from 'node:test';

function publish(context, version, prerelease, args = [], { fen = false, tamperFen = false, tamperApp = false, terminal = false, legacy = false, tamperTerminal = false, omitTerminal = false } = {}) {
  const dir = mkdtempSync(join(tmpdir(), 'fennec-r2-test-'));
  context.after(() => rmSync(dir, { recursive: true, force: true }));
  mkdirSync(join(dir, 'bin'));
  mkdirSync(join(dir, 'assets'));
  const files = [`Fennec-${version}-macos-arm64.dmg`, `Fennec-${version}-macos-arm64.zip`, 'provenance.json'];
  if (legacy) files.push('fennec-terminal-linux-amd64.gz', 'fennec-terminal-linux-arm64.gz');
  if (terminal) files.push('fennec-server-linux-amd64.gz', 'fennec-server-linux-arm64.gz');
  const sums = files.map(name => {
    const data = `fixture for ${name}`;
    writeFileSync(join(dir, 'assets', name), data);
    return `${createHash('sha256').update(data).digest('hex')}  ${name}\n`;
  }).join('');
  writeFileSync(join(dir, 'assets', 'SHA256SUMS'), sums);
  if (tamperApp) writeFileSync(join(dir, 'assets', `Fennec-${version}-macos-arm64.zip`), 'tampered');
  if (tamperTerminal) writeFileSync(join(dir, 'assets', 'fennec-server-linux-amd64.gz'), 'tampered');
  if (omitTerminal) rmSync(join(dir, 'assets', 'fennec-server-linux-arm64.gz'));
  if (fen) {
    const archives = ['linux-amd64', 'linux-arm64', 'darwin-amd64', 'darwin-arm64'].map(target => `fen-${version}-${target}.tar.gz`);
    const fenSums = archives.map(name => {
      writeFileSync(join(dir, 'assets', name), `fixture for ${name}`);
      return `${createHash('sha256').update(tamperFen ? 'tampered' : `fixture for ${name}`).digest('hex')}  ${name}\n`;
    }).join('');
    writeFileSync(join(dir, 'assets', `fen-${version}-SHA256SUMS`), fenSums);
  }
  writeFileSync(join(dir, 'bin', 'gh'), `#!/bin/bash
if [[ "$1 $2" == 'release view' ]]; then
  if [[ "$*" == *'--json isPrerelease'* ]]; then echo "$TEST_PRERELEASE"
  elif [[ "$*" == *'--json assets'* ]]; then ls "$TEST_ASSETS"
  else echo false; fi
elif [[ "$1 $2" == 'release download' ]]; then
  while [[ "$1" != '-D' ]]; do shift; done
  cp "$TEST_ASSETS/"* "$2/"
else
  exit 99
fi
`, { mode: 0o700 });
  writeFileSync(join(dir, 'bin', 'aws'), `#!/bin/bash
printf '%s\\n' "$*" >> "$TEST_PUTS"
`, { mode: 0o700 });
  const result = spawnSync('bash', ['scripts/sync-release-r2.sh', `v${version}`, ...args], {
    encoding: 'utf8',
    env: { ...process.env, PATH: `${dir}/bin:${process.env.PATH}`, TEST_ASSETS: `${dir}/assets`, TEST_PUTS: `${dir}/puts`, TEST_PRERELEASE: String(prerelease), R2_ACCESS_KEY_ID: 'fixture', R2_SECRET_ACCESS_KEY: 'fixture', CLOUDFLARE_ACCOUNT_ID: 'fixture' },
  });
  return { result, puts: existsSync(join(dir, 'puts')) ? readFileSync(join(dir, 'puts'), 'utf8') : '' };
}

test('nightly writes its own pointer even when no-latest is requested', context => {
  for (const args of [[], ['--no-latest']]) {
    const { result, puts } = publish(context, '0.5.27-nightly.20261202.123456789abc', true, args);
    assert.equal(result.status, 0, result.stderr);
    assert.match(puts, /s3:\/\/fennec-releases\/fennec\/nightly.json/);
    assert.doesNotMatch(puts, /s3:\/\/fennec-releases\/fennec\/latest.json/);
  }
});

test('stable release still updates only the stable pointer', context => {
  const { result, puts } = publish(context, '0.5.27', false);
  assert.equal(result.status, 0, result.stderr);
  assert.match(puts, /s3:\/\/fennec-releases\/fennec\/latest.json/);
  assert.doesNotMatch(puts, /nightly.json/);
  const pointer = puts.indexOf('s3://fennec-releases/fennec/latest.json');
  for (const file of ['Fennec-0.5.27-macos-arm64.zip', 'Fennec-0.5.27-macos-arm64.dmg', 'SHA256SUMS']) {
    const upload = puts.indexOf(`s3://fennec-releases/fennec/v0.5.27/${file}`);
    assert.ok(upload >= 0 && upload < pointer, `${file} must be uploaded before latest.json`);
  }
});

test('an app archive with a bad checksum cannot advance the R2 pointer', context => {
  const { result, puts } = publish(context, '0.5.27', false, [], { tamperApp: true });
  assert.notEqual(result.status, 0);
  assert.equal(puts, '');
});

test('Linux terminal artifacts and checksums precede the release pointer', context => {
  const { result, puts } = publish(context, '0.5.38', false, [], { terminal: true });
  assert.equal(result.status, 0, result.stderr);
  const pointer = puts.indexOf('s3://fennec-releases/fennec/latest.json');
  for (const file of ['fennec-server-linux-amd64.gz', 'fennec-server-linux-arm64.gz', 'SHA256SUMS']) {
    const upload = puts.indexOf(`s3://fennec-releases/fennec/v0.5.38/${file}`);
    assert.ok(upload >= 0 && upload < pointer, file);
    if (file.endsWith('.gz')) {
      const command = puts.split('\n').find(line => line.includes(`/v0.5.38/${file} `));
      assert.ok(command.includes('--content-type application/gzip'), command);
    }
  }
});

test('syncing a previous release preserves its original Linux artifact names', context => {
  const { result, puts } = publish(context, '0.5.37', false, [], { legacy: true });
  assert.equal(result.status, 0, result.stderr);
  for (const arch of ['amd64', 'arm64']) {
    assert.ok(puts.includes(`/fennec/v0.5.37/fennec-terminal-linux-${arch}.gz`));
  }
  assert.doesNotMatch(puts, /fennec-server-linux/);
});

test('a corrupted Linux artifact blocks all R2 publication', context => {
  const { result, puts } = publish(context, '0.5.38', false, [], { terminal: true, tamperTerminal: true });
  assert.notEqual(result.status, 0);
  assert.equal(puts, '');
});

test('a missing Linux architecture in a new release blocks R2 publication', context => {
  const { result, puts } = publish(context, '0.5.38', false, [], { terminal: true, omitTerminal: true });
  assert.notEqual(result.status, 0);
  assert.equal(puts, '');
});

test('prerelease cannot be forced into the stable download', context => {
  const { result, puts } = publish(context, '0.5.27', true);
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, /prerelease cannot become latest/);
  assert.equal(puts, '');
});

test('nightly must be marked as a GitHub prerelease', context => {
  const { result, puts } = publish(context, '0.5.27-nightly.20261202.123456789abc', false);
  assert.notEqual(result.status, 0);
  assert.equal(puts, '');
});

test('stable release with fen archives fills the fen product and its pointer', context => {
  const { result, puts } = publish(context, '0.5.28', false, [], { fen: true });
  assert.equal(result.status, 0, result.stderr);
  for (const target of ['linux-amd64', 'linux-arm64', 'darwin-amd64', 'darwin-arm64']) {
    assert.match(puts, new RegExp(`s3://fennec-releases/fen/v0\\.5\\.28/fen-0\\.5\\.28-${target}\\.tar\\.gz`));
  }
  assert.match(puts, /s3:\/\/fennec-releases\/fen\/v0\.5\.28\/fen-0\.5\.28-SHA256SUMS/);
  assert.match(puts, /s3:\/\/fennec-releases\/fen\/latest.json/);
});

test('fen archives that fail their checksums are not published', context => {
  const { result, puts } = publish(context, '0.5.28', false, [], { fen: true, tamperFen: true });
  assert.notEqual(result.status, 0);
  assert.doesNotMatch(puts, /fen\/latest.json/);
  assert.doesNotMatch(puts, /s3:\/\/fennec-releases\/fen\//);
});

test('a stable release without fen archives leaves the fen product alone', context => {
  const { result, puts } = publish(context, '0.5.27', false);
  assert.equal(result.status, 0, result.stderr);
  assert.doesNotMatch(puts, /s3:\/\/fennec-releases\/fen\//);
});

test('no-latest stable sync uploads fen files without moving the fen pointer', context => {
  const { result, puts } = publish(context, '0.5.28', false, ['--no-latest'], { fen: true });
  assert.equal(result.status, 0, result.stderr);
  assert.match(puts, /s3:\/\/fennec-releases\/fen\/v0\.5\.28\//);
  assert.doesNotMatch(puts, /fen\/latest.json/);
});

test('nightly never touches the fen product', context => {
  const { result, puts } = publish(context, '0.5.27-nightly.20261202.123456789abc', true, [], { fen: true });
  assert.equal(result.status, 0, result.stderr);
  assert.doesNotMatch(puts, /s3:\/\/fennec-releases\/fen\//);
});
