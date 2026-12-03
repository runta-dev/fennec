const assert = require('node:assert/strict');
const fs = require('node:fs/promises');
const path = require('node:path');

async function main() {
  const preview = process.env.FENNEC_WEBSITE_PREVIEW_URL;
  const endpoint = process.env.FENNEC_BROWSER_CDP;
  if (!preview || !endpoint || !process.env.FENNEC_PLAYWRIGHT_MODULE) {
    console.error('Website preview URL, browser CDP and Playwright module are required.');
    process.exitCode = 75;
    return;
  }
  const { chromium } = require(process.env.FENNEC_PLAYWRIGHT_MODULE);
  const theme = process.env.FENNEC_ACCEPTANCE_THEME || 'light';
  const output = process.env.FENNEC_ACCEPTANCE_OUTPUT || 'website-evidence';
  await fs.mkdir(output, { recursive: true });
  const browser = await chromium.connectOverCDP(endpoint);
  const results = [];
  try {
    for (const width of [320, 375, 768, 1280]) {
      const context = await browser.newContext({ viewport: { width, height: 900 }, colorScheme: theme, locale: 'en-US' });
      try {
        await context.addInitScript(selected => {
          if (!localStorage.getItem('fennec-theme')) localStorage.setItem('fennec-theme', selected);
        }, theme);
        const page = await context.newPage();
        const errors = [];
        page.on('pageerror', error => errors.push(error.message));
        await page.goto(preview, { waitUntil: 'networkidle' });
        await page.evaluate(() => document.fonts.ready);
        assert.equal(await page.locator('h1').textContent(), 'Always-on home for your agents.');
        assert.equal(await page.locator('html').getAttribute('data-theme'), theme);
        assert.ok(await page.evaluate(() => document.fonts.check('16px Inter') && document.fonts.check('12px "Geist Mono"')));
        const checkWidth = async () => {
          const size = await page.evaluate(() => {
            const previous = document.body.style.overflowX;
            document.body.style.overflowX = 'visible';
            const actual = { viewport: document.documentElement.clientWidth, document: document.documentElement.scrollWidth };
            document.body.style.overflowX = previous;
            return actual;
          });
          assert.ok(size.document <= size.viewport, JSON.stringify({ width, theme, ...size }));
          return size;
        };
        for (let sample = 0; sample < 6; sample++) {
          await checkWidth();
          await page.waitForTimeout(1000);
        }
        for (let position = 0; position < await page.evaluate(() => document.body.scrollHeight); position += 700) {
          await page.evaluate(next => scrollTo(0, next), position);
          await page.waitForTimeout(80);
          await checkWidth();
        }
        await page.emulateMedia({ reducedMotion: 'reduce' });
        await page.waitForTimeout(300);
        await page.locator('.faq-section summary').first().click();
        assert.equal(await page.locator('.faq-section details').first().getAttribute('open'), '');
        await checkWidth();
        await page.locator('.faq-section summary').first().click();
        await page.evaluate(() => scrollTo(0, 0));
        await page.locator('.theme-toggle').click();
        const alternate = theme === 'light' ? 'dark' : 'light';
        assert.equal(await page.locator('html').getAttribute('data-theme'), alternate);
        assert.equal(await page.evaluate(() => localStorage.getItem('fennec-theme')), alternate);
        await page.reload({ waitUntil: 'networkidle' });
        assert.equal(await page.locator('html').getAttribute('data-theme'), alternate);
        await page.locator('.theme-toggle').click();
        await page.reload({ waitUntil: 'networkidle' });
        assert.equal(await page.locator('html').getAttribute('data-theme'), theme);
        await page.evaluate(() => document.fonts.ready);
        if (width === 375 || width === 1280) {
          await page.screenshot({ path: path.join(output, width === 375 ? 'phone.png' : 'desktop.png'), fullPage: true });
          await page.screenshot({ path: path.join(output, `hero-${width}.png`) });
        }
        if (width === 1280) {
          await page.locator('.workflow-architecture').screenshot({ path: path.join(output, 'architecture.png') });
        }
        assert.deepEqual(errors, []);
        results.push({ width, theme, ...await checkWidth(), errors });
      } finally {
        await context.close();
      }
    }
    await fs.writeFile(path.join(output, 'verification.json'), JSON.stringify(results, null, 2));
    console.log(JSON.stringify({ theme, passed: results.length, output }));
  } finally {
    await browser.close();
  }
}

main().catch(error => { console.error(error); process.exitCode = 1; });
