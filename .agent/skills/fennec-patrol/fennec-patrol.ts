// fennec-patrol: on-demand new-user UX inspection for developing runta-dev/fennec (FEN-964).
// Self-contained: Bun + ssh only, no package dependencies or product imports.
import { mkdir, writeFile, rm, readFile } from "node:fs/promises";
import { homedir } from "node:os";
import { join } from "node:path";

const HOST = process.env.FENNEC_PATROL_HOST || "shiqis-jarvis";
const STATE = process.env.FENNEC_PATROL_STATE || join(homedir(), ".local/state/fennec-patrol");
const SSH = ["-o", "BatchMode=yes", "-o", "ConnectTimeout=15", "-o", "ServerAliveInterval=10", "-o", "ServerAliveCountMax=2", "--", HOST];

// Stable scene IDs (ledger values) in rotation order; titles are the inspection brief.
const SCENES: [string, string][] = [
  ["install-onboarding", "Fresh Mac: website download, installation, menu bar sign-in and onboarding"],
  ["first-project-request", "First project and first request in Fennec Desktop"],
  ["request-lifecycle", "Request lifecycle: dispatch, progress, review and Mark done"],
  ["forms-files", "Message forms, other input, paste and file drag-and-drop"],
  ["project-history", "Project switching and long channel history scrolling"],
  ["settings-language-appearance", "Settings, English/Chinese language and appearance"],
  ["routines-roadmap", "Routines and Roadmap"],
  ["usages-quotas", "Usages, subscriptions and quotas"],
  ["network-sleep-recovery", "Recovery after network interruption and sleep"],
  ["menubar-computers", "Menu bar Computers and cloud computer screen"],
  ["notifications-unread", "Notifications, sounds and unread state"],
  ["keyboard-navigation", "Keyboard navigation and shortcuts"],
];

const args = process.argv.slice(2);
const flag = (name: string) => { const i = args.indexOf("--" + name); return i < 0 ? "" : args[i + 1] || ""; };

async function ssh(command: string, input?: string): Promise<string> {
  const proc = Bun.spawn(["ssh", ...SSH, command], { stdin: input === undefined ? "ignore" : new Blob([input]), stdout: "pipe", stderr: "pipe" });
  const timer = setTimeout(() => proc.kill(), 60000);
  const [out, err, code] = await Promise.all([new Response(proc.stdout).text(), new Response(proc.stderr).text(), proc.exited]);
  clearTimeout(timer);
  if (code !== 0) throw Error(`ssh ${HOST} failed (exit ${code}): ${err.trim().split("\n").pop() || "no output"}`);
  return out;
}

function scene(id: string): [number, string] {
  const i = SCENES.findIndex(([key]) => key === id);
  if (i < 0) throw Error("Unknown scene " + JSON.stringify(id) + "; run `scenes` for the list");
  return [i, SCENES[i][1]];
}

// Latest ledger record per scene, read-only.
async function latest(): Promise<Map<string, any>> {
  const raw = await ssh("cat ~/.local/state/fennec-patrol/results.jsonl");
  const by = new Map<string, any>();
  for (const line of raw.split("\n")) {
    if (!line.trim()) continue;
    const r = JSON.parse(line);
    const prev = by.get(r.scene);
    if (!prev || Date.parse(r.completed_at) > Date.parse(prev.completed_at)) by.set(r.scene, r);
  }
  return by;
}

function brief(id: string, thread: string): string {
  const [index, title] = scene(id);
  const common = "Inspect on Jarvis only with a dedicated test account, an independent test machine and an independent cloud computer (never the user's MacBook, production cloud computer, routing owner identity or settings; keep ~/.config/fennec/test-mode or FENNEC_TEST_MODE=1 set). Integration alone is not account isolation. Never ask the user to approve a test login and never use a personal provider credential. Before authenticated coverage verify the expected test user ID, Integration environment and selected isolated-v1 runtime against the daily-e2e-inspection knowledge note. Read that note and scripts/qa/README.md first. Right after the VM boots, check egress from the guest with `curl -sS -m 15 -o /dev/null -w '%{http_code}' https://api.runta.xyz`; a timeout is an environment wait (release the slot, post progress, retry in a few minutes), never a blocked record. Use the latest stable release only (never install a development or batch build on fennec-patrol), record its version, and compare earlier findings for this scene.";
  const lane = index === 0
    ? ` Use a disposable VM for "${title}". Never use or reset fennec-patrol for installation or sign-out tests. If the device-code step is not approved, record login as skipped, do not request another code, and continue signed-out checks.`
    : ` For "${title}", acquire ~/.local/bin/fennec-test-slot with --slot vm --persistent and holder ${thread}. Open the app, then run the guest helper /usr/local/bin/fennec-patrol health /Applications/Fennec.app/Contents/MacOS/fen and record it with \`bun run fennec-patrol.ts record-auth <result>\` from this skill. Only healthy allows authenticated coverage; reauth_required is blocked coverage and only notify_owner:true permits asking the owner agent for one test-account recovery. Never start account.login or send a device code. unavailable means infrastructure trouble, not an expired login. Release the slot at the end, preserving disk and keychain. Never sign out, delete credentials, clone the authenticated VM, join Tailscale or touch real projects; use a clearly named QA project.`;
  const record = ` Finish by recording exactly one result with \`bun run fennec-patrol.ts record --file result.json\` (schema in scripts/qa/README.md), thread ${thread}, scene ${id}. Record the inspected version and the original outcome, not the outcome after fixing. Login, capacity or harness blockers without a live product defect are blocked; fixtures and code review never establish a pass. A live product defect is fail even if fixed in the same thread. If Jarvis is unreachable, keep the JSON in the thread and retry; never resolve with an unrecorded result.`;
  return common + lane + record;
}

async function recordAuth(status: string) {
  if (!["healthy", "reauth_required", "unavailable"].includes(status)) throw Error("record-auth takes healthy, reauth_required or unavailable");
  await mkdir(STATE, { recursive: true, mode: 0o700 });
  const marker = join(STATE, "reauth-needed");
  let notify = false;
  if (status === "reauth_required") {
    try { await writeFile(marker, new Date().toISOString(), { flag: "wx", mode: 0o600 }); notify = true; }
    catch (error: any) { if (error.code !== "EEXIST") throw error; }
  } else if (status === "healthy") {
    await rm(marker, { force: true });
  }
  return { health: status, notify_owner: notify };
}

async function record(path: string) {
  if (!path) throw Error("record needs --file result.json");
  const text = (await readFile(path, "utf8")).trim();
  const r = JSON.parse(text);
  if (text.includes("\n")) throw Error("result must be one JSON line");
  scene(r.scene);
  if (!/^FEN-\d+$/.test(r.thread || "")) throw Error("thread must look like FEN-123");
  if (!["pass", "fail", "blocked"].includes(r.result)) throw Error("result must be pass, fail or blocked");
  return JSON.parse(await ssh("~/.local/bin/fennec-patrol-record", text + "\n"));
}

async function main() {
  const command = args[0] || "help";
  if (command === "scenes") return SCENES.map(([id, title]) => ({ id, title }));
  if (command === "plan") {
    // Stalest first: scenes never recorded, then oldest latest record.
    const by = await latest();
    return SCENES.map(([id, title]) => {
      const r = by.get(id);
      return { id, title, last: r ? { thread: r.thread, completed_at: r.completed_at, result: r.result, version: r.version, backfilled: !!r.backfilled } : null };
    }).sort((a, b) => (a.last ? Date.parse(a.last.completed_at) : 0) - (b.last ? Date.parse(b.last.completed_at) : 0));
  }
  if (command === "brief") return { scene: args[1], brief: brief(args[1], flag("thread") || "FEN-<this request>") };
  if (command === "rate") return JSON.parse(await ssh("~/.local/bin/fennec-patrol-pass-rate"));
  if (command === "record-auth") return recordAuth(args[1]);
  if (command === "record") return record(flag("file"));
  throw Error("Commands: scenes | plan | brief <scene> --thread FEN-n | rate | record-auth <health> | record --file result.json");
}

main().then(value => console.log(JSON.stringify(value, null, 2))).catch(error => { console.error("fennec-patrol: " + error.message); process.exit(1); });
