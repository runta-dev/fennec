'use client';

import { useState } from 'react';
import { Check, Copy } from 'lucide-react';

export const AGENT_SETUP_PROMPT = `Install and sign in to Fennec (\`fen\` CLI):
1. If \`fen\` is not in PATH, install it: \`curl -fsSL https://runfennec.com/install.sh | sh && export PATH="$HOME/.local/bin:$PATH"\` (Linux or macOS, amd64 or arm64; needs no Go or sudo).
2. Run \`fen login\` (it auto-starts the local daemon and outputs JSON with \`verification_url\` and \`user_code\`).
3. Send me the \`verification_url\` and \`user_code\` so I can approve sign-in in my browser. Never print tokens or credentials.
4. After I approve, run \`fen status\`, \`fen projects\`, and \`fen threads <project-id>\` to confirm access.
5. Create work: \`fen session create --project <project-id> --title "Task title" --body - --json\` with the requirement on stdin; optionally add \`--agent codex\`. Keep the returned \`number\`.
6. Follow up: \`fen session steer --project <project-id> --number <number> --body - --json\` with additional instructions on stdin. Read \`fen session status --project <project-id> --number <number> --json\` for state, messages, reports and waiting questions; use \`output\` for current terminal output.
7. Answer a waiting question with \`fen session answer --project <project-id> --number <number> --question <question-id> --text - --json\`. Use \`--picks '[[0]]'\` for zero-based choices, or \`--allow\` / \`--deny\` for a permission prompt, only within my authorization.
8. Use \`fen session stop|retry|done --project <project-id> --number <number> --json\` to stop, retry or mark finished work done. Poll status after stopping. Run \`fen session --help\` for details. Errors go to stderr: exit 2 invalid input, 3 sign-in required, 4 not found, 5 unavailable/timeout, 6 conflict, 1 other failure. After a timeout, inspect status before retrying a mutation to avoid duplicate work.`;

export default function AgentPrompt() {
  const [copied, setCopied] = useState(false);

  async function handleCopy() {
    try {
      await navigator.clipboard.writeText(AGENT_SETUP_PROMPT);
    } catch {
      const textarea = document.createElement('textarea');
      textarea.value = AGENT_SETUP_PROMPT;
      textarea.setAttribute('readonly', '');
      textarea.style.position = 'fixed';
      textarea.style.opacity = '0';
      document.body.appendChild(textarea);
      textarea.select();
      document.execCommand('copy');
      document.body.removeChild(textarea);
    }
    setCopied(true);
    window.setTimeout(() => setCopied(false), 2000);
  }

  return (
    <div className="agent-prompt-card">
      <div className="agent-prompt-bar">
        <span className="agent-prompt-title">
          <span className="agent-icon-stack agent-icon-stack-sm" aria-hidden="true">
            <span className="agent-icon-badge agent-icon-muse"><img src="/icons/muse.svg" width="16" height="16" alt=""/></span>
            <span className="agent-icon-badge agent-icon-grok"><img src="/icons/grok-bot.svg" width="16" height="16" alt=""/></span>
            <span className="agent-icon-badge agent-icon-openai"><img src="/icons/chatgpt.svg" width="11" height="11" alt=""/></span>
          </span>
          Connect your agent
        </span>
        <button type="button" className="agent-copy-btn" onClick={handleCopy} aria-label="Copy prompt">
          {copied ? <><Check size={14}/>Copied</> : <><Copy size={14}/>Copy prompt</>}
        </button>
      </div>
      <pre className="agent-prompt-body"><code>{AGENT_SETUP_PROMPT}</code></pre>
      <span className="sr-only" aria-live="polite">{copied ? 'Prompt copied to clipboard.' : ''}</span>
    </div>
  );
}
