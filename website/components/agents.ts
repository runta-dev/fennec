// Keep aligned with cloud-capable entries in internal/agent/catalog.go.
export type AgentItem = {
  name: string;
  cmd: string;
  icon: string;
  badge?: string;
};

export const agents: AgentItem[] = [
  { name: 'Codex', cmd: 'codex', icon: 'codex-color.svg' },
  { name: 'Claude Code', cmd: 'claude', icon: 'claudecode-color.svg' },
  { name: 'Antigravity', cmd: 'agy', icon: 'antigravity.svg', badge: 'Gemini Neon' },
  { name: 'Pi', cmd: 'pi', icon: 'pi.svg' },
  { name: 'Kimi Code', cmd: 'kimi', icon: 'kimi-color.svg' },
  { name: 'Cursor CLI', cmd: 'cursor-agent', icon: 'cursor.svg' },
  { name: 'Grok Build', cmd: 'grok', icon: 'xai.svg' },
  { name: 'OpenCode', cmd: 'opencode', icon: 'opencode.svg' },
];
