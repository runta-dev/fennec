import { ArrowLeftRight, Cloud, Code2, Hammer, Laptop, Server, TestTube2 } from 'lucide-react';
import './workflow-architecture.css';

export default function WorkflowArchitecture() {
  return (
    <figure className="workflow-architecture" aria-label="Your devices run code, builds and tests. The cloud computer hosts agent sessions.">
      <div className="workload-layout">
        <section className="workload-panel">
          <span className="workload-eyebrow">Your devices</span>
          <h3>Workload runs here.</h3>
          <div className="workload-jobs">
            <span><Code2 aria-hidden="true"/>Code</span>
            <span><Hammer aria-hidden="true"/>Build</span>
            <span><TestTube2 aria-hidden="true"/>Test</span>
          </div>
          <div className="workload-machines">
            <span><Laptop aria-hidden="true"/>Your laptop</span>
            <span><Server aria-hidden="true"/>Your Mac mini</span>
            <span><Server aria-hidden="true"/>Your spare machine</span>
          </div>
        </section>
        <div className="workload-connection" aria-hidden="true"><ArrowLeftRight/></div>
        <section className="workload-panel">
          <span className="workload-eyebrow"><Cloud aria-hidden="true"/>Cloud computer</span>
          <h3>Agent sessions live here.</h3>
          <div className="workload-host"><img src="/fennec.svg" width="24" height="24" alt=""/><strong>Fennec</strong><span>24/7</span></div>
          <div className="workload-agents">
            <span><img src="/icons/codex-color.svg" width="18" height="18" alt=""/>Codex</span>
            <span><img src="/icons/claudecode-color.svg" width="18" height="18" alt=""/>Claude Code</span>
            <span><img src="/icons/antigravity.svg" width="18" height="18" alt=""/>Antigravity</span>
          </div>
        </section>
      </div>
    </figure>
  );
}
