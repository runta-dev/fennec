import type { ReactNode } from 'react';
import './reference-design.css';
import './globals.css';
import './fennec.css';
import './theme.css';
import './design-system.css';

export const metadata = {
  metadataBase: new URL('https://fennec.runta.com'),
  alternates: { canonical: '/' },
  title: 'Fennec — Always-on home for your agents',
  description: 'Fennec runs your agents on a cloud computer that stays on. Machines you already own take the heavy work, and you keep your favorite tools.',
  icons: { icon: '/fennec.svg', apple: '/og-image.png' },
  openGraph: { url: 'https://fennec.runta.com/', title: 'Fennec — Always-on home for your agents', description: 'Fennec runs your agents on a cloud computer that stays on. Machines you already own take the heavy work, and you keep your favorite tools.', type: 'website', siteName: 'Fennec', images: [{ url: '/og-image.png', width: 1024, height: 1024, alt: 'Fennec' }] },
  twitter: { card: 'summary', title: 'Fennec — Always-on home for your agents', description: 'Fennec runs your agents on a cloud computer that stays on. Machines you already own take the heavy work, and you keep your favorite tools.', images: ['/og-image.png'] },
};

const themeScript = `(function(){try{var s=localStorage.getItem('fennec-theme');var t=(s==='dark'||s==='light')?s:(window.matchMedia('(prefers-color-scheme: dark)').matches?'dark':'light');document.documentElement.dataset.theme=t;document.documentElement.style.colorScheme=t;}catch(e){}})();`;

export default function Layout({ children }: { children: ReactNode }) {
  return (
    <html lang="en" suppressHydrationWarning>
      <head>
        <link rel="preload" href="/fonts/InterVariable.woff2" as="font" type="font/woff2" crossOrigin="anonymous"/>
        <script dangerouslySetInnerHTML={{ __html: themeScript }}/>
      </head>
      <body>{children}</body>
    </html>
  );
}
