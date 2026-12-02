'use client';

import { useState } from 'react';
import { Check, Copy } from 'lucide-react';

export const AGENT_SETUP_PROMPT = `Install and sign in to Fennec (\`fen\` CLI):
1. If \`fen\` is not in PATH, install the prebuilt binary: \`curl -fsSL https://fennec.runta.com/install-fen.sh | sh && export PATH="$HOME/.local/bin:$PATH"\` (selects the release binary for your OS/arch and falls back to \`go build\` from https://github.com/runta-dev/fennec if needed).
2. Run \`fen login\` (it auto-starts the local daemon and outputs JSON with \`verification_url\` and \`user_code\`).
3. Send me the \`verification_url\` and \`user_code\` so I can approve sign-in in my browser. Never print tokens or credentials.
4. After I approve, run \`fen status\`, \`fen projects\`, and \`fen threads <project-id>\` to confirm access.`;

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
        <span className="agent-prompt-title"><img src="/icons/grok-bot.svg" width="18" height="18" alt=""/>Prompt for Grok Bot &amp; CLI agents</span>
        <button type="button" className="agent-copy-btn" onClick={handleCopy} aria-label="Copy prompt">
          {copied ? <><Check size={14}/>Copied</> : <><Copy size={14}/>Copy prompt</>}
        </button>
      </div>
      <pre className="agent-prompt-body"><code>{AGENT_SETUP_PROMPT}</code></pre>
      <span className="sr-only" aria-live="polite">{copied ? 'Prompt copied to clipboard.' : ''}</span>
    </div>
  );
}
