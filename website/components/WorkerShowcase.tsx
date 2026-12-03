import { Cloud, Laptop, Monitor, Server } from 'lucide-react';
import './worker-showcase.css';

// "Idle machines become agent computers": the cloud computer at the top
// branches to each worker, and each worker shows what it is doing. On a loop,
// the job waiting in the cloud computer moves to the one worker that is free
// (worker-showcase.css), so the picture tells the story without a caption.
const workers = [
  { name: 'Mac mini', os: 'macOS', icon: Monitor, job: 'iOS build' },
  { name: 'Linux box', os: 'Linux', icon: Server, job: 'Tests' },
];

export default function WorkerShowcase() {
  return (
    <figure className="benefit-proof worker-showcase" aria-label="The cloud computer sends the next job to whichever worker computer is free">
      <div className="wk-hub">
        <Cloud size={18} strokeWidth={1.75} aria-hidden="true"/>
        <strong>Cloud computer</strong>
        <span className="wk-queued" aria-hidden="true">Release build</span>
      </div>
      <ul className="wk-list">
        {workers.map(w => (
          <li key={w.name} className="wk-row">
            <div className="wk-card">
              <w.icon size={18} strokeWidth={1.75} aria-hidden="true"/>
              <div className="wk-name"><strong>{w.name}</strong><span>{w.os}</span></div>
              <span className="wk-job"><i className="wk-spin" aria-hidden="true"/>{w.job}</span>
            </div>
          </li>
        ))}
        <li className="wk-row is-free">
          <div className="wk-card">
            <Laptop size={18} strokeWidth={1.75} aria-hidden="true"/>
            <div className="wk-name"><strong>MacBook Pro</strong><span>macOS</span></div>
            <span className="wk-swap">
              <span className="wk-job wk-free"><i className="wk-dot" aria-hidden="true"/>Free</span>
              <span className="wk-job wk-next" aria-hidden="true"><i className="wk-spin"/>Release build</span>
            </span>
          </div>
        </li>
      </ul>
    </figure>
  );
}
