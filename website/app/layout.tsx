import type { ReactNode } from 'react';
import './reference-design.css';
import './globals.css';
import './fennec.css';
import './theme.css';
import './design-system.css';

export const metadata = {
  metadataBase: new URL('https://runfennec.com'),
  alternates: { canonical: '/' },
  title: 'Fennec — Always-on home for your agents',
  description: 'Fennec runs your agents on a cloud computer that stays on. Machines you already own take the heavy work, and you keep your favorite tools.',
  icons: { icon: '/fennec.svg', apple: '/og-image.png' },
  openGraph: { url: 'https://runfennec.com/', title: 'Fennec — Always-on home for your agents', description: 'Fennec runs your agents on a cloud computer that stays on. Machines you already own take the heavy work, and you keep your favorite tools.', type: 'website', siteName: 'Fennec', images: [{ url: '/og-wide.png', width: 1200, height: 630, alt: 'Fennec: always-on home for your agents' }] },
  twitter: { card: 'summary_large_image', title: 'Fennec — Always-on home for your agents', description: 'Fennec runs your agents on a cloud computer that stays on. Machines you already own take the heavy work, and you keep your favorite tools.', images: ['/og-wide.png'] },
};

// Marks <html data-at-top> while the page is scrolled less than 8px, so the
// Fennec header can be transparent over the aurora at the top and turn dark
// once the page scrolls (fennec.css). Without it the header stays dark.
const scrollScript = `(function(){var r=document.documentElement,f=function(){r.toggleAttribute('data-at-top',scrollY<8)};f();addEventListener('scroll',f,{passive:true});})();`;

// Google Analytics (Runta account, Fennec property, runfennec.com stream).
// Ads storage is never used. Visitors in the EEA, the UK and Switzerland get
// analytics_storage denied by default (Consent Mode: cookieless pings only);
// elsewhere analytics cookies are on. Only the production hosts report, so
// local and preview builds stay out of the stats. app/privacy says so.
const gaId = 'G-WGERJQENR1';
const consentRegions = ['AT', 'BE', 'BG', 'HR', 'CY', 'CZ', 'DK', 'EE', 'FI', 'FR', 'DE', 'GR', 'HU', 'IE', 'IT', 'LV', 'LT', 'LU', 'MT', 'NL', 'PL', 'PT', 'RO', 'SK', 'SI', 'ES', 'SE', 'IS', 'LI', 'NO', 'GB', 'CH'];
const gaScript = `window.dataLayer=window.dataLayer||[];function gtag(){dataLayer.push(arguments);}
gtag('consent','default',{ad_storage:'denied',ad_user_data:'denied',ad_personalization:'denied',analytics_storage:'denied',region:${JSON.stringify(consentRegions)}});
gtag('consent','default',{ad_storage:'denied',ad_user_data:'denied',ad_personalization:'denied',analytics_storage:'granted'});
if(/(^|\\.)runfennec\\.com$|^fennec\\.runta\\.com$/.test(location.hostname)){gtag('js',new Date());gtag('config','${gaId}');}`;

export default function Layout({ children }: { children: ReactNode }) {
  // The site is always dark; there is no theme toggle.
  return (
    <html lang="en" data-theme="dark" suppressHydrationWarning>
      <head>
        <link rel="preload" href="/fonts/GeistVariable.woff2" as="font" type="font/woff2" crossOrigin="anonymous"/>
        <link rel="preload" href="/fonts/Inter-SemiBold.woff2" as="font" type="font/woff2" crossOrigin="anonymous"/>
        <script dangerouslySetInnerHTML={{ __html: scrollScript }}/>
        <script dangerouslySetInnerHTML={{ __html: gaScript }}/>
        <script async src={`https://www.googletagmanager.com/gtag/js?id=${gaId}`}/>
      </head>
      <body>{children}</body>
    </html>
  );
}
