import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const nightly = fs.readFileSync(path.join(root, ".github/workflows/nightly-tests.yml"), "utf8");
const byoc = fs.readFileSync(path.join(root, ".github/workflows/byoc-image.yml"), "utf8");
const visuals = fs.readFileSync(path.join(root, ".github/workflows/desktop-archive-visual.yml"), "utf8");

test("ordinary main pushes do not start per-change validation", () => {
  assert.equal(fs.existsSync(path.join(root, ".github/workflows/ci.yml")), false);
  assert.doesNotMatch(nightly, /^  (push|pull_request):/m);
  assert.doesNotMatch(visuals, /^  push:/m);
  assert.doesNotMatch(byoc, /^  pull_request:|branches: \[main\]/m);
  assert.match(byoc, /tags: \['byoc-v\*'\]/);
});

test("nightly runs main on existing machines and preserves failures", () => {
  assert.match(nightly, /^name: Nightly tests$/m);
  assert.match(nightly, /cron: '30 18 \* \* \*'/);
  assert.match(nightly, /cancel-in-progress: false/);
  assert.match(nightly, /runs-on: \[self-hosted, Linux, X64, fennec-ci\]/);
  assert.match(nightly, /runs-on: \[self-hosted, macOS, ARM64, fennec-nightly\]/);
  assert.match(nightly, /fennec-terminal build-exec --platform linux --wait 30m -- sh scripts\/check-linux.sh/);
  for (const mode of ["package", "platform", "desktop"]) {
    assert.match(nightly, new RegExp(`sh scripts/check-macos.sh ${mode}`));
  }
  assert.match(nightly, /bash scripts\/check-ios.sh/);
  assert.doesNotMatch(nightly, /continue-on-error: true|runs-on: (ubuntu|macos|blacksmith)/);
  assert.match(nightly, /run_tests: true/);
});
