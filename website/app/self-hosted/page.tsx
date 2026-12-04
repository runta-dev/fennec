import { ArrowUpRight, Download, KeyRound, Laptop, RefreshCw, Server, Terminal } from 'lucide-react';
import { SiteHeader, SiteFooter, repo, fennecBrand } from '../../components/SiteChrome';

export const metadata = {
  alternates: { canonical: '/self-hosted/' },
  title: 'Fennec Self-hosted — Run cloud agents on a machine you control.',
  description: 'Run a self-hosted Fennec deployment on Linux with Docker. No Runta account needed: your Mac connects straight to the server over SSH.',
  openGraph: { url: 'https://fennec.runta.com/self-hosted/', title: 'Fennec Self-hosted', description: 'Run self-hosted cloud agents on Linux, paired with your Mac in one command.', type: 'website', siteName: 'Fennec', images: [{ url: '/fennec.svg', alt: 'Fennec' }] },
};

// Self-hosting is part of Fennec, not a separate app: the same header,
// download and FAQ conventions as the homepage.
const download = '/download/fennec/latest';
const guide = repo + '/blob/main/deploy/byoc/README.md';

export default function SelfHosted() {
  return <>
    <SiteHeader brand={fennecBrand} cta={{ label: 'Download', href: download }}/>
    <main>
      <section className="hero cu-hero">
        <img className="cu-mark" src="/fennec.svg" width="88" height="88" alt=""/>
        <h1>Fennec <span>Self-hosted</span></h1>
        <p>Run Fennec&apos;s cloud computer on a Linux server you control.</p>
        <div className="hero-actions"><a className="button primary" href="#deploy"><Server size={17}/>Deploy in one command</a><a className="button secondary" href={download}><Download size={17}/>Download Fennec</a></div>
      </section>

      <section className="intro-section cu-intro">
        <h2>No account to make.<br/><span>Nothing in between.</span></h2>
        {/* The picture is the claim: your Mac and your server, one SSH link, no
            Runta account or relay between them. */}
        <figure className="sh-link" aria-label="Your Mac connects straight to your server over SSH, with the server key pinned at pairing">
          <div className="sh-end"><Laptop size={22} strokeWidth={1.5} aria-hidden="true"/><strong>Your Mac</strong></div>
          <div className="sh-wire" aria-hidden="true"><span className="sh-wire-label"><KeyRound size={13} strokeWidth={1.75}/>SSH · key pinned</span></div>
          <div className="sh-end"><Server size={22} strokeWidth={1.5} aria-hidden="true"/><strong>Your server</strong></div>
        </figure>
        <ul className="sh-points">
          <li><Terminal size={16} strokeWidth={1.75} aria-hidden="true"/>Same Fennec, same commands</li>
          <li><RefreshCw size={16} strokeWidth={1.75} aria-hidden="true"/>Reconnects by itself</li>
        </ul>
      </section>

      <section className="getting-started" id="deploy">
        <div><h2>One command.<br/>From your Mac.</h2><a className="text-link" href={guide}>Manual setup <ArrowUpRight size={15}/></a></div>
        <div className="cli-card cu-steps">
          <ol>
            <li><b>Install Fennec on your Mac.</b></li>
            <li><b>Deploy and pair.</b><small><code>fen cloud byoc deploy you@your-server</code></small></li>
            <li><b>Choose Cloud computer, then run your agent.</b><small><code>codex</code></small></li>
          </ol>
        </div>
      </section>

      {/* The fennec-landing wrapper gives this FAQ the homepage FAQ's layout:
          heading centred above one 768px column, inside the page rails. */}
      <div className="fennec-landing"><section className="faq-section" id="faq"><h2>A few things to know.</h2><div>{[
        ['Do I need a Runta account?', 'No. A paired server replaces the Runta cloud computer and account.'],
        ['What does the server need?', 'Linux (amd64 or arm64) with Docker, SSH from your Mac, and one port your Mac can reach. If your Mac reaches it at a different address than SSH does, pass --address.'],
        ['Where do my agents run?', 'In a container from the Fennec cloud image, with sudo inside it. Don’t mount the Docker socket or host folders you want left alone.'],
        ['What survives a restart?', 'Everything in the home volume. Agents that were running stop, as on any restart.'],
        ['How do I stop using it?', 'Run fen cloud byoc unpair with the ID from fen cloud byoc status. Remove the container and its volume to delete everything.'],
        ['Who pays for what?', 'Your host bills the machine and your model provider bills usage. There is no Runta billing.'],
      ].map(([q, a]) => <details key={q}><summary>{q}<span className="faq-plus" aria-hidden="true">+</span></summary><p>{a}</p></details>)}</div></section></div>

      <section className="final-cta"><img src="/fennec.svg" width="72" height="72" alt="Fennec"/><h2>Your agents. Self-hosted.</h2><a className="button primary" href="#deploy"><Server size={17}/>Deploy in one command</a></section>
    </main>
    <SiteFooter/>
  </>;
}
