import { Check, Download } from 'lucide-react';
import { SiteHeader, SiteFooter } from '../../components/SiteChrome';
import './pricing.css';

export const metadata = {
  alternates: { canonical: '/pricing/' },
  title: 'Fennec Pricing — One always-on cloud home for your agents',
  description: 'Starter is $30 a month and Pro is $50 a month, each enough to keep one cloud computer on all month. Model usage stays on your own provider plan. Self-hosting is free.',
  openGraph: { url: 'https://runfennec.com/pricing/', title: 'Fennec Pricing', description: 'Starter $30 / month, Pro $50 / month, Self-hosted free.', type: 'website', siteName: 'Fennec', images: [{ url: '/og-wide.png', width: 1200, height: 630, alt: 'Fennec: always-on home for your agents' }] },
};

const download = '/download/fennec/latest';

// Plans and sizes are the Runta saving plans the app sells
// (internal/runta/shape.go; ui.plans_* in native/macos/UI/translations.json).
// Prices are from Runta's docs/fennec-plans.md. Keep all three in step.
// Each card's button sits under its price: the paid plans open the plans view
// of the Runta dashboard, Enterprise emails Runta support, and Self-hosted
// opens its setup steps.
const runtaPlans = 'https://dashboard.runta.com/usage?view=plans';
type Plan = {
  name: string; tagline: string; badge?: string; featured?: boolean;
  price: string; per?: string; note: string;
  action: { label: string; href: string; primary?: boolean };
  features: string[];
};

const plans: Plan[] = [
  {
    name: 'Self-hosted', tagline: 'On a Linux server you run',
    price: 'Free', note: 'No Runta account',
    action: { label: 'Get started', href: '/self-hosted/#deploy' },
    features: ['Fennec’s cloud computer on your own server, with Docker', 'Your Mac connects straight to it over SSH', 'You pay your server provider, not Runta'],
  },
  {
    name: 'Starter', tagline: 'Your agents’ own cloud computer',
    price: '$30', per: '/month', note: 'About $1 a day',
    action: { label: 'Start with Starter', href: runtaPlans },
    features: ['Best for web development and light workloads', '4 vCPU, 8 GiB memory, 50 GiB disk', '4 concurrent dev boxes', 'Always on, even with your laptop closed', 'Your files and sessions are kept'],
  },
  {
    name: 'Pro', tagline: 'Double the resources', badge: 'Best value', featured: true,
    price: '$50', per: '/month', note: 'About $1.70 a day',
    action: { label: 'Upgrade to Pro', href: runtaPlans, primary: true },
    features: ['Best for heavy jobs like compiling backends', '8 vCPU, 16 GiB memory, 100 GiB disk', '8 concurrent dev boxes', 'Always on, even with your laptop closed', 'Your files and sessions are kept', 'Faster builds and more agents at once'],
  },
  {
    name: 'Enterprise', tagline: 'Built around your team',
    price: 'Custom', note: 'Run it your way',
    action: { label: 'Talk to us', href: 'mailto:support@runta.com?subject=Fennec%20Enterprise' },
    features: ['Bring your own cloud: AWS, GCP, Azure, or on-prem', 'Custom specs and fleets of cloud computers', 'Co-designed with our team for your workflow', 'Invoice billing'],
  },
];

export default function Pricing() {
  return <>
    <SiteHeader cta={{ label: 'Download for Mac', short: 'Download', href: download }}/>
    <main className="pricing-page">
      <section className="pricing-head">
        <h1>Pricing</h1>
        <p>One always-on cloud home for your agents, billed through your Runta account. Model usage stays on your own provider plan or API key.</p>
      </section>

      <div className="plans">{plans.map(p =>
        <article key={p.name} className={'plan' + (p.featured ? ' is-featured' : '')} aria-labelledby={'plan-' + p.name}>
          <header className="plan-head">
            <h2 id={'plan-' + p.name}>{p.name}{p.badge && <span className="plan-badge">{p.badge}</span>}</h2>
            <p>{p.tagline}</p>
            <div className="plan-price">
              <div><strong>{p.price}</strong>{p.per && <span>{p.per}</span>}</div>
              <p>{p.note}</p>
            </div>
            <a className={'button plan-action ' + (p.action.primary ? 'primary' : 'secondary')} href={p.action.href}>{p.action.label}</a>
          </header>
          <ul>{p.features.map(f => <li key={f}><Check size={16} strokeWidth={2}/>{f}</li>)}</ul>
        </article>
      )}</div>

      <section className="pricing-notes" aria-label="Billing details">
        <dl>
          <div><dt>Model usage</dt><dd>Not included. Your agents use your existing model provider plan or API key.</dd></div>
          <div><dt>Beyond your plan</dt><dd>Usage past what your plan includes is charged from your Runta balance at list price.</dd></div>
          <div><dt>Changing plans</dt><dd>Choose or change a plan in Fennec after you sign in with Runta. Plans renew monthly; cancel anytime.</dd></div>
        </dl>
      </section>

      <section className="pricing-cta">
        <span className="download-stack"><a className="button primary" href={download}><Download size={17}/>Download for Mac</a><small className="download-hint">Apple Silicon (M1 or later)</small></span>
      </section>
    </main>
    <SiteFooter/>
  </>;
}
