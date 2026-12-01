import { Bot, Brain, Cloud, Folder, Laptop, Server, Terminal } from 'lucide-react';
import './workflow-architecture.css';

function VerticalConnector({ label }: { label?: string }) {
  return (
    <div className="architecture-link" aria-hidden="true">
      <svg className="architecture-v-arrow" viewBox="0 0 14 34" fill="none">
        <path d="M7 2v30M3 6l4-4 4 4M3 28l4 4 4-4" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round"/>
      </svg>
      {label && <span>{label}</span>}
    </div>
  );
}

export default function WorkflowArchitecture() {
  return (
    <figure className="workflow-architecture" aria-labelledby="architecture-title">
      <figcaption id="architecture-title">Same local workflow. Cloud-powered agents.</figcaption>
      <div className="architecture-layout">
        <section className="architecture-side" aria-labelledby="architecture-mac">
          <h4 id="architecture-mac"><Laptop/>Your Mac</h4>
          <div className="architecture-box">
            <Terminal/>
            <div>
              <strong>Codex · tmux · cmux · Herdr</strong>
              <small>Your workflow stays the same</small>
            </div>
          </div>
          <VerticalConnector/>
          <div className="architecture-box architecture-fennec">
            <img src="/fennec.svg" width="26" height="26" alt=""/>
            <div>
              <strong>Fennec</strong>
              <small>Works seamlessly in the background</small>
            </div>
          </div>
          <VerticalConnector label="Approved access"/>
          <div className="architecture-box">
            <Folder/>
            <strong>Local files &amp; tools</strong>
          </div>
        </section>

        <div className="architecture-handoff">
          <strong>Seamless cloud handoff</strong>
          <svg viewBox="0 0 132 16" preserveAspectRatio="none" aria-hidden="true">
            <path d="M2 8h128M8 2.5 2 8l6 5.5m116-11L130 8l-6 5.5" strokeLinecap="round" strokeLinejoin="round"/>
          </svg>
          <span>Shared SSH connection</span>
        </div>

        <section className="architecture-side" aria-labelledby="architecture-cloud">
          <h4 id="architecture-cloud"><Cloud/>Cloud / Self-Hosted</h4>
          <div className="architecture-hosts">
            <div className="architecture-host">
              <Cloud/>
              <div>
                <strong>Runta Cloud</strong>
                <small className="architecture-highlight">24/7 · Dynamic scaling</small>
              </div>
            </div>
            <div className="architecture-host">
              <Server/>
              <div>
                <strong>Self-Hosted</strong>
                <small>Your Linux server · You manage uptime &amp; capacity</small>
              </div>
            </div>
          </div>
          <div className="architecture-box">
            <Bot/>
            <strong>Persistent agent sessions</strong>
          </div>
          <VerticalConnector/>
          <div className="architecture-box">
            <Brain/>
            <strong>Model APIs</strong>
          </div>
        </section>
      </div>
    </figure>
  );
}
