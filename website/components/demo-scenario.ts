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
// panel, under Needs input. Each one is answered during the walkthrough: its
// reply shows on the row for replyLead ms before answer.at, then the session
// moves to Working under its next title and flashes for resumeFlash ms
// (website/demo/native-viewport.css draws both).
type BackgroundSession = {
  agent: string; session: string; title: string; state: "blocked" | "working" | "idle";
  answer?: { at: number; reply: string; title: string };
};
export const backgroundSessions: BackgroundSession[] = [
  { agent: "claude", session: "ivy-summit", title: "Approve the App Store release", state: "blocked", answer: { at: 10000, reply: "Approved", title: "Submit the release to the App Store" } },
  { agent: "pi", session: "dune-hollow", title: "Choose a database for the sync service", state: "blocked", answer: { at: 30000, reply: "Use Postgres", title: "Set up Postgres for the sync service" } },
  { agent: "claude", session: "ash-harbor", title: "Ship the iOS build on the Mac mini", state: "working" },
  { agent: "agy", session: "fern-ridge", title: "Profile the release build on the Linux box", state: "working" },
  { agent: "opencode", session: "quartz-bay", title: "Package the Windows installer", state: "idle" },
  { agent: "codex", session: "willow-peak", title: "Triage overnight test failures", state: "idle" },
];
export const replyLead = 1800, resumeFlash = 2600;
// A background session as it stands at this point of the walkthrough; mark is
// "answering" while your reply shows and "resumed" just after it moves on.
export function backgroundState(s: BackgroundSession, time: number) {
  const a = s.answer;
  if (!a || time < a.at - replyLead) return { state: s.state, title: s.title, mark: "", reply: "" };
  if (time < a.at) return { state: s.state, title: s.title, mark: "answering", reply: a.reply };
  return { state: "working" as const, title: a.title, mark: time < a.at + resumeFlash ? "resumed" : "", reply: "" };
}
export type PanelTab = "Agents" | "Sessions" | "Governance" | "Account";
export function sessionState(task: Task, time: number) { return time >= task.done ? "Idle" : time >= task.start + 2500 ? "Working" : "Idle"; }
export function sessionTitle(task: Task, time: number) { return time >= task.start + 2500 ? task.title : "Untitled session"; }
