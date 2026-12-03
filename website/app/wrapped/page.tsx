import { Download } from 'lucide-react';
import { SiteHeader, SiteFooter } from '../../components/SiteChrome';
import './wrapped.css';

const title = 'Agents Wrapped | Fennec';
const description = 'See how you worked with Codex, Claude Code, Cursor and more in 2026, all in one recap. Generated on your Mac from local agent history.';

export const metadata = {
  alternates: { canonical: '/wrapped/' },
  title,
  description,
  openGraph: { url: 'https://fennec.runta.com/wrapped/', title, description, type: 'website', siteName: 'Fennec', images: [{ url: '/og-image.png', width: 1024, height: 1024, alt: 'Fennec' }] },
};

const download = '/download/fennec/latest';

// 720x1280 sample cards, added to public/wrapped by the maintainer.
const cards = [
  { src: '/wrapped/wrapped-persona.webp', alt: 'Sample Agents Wrapped card: your title' },
  { src: '/wrapped/wrapped-by-agent.webp', alt: 'Sample Agents Wrapped card: by agent' },
];
const steps = ['Download Fennec', 'Open Agents Wrapped', 'Save or share your cards'];

export default function Wrapped() {
  return <>
    <SiteHeader cta={{ label: 'Download', href: download }}/>
    <main>
      <section className="hero">
        <h1>Your year with AI agents, wrapped.</h1>
        <p>{description}</p>
        <div className="hero-actions"><a className="button primary" href={download}><Download size={17}/>Get your Wrapped</a></div>
        <span className="platform-note">macOS · Apple Silicon · Free</span>
      </section>

      <ul className="wrapped-cards">{cards.map((c, i) => <li key={c.src}><img src={c.src} width="720" height="1280" alt={c.alt} loading={i === 0 ? undefined : 'lazy'}/></li>)}</ul>

      <section className="wrapped-steps"><ol>{steps.map((s, i) => <li key={s}><span>{i + 1}</span><h2>{s}</h2></li>)}</ol></section>

      <section className="wrapped-made">
        <h2>Wrapped is made by Fennec, the always-on home for your agents.</h2>
        <p>Fennec runs Codex, Claude Code, and Antigravity on a cloud computer that stays on.</p>
        <a className="button secondary" href="/">Learn more</a>
      </section>

      <p className="platform-note wrapped-privacy">Wrapped is built on your computer and makes no network requests of its own. Optional: you can let your agents write you a short note. They get only a fixed, generic question, never your usage history. Skip it and nothing is sent.</p>
    </main>
    <SiteFooter/>
  </>;
}
