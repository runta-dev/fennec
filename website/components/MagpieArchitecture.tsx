import './magpie-architecture.css';

function MagpieMark() {
  return (
    <svg className="magpie-bird" viewBox="0 0 28 24" fill="none" aria-hidden="true">
      <path d="M5.5 5.5c3.2 1.2 6.1 3.7 8 6.4 1.2-2.2 3.1-3.9 5.5-4.3l2.9-.5-2 1.9c.7 1.3.7 3-.3 4.7-1.6 2.7-5 4.4-8.8 4.4-2.5 0-4.9-.8-6.8-2.2l4.4-.9C6.1 13.6 4.7 10.6 5.5 5.5Z" fill="currentColor"/>
      <path d="M3 16.5l5.4-1.2-2.2 3.4L3 16.5Z" fill="currentColor" opacity="0.65"/>
      <circle cx="17.8" cy="9.6" r="0.9" fill="#141519"/>
    </svg>
  );
}

function DeepSeekIcon() {
  return (
    <svg className="provider-icon" viewBox="0 0 18 18" fill="none" aria-hidden="true">
      <path d="M14.7 8.4c-.6-2.5-2.8-4.2-5.4-4.2-2.9 0-5.3 2.2-5.5 5.1-.1 1.4.4 2.8 1.4 3.8 1 1 2.4 1.5 3.9 1.5 2.7 0 5-1.7 5.7-4.3.2-.6.1-1.3-.1-1.9Z" fill="#4D6BFE" fillOpacity="0.16" stroke="#4D6BFE" strokeWidth="1.35"/>
      <path d="M5.7 9.6c1.1-1.3 2.8-1.9 4.7-1.4 1.2.3 2.1 1 2.7 1.9" stroke="#4D6BFE" strokeWidth="1.35" strokeLinecap="round"/>
      <circle cx="11.2" cy="7.4" r="0.9" fill="#4D6BFE"/>
    </svg>
  );
}

function GlmIcon() {
  return (
    <svg className="provider-icon" viewBox="0 0 18 18" fill="none" aria-hidden="true">
      <circle cx="9" cy="4" r="1.25" fill="#3B6CF7"/>
      <circle cx="13.2" cy="6.4" r="1.25" fill="#3B6CF7"/>
      <circle cx="13.2" cy="11.6" r="1.25" fill="#3B6CF7"/>
      <circle cx="9" cy="14" r="1.25" fill="#3B6CF7"/>
      <circle cx="4.8" cy="11.6" r="1.25" fill="#3B6CF7"/>
      <circle cx="4.8" cy="6.4" r="1.25" fill="#3B6CF7"/>
      <circle cx="9" cy="9" r="1.5" fill="#3B6CF7"/>
    </svg>
  );
}

function OpenRouterIcon() {
  return (
    <svg className="provider-icon" viewBox="0 0 18 18" fill="none" aria-hidden="true">
      <rect x="2.5" y="4.2" width="13" height="9.6" rx="4.8" stroke="currentColor" strokeWidth="1.6"/>
      <circle cx="6.8" cy="9" r="1.6" fill="currentColor"/>
      <path d="M10.4 7.2 12.6 9l-2.2 1.8" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round"/>
    </svg>
  );
}

function CopilotIcon() {
  return (
    <svg className="provider-icon" viewBox="0 0 18 18" fill="none" aria-hidden="true">
      <path d="M4.2 10.6V8.5A4.8 4.8 0 0 1 9 3.7a4.8 4.8 0 0 1 4.8 4.8v2.1" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round"/>
      <rect x="2.5" y="8.2" width="13" height="5.6" rx="2.8" fill="currentColor" fillOpacity="0.1" stroke="currentColor" strokeWidth="1.4"/>
      <circle cx="6.8" cy="11" r="1.1" fill="currentColor"/>
      <circle cx="11.2" cy="11" r="1.1" fill="currentColor"/>
    </svg>
  );
}

function GeminiStarIcon() {
  return (
    <svg className="provider-icon" viewBox="0 0 18 18" fill="none" aria-hidden="true">
      <defs>
        <linearGradient id="magpie-gemini-grad" x1="2" y1="2" x2="16" y2="16" gradientUnits="userSpaceOnUse">
          <stop stopColor="#4285F4"/>
          <stop offset="0.5" stopColor="#9B72CB"/>
          <stop offset="1" stopColor="#D96570"/>
        </linearGradient>
      </defs>
      <path d="M9 1.8c.5 4.2 2.9 6.6 7.2 7.2-4.3.6-6.7 3-7.2 7.2-.5-4.2-2.9-6.6-7.2-7.2 4.3-.6 6.7-3 7.2-7.2Z" fill="url(#magpie-gemini-grad)"/>
    </svg>
  );
}

function OllamaIcon() {
  return (
    <svg className="provider-icon" viewBox="0 0 18 18" fill="none" aria-hidden="true">
      <path d="M5.5 7.2V4.5c0-.8.9-1.2 1.5-.6l1.1 1.2h1.8l1.1-1.2c.6-.6 1.5-.2 1.5.6v2.7c1 .7 1.6 1.8 1.6 3.1 0 2.3-2.2 4-5.1 4s-5.1-1.7-5.1-4c0-1.3.6-2.4 1.6-3.1Z" stroke="currentColor" strokeWidth="1.35" strokeLinejoin="round"/>
      <circle cx="7.2" cy="9.7" r="0.85" fill="currentColor"/>
      <circle cx="10.8" cy="9.7" r="0.85" fill="currentColor"/>
    </svg>
  );
}

function LmStudioIcon() {
  return (
    <svg className="provider-icon" viewBox="0 0 18 18" fill="none" aria-hidden="true">
      <path d="M3 5.2h7.5M5.5 8h9.5M3.5 10.8h8.5M6.5 13.6h7.5" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round"/>
    </svg>
  );
}

const leftPaths = [
  "M0 24 C 38 24, 38 144, 76 144",
  "M0 84 C 38 84, 38 144, 76 144",
  "M0 144 L 76 144",
  "M0 204 C 38 204, 38 144, 76 144",
  "M0 264 C 38 264, 38 144, 76 144",
];

const rightPaths = [
  "M0 144 C 38 144, 38 42, 76 42",
  "M0 144 L 76 144",
  "M0 144 C 38 144, 38 246, 76 246",
];

export default function MagpieArchitecture() {
  return (
    <figure className="magpie-architecture" aria-label="Optional model routing with Magpie connecting your agents to your providers">
      <div className="magpie-grid">
        <div className="magpie-col magpie-col-agents">
          <div className="magpie-col-label">YOUR AGENTS</div>
          <div className="magpie-agents-stack">
            <div className="magpie-agent-card"><img src="/icons/claudecode-color.svg" width="18" height="18" alt=""/><strong>Claude Code</strong><i className="magpie-dot magpie-dot-right" style={{ animationDelay: '0s' }} aria-hidden="true"/></div>
            <div className="magpie-agent-card"><img src="/icons/codex-color.svg" width="18" height="18" alt=""/><strong>Codex</strong><i className="magpie-dot magpie-dot-right" style={{ animationDelay: '0.65s' }} aria-hidden="true"/></div>
            <div className="magpie-agent-card"><img src="/icons/geminicli-color.svg" width="18" height="18" alt=""/><strong>Gemini CLI</strong><i className="magpie-dot magpie-dot-right" style={{ animationDelay: '1.3s' }} aria-hidden="true"/></div>
            <div className="magpie-agent-card"><img src="/icons/opencode.svg" width="18" height="18" alt=""/><strong>OpenCode</strong><i className="magpie-dot magpie-dot-right" style={{ animationDelay: '1.95s' }} aria-hidden="true"/></div>
            <div className="magpie-agent-card magpie-agent-more">
              <span>+ 40 more</span>
              <div className="magpie-more-icons" aria-hidden="true">
                <img src="/icons/cursor.svg" width="14" height="14" alt=""/>
                <img src="/icons/pi.svg" width="14" height="14" alt=""/>
                <img src="/icons/kimi-color.svg" width="14" height="14" alt=""/>
                <img src="/icons/xai.svg" width="14" height="14" alt=""/>
              </div>
              <i className="magpie-dot magpie-dot-right" style={{ animationDelay: '2.6s' }} aria-hidden="true"/>
            </div>
          </div>
        </div>

        <div className="magpie-wires" aria-hidden="true">
          <svg viewBox="0 0 76 288" preserveAspectRatio="none">
            {leftPaths.map((d, i) => <path key={"base-l-" + i} className="magpie-wire-base" d={d}/>)}
            {leftPaths.map((d, i) => (
              <path
                key={"beam-l-" + i}
                className="magpie-wire-beam"
                d={d}
                pathLength={100}
                style={{ animationDelay: `${i * 0.65}s` }}
              />
            ))}
          </svg>
        </div>

        <div className="magpie-hub-col">
          <div className="magpie-hub">
            <div className="magpie-hub-head">
              <div className="magpie-hub-brand"><MagpieMark/><strong>magpie</strong></div>
              <code className="magpie-addr"><i className="magpie-live-dot" aria-hidden="true"/>127.0.0.1:3425</code>
            </div>
            <ol className="magpie-hub-layers">
              <span className="magpie-spine-pulse" aria-hidden="true"/>
              <li>
                <span className="magpie-node-ring" aria-hidden="true"/>
                <div>
                  <strong>Gateway</strong>
                  <div className="magpie-chips">
                    <span>Chat</span>
                    <span>Responses</span>
                    <span>Messages</span>
                    <span>Gemini</span>
                  </div>
                </div>
              </li>
              <li>
                <span className="magpie-node-ring" aria-hidden="true"/>
                <div>
                  <strong>Routing groups</strong>
                  <p>fail-over · smart · pace</p>
                </div>
              </li>
              <li>
                <span className="magpie-node-ring" aria-hidden="true"/>
                <div>
                  <strong>Plugins &amp; middleware</strong>
                  <p>OpenCode plugins · request hooks</p>
                </div>
              </li>
            </ol>
          </div>
        </div>

        <div className="magpie-wires" aria-hidden="true">
          <svg viewBox="0 0 76 288" preserveAspectRatio="none">
            {rightPaths.map((d, i) => <path key={"base-r-" + i} className="magpie-wire-base" d={d}/>)}
            {rightPaths.map((d, i) => (
              <path
                key={"beam-r-" + i}
                className="magpie-wire-beam magpie-wire-beam-out"
                d={d}
                pathLength={100}
                style={{ animationDelay: `${0.55 + i * 0.95}s` }}
              />
            ))}
          </svg>
        </div>

        <div className="magpie-col magpie-col-providers">
          <div className="magpie-col-label">YOUR PROVIDERS</div>
          <div className="magpie-providers-stack">
            <div className="magpie-provider-card">
              <i className="magpie-dot magpie-dot-left" style={{ animationDelay: '1.15s' }} aria-hidden="true"/>
              <strong>API keys</strong>
              <ul className="magpie-provider-list">
                <li><DeepSeekIcon/>DeepSeek</li>
                <li><img src="/icons/kimi-color.svg" width="15" height="15" alt=""/>Kimi</li>
                <li><GlmIcon/>GLM</li>
                <li><OpenRouterIcon/>OpenRouter</li>
              </ul>
            </div>
            <div className="magpie-provider-card">
              <i className="magpie-dot magpie-dot-left" style={{ animationDelay: '2.1s' }} aria-hidden="true"/>
              <strong>Subscriptions</strong>
              <ul className="magpie-provider-list">
                <li><img src="/icons/claude-color.svg" width="15" height="15" alt=""/>Claude</li>
                <li><img src="/icons/chatgpt.svg" width="15" height="15" alt=""/>ChatGPT</li>
                <li><CopilotIcon/>Copilot</li>
                <li className="magpie-provider-featured"><GeminiStarIcon/>Gemini Neon</li>
              </ul>
            </div>
            <div className="magpie-provider-card">
              <i className="magpie-dot magpie-dot-left" style={{ animationDelay: '3.05s' }} aria-hidden="true"/>
              <strong>Local models</strong>
              <ul className="magpie-provider-list">
                <li><OllamaIcon/>Ollama</li>
                <li><LmStudioIcon/>LM Studio</li>
              </ul>
            </div>
          </div>
        </div>
      </div>
    </figure>
  );
}
