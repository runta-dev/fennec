import type { ReactNode } from 'react';
import './reference-design.css';
import './globals.css';
import './fennec.css';
import './theme.css';

export const metadata = {
  metadataBase: new URL('https://fennec.runta.com'),
  alternates: { canonical: '/' },
  title: 'Fennec — Seamless long-horizon agents',
  description: 'Your coding agents, running in the cloud. Connected to your Mac.',
  icons: { icon: '/fennec.svg', apple: '/og-image.png' },
  openGraph: { url: 'https://fennec.runta.com/', title: 'Fennec — Seamless long-horizon agents', description: 'Your coding agents, running in the cloud. Connected to your Mac.', type: 'website', siteName: 'Fennec', images: [{ url: '/og-image.png', width: 1024, height: 1024, alt: 'Fennec' }] },
  twitter: { card: 'summary', title: 'Fennec — Seamless long-horizon agents', description: 'Your coding agents, running in the cloud. Connected to your Mac.', images: ['/og-image.png'] },
};

const themeScript = `(function(){try{var s=localStorage.getItem('fennec-theme');var t=(s==='dark'||s==='light')?s:(window.matchMedia('(prefers-color-scheme: dark)').matches?'dark':'light');document.documentElement.dataset.theme=t;document.documentElement.style.colorScheme=t;}catch(e){}})();`;

export default function Layout({ children }: { children: ReactNode }) {
  return (
    <html lang="en" suppressHydrationWarning>
      <head>
        <script dangerouslySetInnerHTML={{ __html: themeScript }}/>
      </head>
      <body>{children}</body>
    </html>
  );
}
