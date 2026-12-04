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
// panel, under Needs input.
export const backgroundSessions = [
  { agent: "claude", session: "ivy-summit", title: "Approve the App Store release", state: "blocked" },
  { agent: "pi", session: "dune-hollow", title: "Choose a database for the sync service", state: "blocked" },
  { agent: "claude", session: "ash-harbor", title: "Ship the iOS build on the Mac mini", state: "working" },
  { agent: "agy", session: "fern-ridge", title: "Profile the release build on the Linux box", state: "working" },
  { agent: "opencode", session: "quartz-bay", title: "Package the Windows installer", state: "idle" },
  { agent: "codex", session: "willow-peak", title: "Triage overnight test failures", state: "idle" },
] as const;
export type PanelTab = "Agents" | "Sessions" | "Governance" | "Account";
export function sessionState(task: Task, time: number) { return time >= task.done ? "Idle" : time >= task.start + 2500 ? "Working" : "Idle"; }
export function sessionTitle(task: Task, time: number) { return time >= task.start + 2500 ? task.title : "Untitled session"; }
