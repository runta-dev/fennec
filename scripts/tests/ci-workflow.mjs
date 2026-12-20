import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const nightly = fs.readFileSync(path.join(root, ".github/workflows/nightly-tests.yml"), "utf8");
const byoc = fs.readFileSync(path.join(root, ".github/workflows/byoc-image.yml"), "utf8");
const visuals = fs.readFileSync(path.join(root, ".github/workflows/desktop-archive-visual.yml"), "utf8");
const staticChecks = fs.readFileSync(path.join(root, ".github/workflows/static-checks.yml"), "utf8");

test("full test suites remain nightly", () => {
  assert.equal(fs.existsSync(path.join(root, ".github/workflows/ci.yml")), false);
  assert.doesNotMatch(nightly, /^  (push|pull_request):/m);
  assert.doesNotMatch(staticChecks, /^  pull_request:/m);
  assert.doesNotMatch(visuals, /^  push:/m);
  assert.doesNotMatch(byoc, /^  pull_request:|branches: \[main\]/m);
  assert.match(byoc, /tags: \['byoc-v\*'\]/);
});

test("a queued macOS job cannot block Linux or BYOC in later nightlies", () => {
  assert.doesNotMatch(nightly, /^concurrency:/m);
  for (const job of ["linux", "macos", "byoc"]) {
    const block = nightly.split(`\n  ${job}:\n`)[1].split(/\n  \S/)[0];
    assert.match(block, new RegExp(`^    concurrency:\n      group: nightly-tests-main-${job}\n      cancel-in-progress: false$`, "m"));
    if (job === "byoc") {
      assert.match(block, /^    needs: linux$/m);
    } else {
      assert.doesNotMatch(block, /^    needs:/m);
    }
  }
});

test("nightly runs main on existing machines and preserves failures", () => {
  assert.match(nightly, /^name: Nightly tests$/m);
  assert.match(nightly, /cron: '30 18 \* \* \*'/);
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

test("static checks run on main pushes without nightly in the name", () => {
  const nameMatch = staticChecks.match(/^name:\s*(.+)$/m);
  assert.ok(nameMatch, "static-checks.yml must declare a workflow name");
  assert.equal(nameMatch[1].trim(), "Static checks");
  assert.doesNotMatch(nameMatch[1], /nightly/i);
  assert.doesNotMatch(staticChecks, /^  schedule:/m);
  assert.match(staticChecks, /^  push:\n    branches: \[main\]/m);
  assert.match(staticChecks, /^  workflow_dispatch:/m);
  assert.doesNotMatch(staticChecks, /^  group: static-checks-main$/m);
  assert.match(staticChecks, /^    concurrency:\n      group: static-checks-main-go\n      cancel-in-progress: true$/m);
  assert.match(staticChecks, /^    concurrency:\n      group: static-checks-main-desktop\n      cancel-in-progress: true$/m);
  assert.match(staticChecks, /make check-gofmt/);
  assert.match(staticChecks, /make check-english/);
  assert.match(staticChecks, /make check-agent-rules/);
  assert.match(staticChecks, /AGENT_RULES_COMMITS: \$\{\{ github\.event\.before \}\}\.\.\$\{\{ github\.sha \}\}/);
  assert.match(staticChecks, /make check-vet/);
  assert.match(staticChecks, /sh scripts\/check-macos\.sh desktop-compile/);
  assert.doesNotMatch(staticChecks, /continue-on-error: true|runs-on: (ubuntu|macos|blacksmith)/);
});
