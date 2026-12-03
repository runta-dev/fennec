import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

// FEN-801: Blacksmith reports runner.environment == self-hosted just like the
// Fennec runner, so the Linux check must decide on build-exec with the same
// condition runs-on uses to pick the Fennec runner, never runner.environment.

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const workflow = fs.readFileSync(path.join(root, ".github/workflows/ci.yml"), "utf8");

function job(name) {
  const lines = workflow.split("\n");
  const start = lines.indexOf(`  ${name}:`);
  assert.notEqual(start, -1, `job ${name} not found`);
  const end = lines.findIndex((line, i) => i > start && /^  [A-Za-z_-]+:$/.test(line));
  return lines.slice(start, end === -1 ? undefined : end).join("\n");
}

const check = job("check");
const runsOn = check.match(/^    runs-on: \$\{\{ fromJSON\((.+) && '(\[[^']*\])' \|\| '(\[[^']*\])'\) \}\}$/m);
const buildExecEnv = check.match(/^      FENNEC_CI_BUILD_EXEC: \$\{\{ (.+) \}\}$/m);

// Evaluates the small subset of GitHub expressions these conditions use.
function evaluate(expression, context) {
  const js = expression
    .replace(/\bgithub\.ref\b/g, JSON.stringify(context.ref))
    .replace(/\bgithub\.event_name\b/g, JSON.stringify(context.event))
    .replace(/\bvars\.FENNEC_LINUX_RUNNER\b/g, JSON.stringify(context.linuxRunner))
    .replace(/!=/g, "!==")
    .replace(/([^!=])==/g, "$1===");
  assert.match(js, /^[\s"'\w/.\-=!&|()]+$/, `unexpected expression: ${expression}`);
  return Function(`"use strict"; return (${js});`)();
}

test("check job picks the runner and build-exec with one condition", () => {
  assert.ok(runsOn, "check runs-on no longer has the expected fromJSON(cond && fennec || blacksmith) shape");
  assert.ok(buildExecEnv, "check job must set FENNEC_CI_BUILD_EXEC");
  assert.equal(buildExecEnv[1], runsOn[1]);
  assert.deepEqual(JSON.parse(runsOn[2]), ["self-hosted", "Linux", "X64", "fennec-ci"]);
  assert.deepEqual(JSON.parse(runsOn[3]), ["blacksmith-4vcpu-ubuntu-2404"]);
});

test("only the Fennec runner calls fennec-terminal build-exec", () => {
  const code = check.split("\n").filter((line) => !line.trim().startsWith("#")).join("\n");
  assert.doesNotMatch(code, /runner\.environment/);
  const step = check.match(/- name: Linux checks\n\s+run: \|\n((?:\s{10}.*\n?)+)/);
  assert.ok(step, "Linux checks step not found");
  const lines = step[1].split("\n").map((line) => line.trim()).filter(Boolean);
  assert.deepEqual(lines, [
    'if [ "$FENNEC_CI_BUILD_EXEC" = true ]; then',
    "fennec-terminal build-exec --platform linux --wait 10m -- sh scripts/check-linux.sh",
    "else",
    "sh scripts/check-linux.sh",
    "fi",
  ]);

  for (const ref of ["refs/heads/main", "refs/heads/ci/fen793-6a35ba5d"]) {
    for (const event of ["push", "pull_request", "workflow_dispatch"]) {
      for (const linuxRunner of ["enabled", ""]) {
        const context = { ref, event, linuxRunner };
        const fennecRunner = evaluate(runsOn[1], context);
        const buildExec = evaluate(buildExecEnv[1], context);
        assert.equal(buildExec, fennecRunner, JSON.stringify(context));
        assert.equal(
          fennecRunner,
          ref === "refs/heads/main" && event !== "pull_request" && linuxRunner === "enabled",
          JSON.stringify(context),
        );
      }
    }
  }
});
