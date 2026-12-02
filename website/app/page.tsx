import type { CSSProperties } from 'react';
import { ArrowRight, ArrowUpRight, Download, Github, Check, Smartphone } from 'lucide-react';
import WorkflowArchitecture from '../components/WorkflowArchitecture';
import MagpieArchitecture from '../components/MagpieArchitecture';
import PermissionShowcase from '../components/PermissionShowcase';
import Demo from '../components/Demo';
import HeroLoop from '../components/HeroLoop';
import MobileShowcase from '../components/MobileShowcase';
import MotionEffects from '../components/MotionEffects';
import AgentPrompt from '../components/AgentPrompt';
import { agents } from '../components/agents';
import { SiteHeader, SiteFooter, repo } from '../components/SiteChrome';
import './landing.css';

const download = '/download/fennec/latest';
function Start() {
  return <a className="button primary" href={download}><Download size={17}/>Download for macOS</a>;
}

export default function Home() {
  return <>
    <MotionEffects/>
    <SiteHeader cta={{ label: 'Download', href: download }}/>
    <main className="fennec-landing">
      <section className="hero">
        <h1 className="hero-enter">Any agent, <span>long-horizon.</span></h1>
        <p className="hero-enter hero-delay-1">Hand Codex, Claude Code, or Antigravity a task that runs for hours. <br/>Fennec keeps it going in the cloud and brings you back to the same session.</p>
        <HeroLoop/>
        <div className="hero-actions hero-enter hero-delay-2">
          <Start/>
          <a className="button secondary connect-agent-btn" href="#for-agent">
            <span className="agent-icon-stack" aria-hidden="true">
              <span className="agent-icon-badge agent-icon-muse"><img src="/icons/muse.svg" width="18" height="18" alt=""/></span>
              <span className="agent-icon-badge agent-icon-grok"><img src="/icons/grok-bot.svg" width="18" height="18" alt=""/></span>
              <span className="agent-icon-badge agent-icon-dots"><img src="/icons/dots.svg" width="18" height="18" alt=""/></span>
            </span>
            Connect your agent
          </a>
          <a className="button secondary" href={repo}><Github size={18}/>GitHub</a>
        </div>
        <span className="platform-note hero-enter hero-delay-3">macOS · Apple Silicon</span>
      </section>

      <div className="demo-wrap hero-enter hero-delay-5"><Demo/></div>
      <section className="supported-agents" aria-labelledby="supported-agents-title" data-reveal>
        <h2 id="supported-agents-title">Your agent. Your familiar workflow.</h2>
        <ul>{agents.map((a, i) => <li key={a.cmd} style={{ '--i': i } as CSSProperties}><img src={'/icons/' + a.icon} width="24" height="24" alt=""/>{a.name}</li>)}</ul>
        <p className="terminal-tools">Keep your terminal <span className="terminal-tool"><img src="/icons/tmux.svg" width="18" height="18" alt=""/>tmux</span> <span className="terminal-tool"><img src="/icons/cmux.png" width="20" height="20" alt=""/>cmux</span> <span className="terminal-tool"><img src="/icons/herdr.png" width="20" height="20" alt=""/>Herdr</span> <span className="terminal-tool"><img src="/icons/rex.png" width="20" height="20" alt=""/>Rex</span> and your editor.</p>
      </section>

      <section className="landing-benefits" id="how-it-works" aria-labelledby="benefits-title">
        <div className="landing-section-heading" data-reveal><h2 id="benefits-title">Run in the cloud.<br/><span>Keep your way of working.</span></h2></div>
        <article className="benefit-row" data-reveal>
          <div className="benefit-copy"><h3>Your work keeps running.</h3><p>Close your terminal or your Mac without stopping your agent. Scale your cloud computer up or down as your workload changes.</p></div>
          <WorkflowArchitecture/>
        </article>
        <article className="benefit-row" data-reveal>
          <div className="benefit-copy"><h3>Same session. Same context.</h3><p>Detach anytime. Run <code>fen</code> to jump right back into any live session.</p></div>
          <figure className="benefit-proof resume-proof"><code><span>›</span> fen<i className="terminal-cursor" aria-hidden="true"/></code><div className="resume-session"><img src="/icons/codex-color.svg" width="22" height="22" alt=""/><div><strong>Fix duplicate webhook deliveries</strong><span>Codex · maple-river</span></div><ArrowRight size={16}/></div></figure>
        </article>
        <article className="benefit-row" data-reveal>
          <div className="benefit-copy"><h3>Your Mac’s tools.<br/>Your permission.</h3><p>Set Ask for approval, Approve for me, or Full access for local files and tools.</p></div>
          <PermissionShowcase/>
        </article>
      </section>

      <section className="landing-mobile" id="mobile" aria-labelledby="mobile-title" data-reveal>
        <div className="mobile-copy">
          <div className="landing-section-heading"><h2 id="mobile-title">Your sessions.<br/><span>Wherever you are.</span></h2></div>
          <p>Check on your cloud agents from your iPhone and keep them moving.</p>
          <ul className="mobile-features">
            <li><Check size={16}/><strong>Every session at a glance</strong></li>
            <li><Check size={16}/><strong>Follow replies and commands</strong></li>
            <li><Check size={16}/><strong>Reply, stop, or start</strong></li>
          </ul>
          <div className="mobile-actions"><a className="button primary" href="https://testflight.apple.com/join/D7rsJRPs"><Smartphone size={17}/>Join TestFlight<ArrowUpRight size={16}/></a></div>
        </div>
        <figure className="mobile-stage" aria-label="Fennec for iPhone"><MobileShowcase/></figure>
      </section>

      <section className="landing-setup" id="get-started" aria-labelledby="setup-title" data-reveal>
        <div className="landing-section-heading"><h2 id="setup-title">From your Mac<br/><span>to your first cloud session.</span></h2></div>
        <div className="setup-grid">
          <ol className="setup-steps">
            <li><span>1</span><div><h3>Download and sign in.</h3><p>Install on Apple Silicon and sign in with Runta.</p></div></li>
            <li><span>2</span><div><h3>Choose your agent.</h3><p>Select Cloud computer with your existing model account.</p></div></li>
            <li><span>3</span><div><h3>Start from your terminal.</h3><p>Run <code>codex</code>, <code>claude</code>, or <code>agy</code> as usual.</p></div></li>
          </ol>
          <div className="setup-costs"><h3>What you pay for.</h3><dl><div><dt>Cloud compute</dt><dd>Billed via Runta, or your own server when <a href="/self-hosted/">self-hosted</a>.</dd></div><div><dt>Model usage</dt><dd>Covered by your existing model provider plan or API key.</dd></div></dl><a className="text-link" href={repo + '#get-started'}>Setup guide <ArrowUpRight size={15}/></a></div>
        </div>
        <div className="setup-actions"><Start/><a className="text-link" href={repo + '/releases?q=v0.&expanded=true'}>Release notes <ArrowUpRight size={15}/></a></div>
      </section>

      <section className="landing-for-agent" id="for-agent" aria-labelledby="for-agent-title" data-reveal>
        <div className="for-agent-grid">
          <div className="for-agent-copy">
            <span className="for-agent-label">For agents</span>
            <h2 id="for-agent-title">Connect your agent.<br/><span>Delegate coding to Fennec.</span></h2>
            <p>Once connected, your personal agent — Muse, Grok Bot, or Dots — can hand coding tasks to Fennec to run on a cloud computer. You assign work, check progress, and review results right in chat.</p>
            <p>Send this prompt to your agent to get started. It installs <code>fen</code> and sends you a link to approve sign-in.</p>
          </div>
          <AgentPrompt/>
        </div>
      </section>

      <aside className="computer-use-aside" data-reveal><div><strong>Prefer a self-hosted deployment?</strong><p>Pair Fennec with a Linux server you control, in one command.</p></div><a className="text-link" href="/self-hosted/">Explore Self-hosted <ArrowUpRight size={15}/></a></aside>

      <section className="landing-routing" id="model-routing" aria-labelledby="routing-title" data-reveal>
        <div className="landing-section-heading"><h2 id="routing-title">Any agent. Any provider.<br/><span>Optional routing with Magpie.</span></h2></div>
        <MagpieArchitecture/>
      </section>

      <section className="faq-section" id="faq" data-reveal><h2>A few things to know.</h2><div>{[
        ['Which agents does it support?', 'Cloud execution is available for ' + agents.map(a => a.name).join(', ') + '. Other discovered agents are marked Coming soon in the app. Cursor CLI uses cursor-agent; your Cursor editor command stays unchanged.'],
        ['Can I use my existing model account?', 'Yes. Fennec synchronizes supported native agent credentials into isolated cloud configuration. Magpie is optional for model routing and selection. Cursor CLI uses its native account. For OpenCode 2 accounts, use Magpie: credentials stored only in its database are not yet synchronized.'],
        ['What happens when I close my Mac?', 'The cloud session keeps running while its cloud computer is available. Work that already has its files and dependencies in the cloud can continue. Steps that need your Mac wait until it reconnects.'],
        ['Are my files automatically mirrored?', 'No. Your starting directory provides context; it is not permission to copy your entire home folder. The agent selects task-relevant files, works in a cloud checkout, and reconciles changes back to your Mac.'],
        ['Can I bring an existing conversation?', 'Yes, using your agent’s supported resume command. Fennec brings the local conversation history into the cloud session so you can continue there.'],
        ['Can I keep my terminal tools and shortcuts?', 'Yes. Keep tmux, cmux, Herdr, Rex, and your terminal workflow. Fennec supports clipboard image paste in supported cloud agent terminals, input prediction for supported terminal input, and approved cmux hooks for cloud Codex sessions.'],
        ['Does this preview run a real agent?', 'No. The app preview uses browser-only sample data and prerecorded terminal output. It does not connect to your computer or send tasks to an AI service.'],
        ['Does Fennec support self-hosting?', 'Yes. A self-hosted deployment runs on a Linux server with Docker instead of a Runta cloud computer, with no Runta account. Your Mac connects to it directly over SSH. See the Self-hosted page for setup instructions.'],
        ['Are cloud and model usage included?', 'No. Cloud compute is billed through your Runta account, and model usage depends on your provider’s plan or usage billing. They are separate from the macOS companion.'],
      ].map(([q, a]) => <details key={q}><summary>{q}<span className="faq-plus" aria-hidden="true">+</span></summary><p>{a}</p></details>)}</div></section>

      <section className="final-cta" data-reveal><img className="final-cta-fox" src="/fennec.svg" width="72" height="72" alt="Fennec"/><h2>Your agents don’t sleep.</h2><p>Come back to the same session.</p><Start/><a className="final-setup-link" href="#get-started">Account requirements &amp; costs</a></section>
    </main>
    <SiteFooter/>
  </>;
}
