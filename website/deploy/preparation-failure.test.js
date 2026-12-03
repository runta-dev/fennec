import assert from 'node:assert/strict';
import test from 'node:test';
import { handlePreparationFailure } from './worker.js';

test('logs sanitized preparation failure and returns 204', async () => {
  const logged = [];
  const req = new Request('https://runfennec.com/api/preparation-failure', {
    method: 'POST',
    headers: { 'content-type': 'application/json', 'cf-ray': 'abc-SIN' },
    body: JSON.stringify({
      step: 'terminal_binary',
      runtime_id: '01a239a6-aec3-7df2-8b14-ebd2023b3047',
      exit_code: 1,
      reason: 'exit status 1',
      stderr: 'sha256sum: WARNING: 1 computed checksum did NOT match',
      os: 'darwin',
      arch: 'arm64',
      env: 'production',
      extra_ignored: 'should-not-appear',
    }),
  });
  const res = await handlePreparationFailure(req, line => logged.push(line));
  assert.equal(res.status, 204);
  assert.equal(logged.length, 1);
  const entry = JSON.parse(logged[0]);
  assert.equal(entry.event, 'preparation_failure');
  assert.equal(entry.step, 'terminal_binary');
  assert.equal(entry.exit_code, 1);
  assert.equal(entry.cf_ray, 'abc-SIN');
  assert.equal('extra_ignored' in entry, false);
});

test('rejects non-POST and oversized payloads', async () => {
  const getRes = await handlePreparationFailure(new Request('https://runfennec.com/api/preparation-failure', { method: 'GET' }));
  assert.equal(getRes.status, 405);
  const bigRes = await handlePreparationFailure(new Request('https://runfennec.com/api/preparation-failure', {
    method: 'POST',
    body: JSON.stringify({ step: 'herdr', stderr: 'x'.repeat(5000) }),
  }));
  assert.equal(bigRes.status, 413);
});
