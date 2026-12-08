// Timing and native-panel fixtures accompanying real PTY excerpts.
export const pickerStart = 52000;
export const pickerDuration = 5000;
export const duration = 66000;
export const tasks = [
  { name: "Codex", command: "codex", icon: "codex-color.svg", session: "maple-river", start: 0, done: 18000, title: "Fix webhook deliveries on my Mac" },
  { name: "Claude Code", command: "claude", icon: "claudecode-color.svg", session: "cedar-moon", start: 18000, done: 36000, title: "Review authorization on my Mac" },
  { name: "Pi", command: "pi", icon: "pi.svg", session: "birch-lake", start: 36000, done: 52000, title: "Run retry tests on my Mac" },
] as const;
export type Task = (typeof tasks)[number];
// Sessions already running in the cloud when the demo starts, shown in the
// native panel beside the recorded tasks. The Mac mini and Linux box entries
// match the worker computers in demo/native-bridge.js (their "in use" lines).
// "blocked" sessions are waiting on you and show at the top of the native
// panel, under Needs input. Each one is answered in its own beat (below): the
// reply shows on the row, then the session moves to Working under its next
// title and flashes (website/demo/native-viewport.css draws both).
type BackgroundSession = {
  agent: string; session: string; title: string; state: "blocked" | "working" | "idle";
  answer?: { reply: string; title: string };
};
export const backgroundSessions: BackgroundSession[] = [
  { agent: "claude", session: "ivy-summit", title: "Approve the App Store release", state: "blocked", answer: { reply: "Approved", title: "Submit the release to the App Store" } },
  { agent: "pi", session: "dune-hollow", title: "Choose a database for the sync service", state: "blocked", answer: { reply: "Use Postgres", title: "Set up Postgres for the sync service" } },
  { agent: "claude", session: "ash-harbor", title: "Ship the iOS build on the Mac mini", state: "working" },
  { agent: "agy", session: "fern-ridge", title: "Profile the release build on the Linux box", state: "working" },
  { agent: "opencode", session: "quartz-bay", title: "Package the Windows installer", state: "idle" },
  { agent: "codex", session: "willow-peak", title: "Triage overnight test failures", state: "idle" },
];
// Only one side of the demo moves at a time. Script time (the terminal
// recordings, tasks and panel tabs above) stops for each beat while the panel
// answers one waiting session, then carries on. A beat starts at script time
// `at`, at the end of a task, and lasts `length` ms of the demo clock.
export const beats = [
  { at: 17950, length: 3600, session: "ivy-summit" },
  { at: 35950, length: 3600, session: "dune-hollow" },
];
export const totalDuration = duration + beats.reduce((sum, b) => sum + b.length, 0);
// The demo-clock time at which beat i starts.
function beatStart(i: number) { return beats[i].at + beats.slice(0, i).reduce((sum, b) => sum + b.length, 0); }
// Script time for a demo-clock time: the clock minus the beats it has passed.
export function scriptTime(clock: number) {
  return beats.reduce((t, _, i) => t - Math.min(Math.max(clock - beatStart(i), 0), beats[i].length), clock);
}
// The demo-clock time at which script time reaches `script` (after any beat
// that starts there).
export function clockTime(script: number) {
  return script + beats.filter(b => script >= b.at).reduce((sum, b) => sum + b.length, 0);
}
// Within a beat: the reply shows from replyAt to resumeAt ms, then the session
// is Working and flashes until the beat ends.
const replyAt = 400, resumeAt = 1900;
// A background session at this demo-clock time; mark is "answering" while
// your reply shows and "resumed" while it flashes after moving on.
export function backgroundState(s: BackgroundSession, clock: number) {
  const a = s.answer, i = beats.findIndex(b => b.session === s.session);
  const into = i < 0 ? -1 : clock - beatStart(i);
  if (!a || into < replyAt) return { state: s.state, title: s.title, mark: "", reply: "" };
  if (into < resumeAt) return { state: s.state, title: s.title, mark: "answering", reply: a.reply };
  return { state: "working" as const, title: a.title, mark: into < beats[i].length ? "resumed" : "", reply: "" };
}
export type PanelTab = "Agents" | "Sessions" | "Governance" | "Account";
export function sessionState(task: Task, time: number) { return time >= task.done ? "Idle" : time >= task.start + 2500 ? "Working" : "Idle"; }
export function sessionTitle(task: Task, time: number) { return time >= task.start + 2500 ? task.title : "Untitled session"; }
