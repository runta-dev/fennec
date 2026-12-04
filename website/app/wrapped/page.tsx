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

// Same URL as the homepage Download button (website/app/page.tsx).
const download = '/download/fennec/latest';

// 720x1280 sample cards, added to public/wrapped by the maintainer.
const cards = [
  { src: '/wrapped/wrapped-persona.webp', alt: 'Sample Agents Wrapped card: your title' },
  { src: '/wrapped/wrapped-by-agent.webp', alt: 'Sample Agents Wrapped card: by agent' },
];

// Titles, praise lines and art keys from internal/wrapped/persona.go (Personas).
const personas = [
  { id: 'sprinter', name: 'Sprinter', line: 'Quick asks, fast ships. You make it look easy.' },
  { id: 'storyteller', name: 'Storyteller', line: 'You give your agent the whole story, and it shows in every answer.' },
  { id: 'conductor', name: 'Conductor', line: 'A few words from you and the whole crew moves in time.' },
  { id: 'dungeon_master', name: 'Dungeon Master', line: 'You build the world, set the quest, and your crew plays it out.' },
  { id: 'midnight_tinker', name: 'Midnight Tinker', line: 'While the world sleeps, you quietly fix everything.' },
  { id: 'night_philosopher', name: 'Night Philosopher', line: 'Big questions, late hours, and answers worth staying up for.' },
  { id: 'dj', name: 'Afterhours DJ', line: 'You drop commands. Your agents drop results.' },
  { id: 'vampire_ceo', name: 'Vampire CEO', line: 'You run the whole company before the sun comes up.' },
];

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

      <ul className="wrapped-personas">{personas.map((p) => <li key={p.id}><img src={'/wrapped/personas/' + p.id + '.webp'} width="256" height="256" alt=""/> <div><h2>{p.name}</h2><p>{p.line}</p></div></li>)}</ul>

      <ul className="wrapped-cards">{cards.map((c, i) => <li key={c.src}><img src={c.src} width="720" height="1280" alt={c.alt} loading={i === 0 ? undefined : 'lazy'}/></li>)}</ul>

      <section className="wrapped-steps">
        <ol>
          <li>
            <span>1</span>
            <div>
              <h2>Download Fennec</h2>
              <a className="button primary" href={download}><Download size={17}/>Download</a>
            </div>
          </li>
          <li>
            <span>2</span>
            <div>
              <h2>Open the app and click the gift icon</h2>
              <figure className="wrapped-step-shot">
                <img src="/wrapped/open-gift-placeholder.png" width="1100" height="200" alt="Placeholder showing the gift icon in the Fennec header, to the left of the bell"/>
                <figcaption>Placeholder. The source screenshot was not available. The gift icon sits to the left of the bell in the Fennec header.</figcaption>
              </figure>
            </div>
          </li>
          <li>
            <span>3</span>
            <div>
              <h2>Save or share your cards</h2>
            </div>
          </li>
        </ol>
      </section>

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
