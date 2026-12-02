import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { mkdtempSync, mkdirSync, writeFileSync, readFileSync, existsSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { spawnSync } from 'node:child_process';
import test from 'node:test';

function publish(context, version, prerelease, args = []) {
  const dir = mkdtempSync(join(tmpdir(), 'fennec-r2-test-'));
  context.after(() => rmSync(dir, { recursive: true, force: true }));
  mkdirSync(join(dir, 'bin'));
  mkdirSync(join(dir, 'assets'));
  const files = [`Fennec-${version}-macos-arm64.dmg`, `Fennec-${version}-macos-arm64.zip`, 'provenance.json'];
  const sums = files.map(name => {
    const data = `fixture for ${name}`;
    writeFileSync(join(dir, 'assets', name), data);
    return `${createHash('sha256').update(data).digest('hex')}  ${name}\n`;
  }).join('');
  writeFileSync(join(dir, 'assets', 'SHA256SUMS'), sums);
  writeFileSync(join(dir, 'bin', 'gh'), `#!/bin/bash
if [[ "$1 $2" == 'release view' ]]; then
  if [[ "$*" == *'--json isPrerelease'* ]]; then echo "$TEST_PRERELEASE"; else echo false; fi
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
