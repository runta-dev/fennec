import assert from 'node:assert/strict';
import { mkdtempSync, mkdirSync, writeFileSync, readFileSync, existsSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { spawnSync } from 'node:child_process';
import test from 'node:test';

const source = 'a'.repeat(40);
const linuxTest = process.platform === 'linux' ? test : test.skip;
function fixture(context) {
  const dir = mkdtempSync(join(tmpdir(), 'fennec-nightly-test-'));
  context.after(() => rmSync(dir, { recursive: true, force: true }));
  mkdirSync(join(dir, 'bin'));
  mkdirSync(join(dir, 'state'));
  writeFileSync(join(dir, 'bin', 'flock'), `#!/bin/bash
if [[ -n "$TEST_LOCK_FAILURE" ]]; then exit "$TEST_LOCK_FAILURE"; fi
exec /usr/bin/flock "$@"
`, { mode: 0o700 });
  writeFileSync(join(dir, 'bin', 'gh'), `#!/bin/bash
printf '%s\\n' "$*" >> "$TEST_CALLS"
if [[ "$1" == api && "$2" == repos/runta-dev/fennec/commits/main ]]; then
  if [[ "$TEST_API_FAILURE" == 1 ]]; then exit 42; fi
  echo '${source}'
elif [[ "$1" == workflow && "$2" == run && "$3" == nightly-status.yml ]]; then
  if [[ "$TEST_REPORT_FAILURE" == 1 ]]; then exit 43; fi
else
  echo 'Unexpected GitHub operation' >&2
  exit 99
fi
`, { mode: 0o700 });
  return {
    dir,
    run(extra = {}) {
      return spawnSync('bash', ['scripts/nightly-release-macos.sh'], {
        encoding: 'utf8',
        env: { ...process.env, PATH: `${dir}/bin:${process.env.PATH}`, FENNEC_NIGHTLY_STATE: `${dir}/state`, TEST_CALLS: `${dir}/calls`, ...extra },
      });
    },
  };
}

linuxTest('unchanged main reports a skip without building or publishing', context => {
  const setup = fixture(context);
  writeFileSync(join(setup.dir, 'state', 'success-sha'), `${source}\n`);
  const result = setup.run();
  assert.equal(result.status, 0, result.stderr);
  const calls = readFileSync(join(setup.dir, 'calls'), 'utf8');
  assert.match(calls, /result=skipped/);
  assert.doesNotMatch(calls, /fennec-release.yml|release create/);
  assert.equal(readFileSync(join(setup.dir, 'state', 'success-sha'), 'utf8'), `${source}\n`);
});

linuxTest('source lookup failure fails the service and reports a failed CI result', context => {
  const setup = fixture(context);
  const result = setup.run({ TEST_API_FAILURE: '1' });
  assert.equal(result.status, 42);
  assert.match(readFileSync(join(setup.dir, 'calls'), 'utf8'), /result=failure/);
  assert.equal(existsSync(join(setup.dir, 'state', 'success-sha')), false);
});

linuxTest('a failed CI notification cannot silently succeed', context => {
  const setup = fixture(context);
  writeFileSync(join(setup.dir, 'state', 'success-sha'), `${source}\n`);
  assert.equal(setup.run({ TEST_REPORT_FAILURE: '1' }).status, 1);
});

linuxTest('lock errors fail rather than being mistaken for an overlapping run', context => {
  const setup = fixture(context);
  assert.equal(setup.run({ TEST_LOCK_FAILURE: '74' }).status, 74);
  assert.match(readFileSync(join(setup.dir, 'calls'), 'utf8'), /result=failure/);
});

linuxTest('an overlapping run exits without building or reporting a false result', context => {
  const setup = fixture(context);
  assert.equal(setup.run({ TEST_LOCK_FAILURE: '75' }).status, 0);
  assert.equal(existsSync(join(setup.dir, 'calls')), false);
});
