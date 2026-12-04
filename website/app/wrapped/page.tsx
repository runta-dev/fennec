import { Download } from 'lucide-react';
import { SiteHeader, SiteFooter } from '../../components/SiteChrome';
import PersonaMarquee from '../../components/PersonaMarquee';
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
const tokensCard = { src: '/wrapped/wrapped-tokens.webp', alt: 'Sample Agents Wrapped tokens card for a Conductor: 12 million tokens' };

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

      <PersonaMarquee personas={personas}/>

      <section className="wrapped-recap">
        <p className="wrapped-recap-lead">What your recap looks like</p>
        <p className="wrapped-recap-sub">A sample year from a Conductor.</p>
        <figure className="wrapped-cards"><img src={tokensCard.src} width="720" height="1280" alt={tokensCard.alt}/></figure>
      </section>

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
                <img src="/wrapped/open-gift.png" width="1440" height="908" alt="The Fennec app header, with the gift icon highlighted to the left of the bell"/>
                <figcaption>In the Fennec header, click the gift icon to the left of the bell.</figcaption>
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
