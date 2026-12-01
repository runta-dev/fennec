import { ArrowDownUp, Cloud, Folder, Laptop, Network, Server, Terminal } from 'lucide-react';
import './workflow-architecture.css';

export default function WorkflowArchitecture() {
  return <figure className="workflow-architecture" aria-labelledby="architecture-title">
    <figcaption id="architecture-title">Same local workflow. Cloud-powered agents.</figcaption>
    <div className="architecture-layout">
      <section className="architecture-side" aria-labelledby="architecture-mac">
        <h4 id="architecture-mac"><Laptop/>Your Mac</h4>
        <div className="architecture-node"><Terminal/><div><strong>Codex · tmux · cmux · Herdr</strong><small>Your workflow stays the same</small></div></div>
        <div className="architecture-link"><ArrowDownUp/></div>
        <div className="architecture-node architecture-fennec"><img src="/fennec.svg" width="24" height="24" alt=""/><div><strong>Fennec</strong><small>Works seamlessly in the background</small></div></div>
        <div className="architecture-link"><ArrowDownUp/><span>Approved access</span></div>
        <div className="architecture-node"><Folder/><strong>Local files &amp; tools</strong></div>
      </section>
      <div className="architecture-handoff">
        <strong>Seamless cloud handoff</strong>
        <svg viewBox="0 0 120 16" preserveAspectRatio="none" aria-hidden="true"><path d="M2 8h116M8 2 2 8l6 6m104-12 6 6-6 6"/></svg>
        <span>Shared SSH connection</span>
      </div>
      <section className="architecture-side" aria-labelledby="architecture-cloud">
        <h4 id="architecture-cloud"><Cloud/>Cloud / Self-Hosted</h4>
        <div className="architecture-hosts">
          <div className="architecture-node"><Cloud/><div><strong>Runta Cloud</strong><small>24/7 · Dynamic scaling</small></div></div>
          <div className="architecture-node"><Server/><div><strong>Self-Hosted</strong><small>Your Linux server · You manage uptime &amp; capacity</small></div></div>
        </div>
        <div className="architecture-node architecture-sessions"><Terminal/><strong>Persistent agent sessions</strong></div>
        <div className="architecture-link"><ArrowDownUp/></div>
        <div className="architecture-node"><Network/><strong>Model APIs</strong></div>
      </section>
    </div>
  </figure>;
}
