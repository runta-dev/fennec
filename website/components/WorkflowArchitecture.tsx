import { Bot, Brain, Cloud, Folder, Laptop, Server } from 'lucide-react';
import './workflow-architecture.css';

function VerticalConnector({ label, delay = '0s' }: { label?: string; delay?: string }) {
  return (
    <div className="architecture-link" aria-hidden="true">
      <svg className="architecture-v-arrow" viewBox="0 0 14 34" fill="none">
        <path d="M7 2v30M3 6l4-4 4 4M3 28l4 4 4-4" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round"/>
        <circle className="architecture-v-pulse" cx="7" cy="17" r="2.2" style={{ animationDelay: delay }}/>
      </svg>
      {label && <span>{label}</span>}
    </div>
  );
}

export default function WorkflowArchitecture() {
  return (
    <figure className="workflow-architecture" aria-label="Same local workflow, cloud-powered agents">
      <div className="architecture-layout">
        <section className="architecture-side" aria-labelledby="architecture-mac">
          <h4 id="architecture-mac"><Laptop/>Your Laptop</h4>
          <div className="architecture-box architecture-tools-box">
            <div className="architecture-tools">
              <span><img src="/icons/codex-color.svg" width="14" height="14" alt=""/>Codex</span>
              <i className="architecture-sep" aria-hidden="true">·</i>
              <span><img src="/icons/tmux.svg" width="13" height="13" alt=""/>tmux</span>
              <i className="architecture-sep" aria-hidden="true">·</i>
              <span><img src="/icons/cmux.png" width="14" height="14" alt=""/>cmux</span>
              <i className="architecture-sep" aria-hidden="true">·</i>
              <span><img src="/icons/herdr.png" width="14" height="14" alt=""/>Herdr</span>
              <i className="architecture-sep" aria-hidden="true">·</i>
              <span><img src="/icons/rex.png" width="14" height="14" alt=""/>Rex</span>
            </div>
            <small>Your workflow stays the same</small>
          </div>
          <VerticalConnector delay="0s"/>
          <div className="architecture-box architecture-fennec">
            <img src="/fennec.svg" width="26" height="26" alt=""/>
            <div>
              <strong>Fennec</strong>
              <small>Works seamlessly in the background</small>
            </div>
          </div>
          <VerticalConnector label="Approved access" delay="0.9s"/>
          <div className="architecture-box">
            <Folder/>
            <strong>Local files &amp; tools</strong>
          </div>
        </section>

        <div className="architecture-handoff">
          <strong>Seamless cloud handoff</strong>
          <svg className="architecture-h-arrow" viewBox="0 0 132 18" fill="none" aria-hidden="true">
            <path d="M4 9h124M9.5 3.5 4 9l5.5 5.5m113-11L128 9l-5.5 5.5" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round"/>
            <line className="architecture-h-stream" x1="12" y1="9" x2="120" y2="9"/>
            <circle className="architecture-h-bead fwd" cx="14" cy="9" r="2.6"/>
            <circle className="architecture-h-bead rev" cx="118" cy="9" r="2.4"/>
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
                <small className="architecture-highlight">
                  24/7 · Dynamic scaling
                  <span className="architecture-scale-bars" aria-hidden="true"><i/><i/><i/></span>
                </small>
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
          <VerticalConnector delay="1.6s"/>
          <div className="architecture-box">
            <Brain/>
            <strong>Model APIs</strong>
          </div>
        </section>
      </div>
    </figure>
  );
}
