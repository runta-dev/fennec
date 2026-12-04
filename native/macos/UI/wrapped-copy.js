// Generated from internal/wrapped/consent.go by TestCopyScriptMatches; do not edit.
window.WRAPPED_COPY = {
  "title": "Your Year with Agents",
  "subtitle": "Look back on how you worked with agents",
  "intro_line1": "Here's your year in numbers.",
  "intro_line2": "Only counts from your local history. Nothing uploaded, no model calls.",
  "details_closed": "▸ Details",
  "details_open": "▾ Details",
  "details": "Only stats are used to build your Year with Agents: how many sessions, messages and active days, plus tokens and model names where available. Your words are never kept or uploaded.",
  "sources": [
    {
      "name": "Claude Code",
      "paths": "~/.claude/{projects,transcripts}, $CLAUDE_CONFIG_DIR, ~/.local/fennec/native*/claude"
    },
    {
      "name": "Codex",
      "paths": "~/.codex/{sessions,archived_sessions}, ~/.local/fennec/native*/codex"
    },
    {
      "name": "Cursor",
      "paths": "~/Library/Application Support/Cursor/User/globalStorage/state.vscdb, ~/.cursor/chats, $CURSOR_CONFIG_DIR, ~/.local/fennec/native*/cursor"
    },
    {
      "name": "Grok CLI",
      "paths": "~/.grok/sessions, ~/.local/fennec/native*/grok"
    },
    {
      "name": "Grok Bot",
      "paths": "~/.grok/agent-host-daemon/sessions, ~/.local/fennec/native*/grok"
    },
    {
      "name": "Pi",
      "paths": "~/.pi/agent/sessions, ~/.local/fennec/native*/pi"
    },
    {
      "name": "Kimi Code",
      "paths": "~/.kimi-code/sessions, ~/.local/fennec/native*/kimi"
    },
    {
      "name": "Antigravity",
      "paths": "~/.gemini/antigravity-cli/brain"
    }
  ],
  "ask_label": "Ask up to 3 of your agents for a short note about you",
  "ask_sub": "Uses their own quota (a few thousand tokens).",
  "prompt_closed": "▸ See the prompt",
  "prompt_open": "▾ See the prompt",
  "ask_prompt": "You're writing a short note for this user's Year with Agents card, like signing a friend's greeting card.\nSay how it feels to work with them, in 1-2 warm sentences (at most 120 characters).\nKeep it general: no dates, numbers, project names, or code. Don't run tools or read files.\nPlain text, one line, no quotes or markdown. Say \"agent\", never \"AI\".",
  "open": "Open my Year with Agents",
  "later": "Not now",
  "ask": "Ask my agents",
  "generating": "Generating…",
  "success": "Your Year with Agents is ready — opened in your browser",
  "open_again": "Open again",
  "done": "Done",
  "regenerate": "Regenerate",
  "retry": "Retry",
  "show_log": "Show log",
  "fallback_hint": "Or run this in Terminal:",
  "fallback_command": "fen year",
  "loading_lines": {
    "ask": [
      "Asking your agents what they really think of you…",
      "{agent} is choosing its words carefully…"
    ],
    "collect": [
      "Tallying tokens. This may take a while, you were busy.",
      "Figuring out which agent you secretly like best…"
    ],
    "detect": [
      "Sniffing around for your agent history…",
      "Counting every \"just one more fix\"…"
    ],
    "render": [
      "Wrapping it up with a bow…",
      "Almost there, polishing the cards…"
    ]
  },
  "loading_steps": {
    "ask": "Asking agents",
    "collect": "Collecting history",
    "detect": "Finding history",
    "render": "Writing your Year with Agents"
  },
  "step_format": "Step {n}/{total} · {name}",
  "agent_token": "{agent}",
  "agent_fallback": "Your agent"
};
