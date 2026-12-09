import { ArrowDown, ArrowUpRight } from 'lucide-react';
import { YEAR_LIVE } from './yearLive';
export const runta = 'https://runta.com/';
export const repo = 'https://github.com/runta-dev/fennec';
// Fennec for iPhone on the App Store. No country segment: Apple redirects to
// the visitor's storefront. The Mac app keeps the same address in FennecLinks
// (native/macos/Fennec.swift).
export const appStore = 'https://apps.apple.com/app/fennec-by-runta/id6836194568';

// A product the header and footer present: Fennec, or a sub-product such as
// Fennec Computer Use, with its own mark, home and links.
export type Brand = { name: string; sub?: string; logo: string; home: string; nav: { label: string; href: string; tag?: string }[] };

// Links are absolute ("/self-hosted/") so they work from every page. Fennec's
// header shows the wordmark and Download; its footer links
// Pricing, Self-hosted, Year with Agents (once yearLive.ts says it is live),
// GitHub, Runta and Privacy.
export const fennecBrand: Brand = {
  name: 'Fennec', logo: '/fennec.svg', home: '/',
  nav: [{ label: 'Pricing', href: '/pricing/' }, { label: 'Self-hosted', href: '/self-hosted/' }, ...(YEAR_LIVE ? [{ label: 'Year with Agents', href: '/year/' }] : [])],
};

function Wordmark({ brand, size }: { brand: Brand; size: number }) {
  return <a className="wordmark" href={brand.home} aria-label={(brand.sub ? brand.name + ' ' + brand.sub : brand.name) + ' home'}><img src={brand.logo} width={size} height={size} alt=""/>{brand.name}{brand.sub && <span className="wordmark-sub">{brand.sub}</span>}</a>;
}

// The wordmark and its "by Runta" link share one wrapper, so the header's grid
// layouts still see a single brand item.
// cta={null} drops the header button (the Your Year with Agents page keeps one Download, in its how-to).
// cta.short, when given, replaces the label on phone-width screens so the
// button leaves room for "by Runta".
export function SiteHeader({ brand = fennecBrand, cta = { label: 'Get started', href: repo + '#get-started' } }: { brand?: Brand; cta?: { label: string; short?: string; href: string } | null }) {
  return <header className={'site-header' + (brand === fennecBrand ? ' fennec-header' : '')}><span className="brand-lockup"><Wordmark brand={brand} size={34}/><a className="brand-by" href={runta}>by Runta</a></span>{brand !== fennecBrand && <nav aria-label="Main navigation">{brand.nav.map(l => <a key={l.href} href={l.href}>{l.label}{l.tag && <span className="nav-tag">{l.tag}</span>}</a>)}<a href={repo}>GitHub <ArrowUpRight size={12}/></a></nav>}<div className="header-actions">{cta && <a className="nav-download" href={cta.href}>{cta.short ? <><span className="cta-long">{cta.label}</span><span className="cta-short">{cta.short}</span></> : cta.label} <ArrowDown size={14}/></a>}</div></header>;
}

export function SiteFooter({ brand = fennecBrand, tagline = 'Always-on home for your agents.' }: { brand?: Brand; tagline?: string }) {
  return <footer><Wordmark brand={brand} size={28}/><p className="footer-attribution">{tagline} Built by <a href={runta}>Runta</a>.</p><div>{brand.nav.map(l => <a key={l.href} href={l.href}>{l.label}{l.tag && <span className="nav-tag">{l.tag}</span>}</a>)}<a href={repo}>GitHub</a><a href={runta}>Runta</a><a href="/privacy/">Privacy</a></div><small>© {new Date().getFullYear()} Runta</small></footer>;
}
