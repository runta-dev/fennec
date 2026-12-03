const assert = require('node:assert/strict');
const fs = require('node:fs/promises');
const path = require('node:path');

async function main() {
  const { chromium } = require(process.env.FENNEC_PLAYWRIGHT_MODULE || 'playwright');
  const pages = JSON.parse(await fs.readFile(process.env.FENNEC_WRAPPED_FIXTURE, 'utf8'));
  const output = process.env.FENNEC_ACCEPTANCE_OUTPUT;
  const theme = process.env.FENNEC_ACCEPTANCE_THEME || 'light';
  await fs.mkdir(output, { recursive: true });
  const browser = await chromium.launch({ executablePath: process.env.FENNEC_CHROME || '/opt/google/chrome/chrome', headless: true, args: ['--no-sandbox'] });
  try {
    const page = await browser.newPage({ viewport: { width: 1080, height: 1920 }, colorScheme: theme, deviceScaleFactor: 1 });
    const legend = new Map();
    for (const [id, html] of Object.entries(pages)) {
      await page.setContent(html, { waitUntil: 'load' });
      await page.evaluate(() => document.fonts.ready);
      if (id === 'models') {
        const entries = await page.locator('.lg > span').evaluateAll(items => items.map(item => [item.textContent, item.querySelector('i').style.backgroundColor]));
        for (const [label, color] of entries) legend.set(label, color);
        assert.equal(new Set(legend.values()).size, legend.size, 'unique legend colors');
        assert.ok(legend.has('Other') && !legend.has('Overflow'), 'palette overflow is Other');
      }
      if (id === 'models_by_agent') {
        const percentages = await page.locator('.mp').allTextContents();
        assert.ok(percentages.length > 0);
        assert.ok(percentages.every(value => parseFloat(value) > 0), 'no rounded-zero rows');
        const colors = await page.locator('.mr').evaluateAll(rows => rows.map(row => ({
          label: row.querySelector('.ml').textContent,
          color: row.nextElementSibling.querySelector('i').style.backgroundColor,
        })));
        const byLabel = new Map();
        const byColor = new Map();
        for (const { label, color } of colors) {
          if (label === 'Others') continue;
          assert.ok(!byLabel.has(label) || byLabel.get(label) === color, 'stable model color');
          assert.ok(!byColor.has(color) || byColor.get(color) === label, 'unique model color');
          if (legend.has(label)) assert.equal(color, legend.get(label), 'same color across pages');
          byLabel.set(label, color);
          byColor.set(color, label);
        }
      }
      if (id === 'tokens') {
        assert.equal(await page.locator('[data-agent="pi"] .shr i').evaluate(element => element.style.width), '2%');
        assert.equal(await page.locator('[data-agent="cursor"] .shr').count(), 0);
        assert.equal(await page.locator('[data-agent="cursor"] .ut').textContent(), 'not tracked locally');
      }
      await page.screenshot({ path: path.join(output, `${id}.png`) });
    }
  } finally {
    await browser.close();
  }
}

main().catch(error => { console.error(error); process.exitCode = 1; });
