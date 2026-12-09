import { ArrowUpRight, Check } from 'lucide-react';
import { SiteHeader, SiteFooter } from '../../components/SiteChrome';
import TextGenerate from '../../components/TextGenerate';
import HeroGlow from '../../components/HeroGlow';
import GlowingCards from '../../components/GlowingCards';
import './pricing.css';

export const metadata = {
  alternates: { canonical: '/pricing/' },
  title: 'Fennec Pricing — One always-on cloud home for your agents',
  description: 'Start free with $50 of credit and pay as you go, or pick Starter at $30 a month or Pro at $50 a month, each enough to keep one cloud computer on all month. Model usage stays on your own provider plan. Self-hosting is free.',
  openGraph: { url: 'https://runfennec.com/pricing/', title: 'Fennec Pricing', description: '$50 free credit, Starter $30 / month, Pro $50 / month, Self-hosted free.', type: 'website', siteName: 'Fennec', images: [{ url: '/og-wide.png', width: 1200, height: 630, alt: 'Fennec: always-on home for your agents' }] },
};

const download = '/download/fennec/latest';

// Plans and sizes are the Runta saving plans the app sells
// (internal/runta/shape.go; ui.plans_* in native/macos/UI/translations.json).
// Prices are from Runta's docs/fennec-plans.md. Keep all three in step.
// Each card's button sits under its price: Pay as you go opens Runta's sign-in,
// the monthly plans open the plans view of the Runta dashboard, Enterprise emails Runta support, and Self-hosted
// opens the Self-hosted page. The three plans Runta hosts sit together under
// a "Fennec Cloud, hosted by Runta" heading, each name after its logo (the
// Fennec fox on a cloud, public/icons/fennec-cloud.svg, for Fennec Cloud); "hosted by Runta", with Runta's
// logo (the app's native/macos/UI/icons/runta-logo-icon.png), links to
// Runta's own pricing.
const runtaPlans = 'https://dashboard.runta.com/usage?view=plans';
const runtaPricing = 'https://runta.com/pricing/';
type Plan = {
  name: string; tagline: string; badge?: string; featured?: boolean; glow?: boolean;
  price: string; per?: string;
  action: { label: string; href: string; primary?: boolean };
  features: string[];
};

const plans: Plan[] = [
  {
    name: 'Self-hosted', tagline: 'On a Linux server you run',
    price: 'Free',
    action: { label: 'Get started', href: '/self-hosted/' },
    features: ['Fennec’s cloud computer on your own server, with Docker', 'Your Mac connects straight to it over SSH', 'You pay your server provider, not Runta'],
  },
  {
    name: 'Pay as you go', tagline: 'Pay only for what you use',
    price: 'Free start', glow: true,
    action: { label: 'Get $50 credit free', href: 'https://dashboard.runta.com/login' },
    features: ['vCPU $0.0504 / vCPU-hour', 'Memory $0.0162 / GiB-hour', 'Disk $0.000108 / GiB-hour', 'Always on, even with your laptop closed', 'Your files and sessions are kept'],
  },
  {
    name: 'Starter', tagline: 'Your agents’ own cloud home', badge: 'Most popular', featured: true,
    price: '$30', per: '/month',
    action: { label: 'Get Starter', href: runtaPlans + '#starter', primary: true },
    features: ['Best for web development and light workloads', 'Up to 4 vCPU / 8 GiB', 'Disk up to 50 GiB', 'Max 4 dev boxes', 'Always on, even with your laptop closed', 'Your files and sessions are kept'],
  },
  {
    name: 'Pro', tagline: 'Double the resources',
    price: '$50', per: '/month',
    action: { label: 'Get Pro', href: runtaPlans + '#pro' },
    features: ['Best for heavy jobs like compiling backends', 'Up to 8 vCPU / 16 GiB', 'Disk up to 100 GiB', 'Max 8 dev boxes', 'Always on, even with your laptop closed', 'Your files and sessions are kept', 'Faster builds and more agents at once'],
  },
  {
    name: 'Enterprise', tagline: 'Built around your team',
    price: 'Custom',
    action: { label: 'Talk to us', href: 'mailto:support@runta.com?subject=Fennec%20Enterprise' },
    features: ['Bring your own cloud: AWS, GCP, Azure, or on-prem', 'Custom specs and fleets of cloud computers', 'Co-designed with our team for your workflow', 'Invoice billing'],
  },
];

function PlanCard({ p }: { p: Plan }) {
  return <article className={'plan' + (p.featured ? ' is-featured' : '') + (p.glow ? ' is-glow' : '')} aria-labelledby={'plan-' + p.name}>
    <header className="plan-head">
      <h2 id={'plan-' + p.name}>{p.name}{p.badge && <span className="plan-badge">{p.badge}</span>}</h2>
      <p>{p.tagline}</p>
      <div className="plan-price">
        <div><strong>{p.price}</strong>{p.per && <span>{p.per}</span>}</div>
      </div>
      <a className={'button plan-action ' + (p.action.primary ? 'primary' : 'secondary')} href={p.action.href}>{p.action.label}</a>
    </header>
    <ul>{p.features.map(f => <li key={f}><Check size={16} strokeWidth={2}/>{f}</li>)}</ul>
  </article>;
}

export default function Pricing() {
  const [selfHosted, ...hosted] = plans;
  return <>
    <SiteHeader cta={{ label: 'Download for Mac', short: 'Download', href: download }}/>
    <main className="pricing-page">
      <HeroGlow/>
      <GlowingCards/>
      <section className="pricing-head">
        <h1><TextGenerate text="Pricing"/></h1>
      </section>

      <div className="plans">
        <PlanCard p={selfHosted}/>
        <div className="plan-group" role="group" aria-label="Fennec Cloud, hosted by Runta">
          <div className="plan-group-head"><span className="plan-group-name"><img src="/icons/fennec-cloud.svg" width="28" height="28" alt=""/>Fennec Cloud</span><a href={runtaPricing}>hosted by<img src="/icons/runta.png" width="18" height="18" alt=""/>Runta<ArrowUpRight size={15} strokeWidth={2}/></a></div>
          {hosted.map(p => <PlanCard key={p.name} p={p}/>)}
        </div>
      </div>

      <section className="pricing-notes" aria-label="Billing details">
        <dl>
          <div><dt>Model usage</dt><dd>Not included. Your agents use your existing model provider plan or API key.</dd></div>
          <div><dt>Beyond your plan</dt><dd>Usage past what your plan includes is charged from your Runta balance at list price.</dd></div>
          <div><dt>Changing plans</dt><dd>Choose or change a plan in Fennec after you sign in with Runta. Plans renew monthly; cancel anytime.</dd></div>
        </dl>
      </section>
    </main>
    <SiteFooter/>
  </>;
}
