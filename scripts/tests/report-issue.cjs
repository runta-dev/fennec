const fs = require('node:fs');
const assert = require('node:assert/strict');
const { loadPanel } = require('./lib/dom.cjs');

const ISSUE_URL = 'https://discord.com/channels/1511895462859509860/1576052196133310464';

function swiftAllowsURL(swiftSource, rawURL) {
  const line = swiftSource.split('\n').find(l => l.includes('action.hasPrefix("update-open-url:")'));
  assert.ok(line, 'Fennec.swift handles update-open-url:');
  const parsed = new URL(rawURL);
  if (line.includes('url.scheme=="https"') && parsed.protocol !== 'https:') return false;
  const exactHosts = [...line.matchAll(/url\.host=="([^"]+)"/g)].map(m => m[1]);
  const suffixHosts = [...line.matchAll(/url\.host\?\.hasSuffix\("([^"]+)"\)==true/g)].map(m => m[1]);
  return exactHosts.includes(parsed.hostname) || suffixHosts.some(s => parsed.hostname.endsWith(s));
}

function validateLabel(entry, locales) {
  const fullStops = ['.', String.fromCharCode(0x3002), String.fromCharCode(0xff0e)];
  for (const locale of locales) {
    const text = (entry?.[locale] || '').trim();
    if (!text) return `missing ${locale}`;
    if (fullStops.some(s => text.endsWith(s))) return `trailing period in ${locale}`;
  }
  return null;
}

// Ask 1 happy path: Settings button sends the Discord channel via update-open-url: and Swift allows it.
const html = fs.readFileSync('native/macos/UI/index.html', 'utf8');
const prefsMatch = html.match(/<section id="preferences"[^>]*>([\s\S]*?)<\/section>/);
assert.ok(prefsMatch, 'Settings section exists');
assert.match(prefsMatch[1], /id="export-logs"[\s\S]*?id="report-issue"[^>]*>[\s\S]*?data-i18n="ui\.report_issue"/, 'Report an issue sits beside Export logs in Settings');
const panel = loadPanel();
panel.sent.length = 0;
panel.document.querySelector('#report-issue').onclick();
assert.deepEqual(panel.sent, ['update-open-url:' + JSON.stringify({ url: ISSUE_URL })]);
const swift = fs.readFileSync('native/macos/Fennec.swift', 'utf8');
assert.equal(swiftAllowsURL(swift, ISSUE_URL), true);

// Ask 1 key failure: Swift update-open-url: rejects non-https and non-allowlisted hosts.
assert.equal(swiftAllowsURL(swift, ISSUE_URL.replace('https://', 'http://')), false);
assert.equal(swiftAllowsURL(swift, 'https://evil.example/channels/1/2'), false);

// Ask 2 happy path: translations.json covers every language in the file without trailing periods.
const catalog = JSON.parse(fs.readFileSync('native/macos/UI/translations.json', 'utf8'));
const locales = [...new Set(Object.values(catalog.messages).flatMap(row => Object.keys(row)))].sort();
assert.equal(catalog.messages['ui.report_issue']['en-US'], 'Report an issue');
assert.equal(validateLabel(catalog.messages['ui.report_issue'], locales), null);

// Ask 2 key failure: missing locale or trailing period is rejected.
assert.match(validateLabel({ 'en-US': 'Report an issue' }, locales), /^missing /);
assert.match(validateLabel({ ...catalog.messages['ui.report_issue'], 'en-US': 'Report an issue.' }, locales), /trailing period/);

console.log('PASS Report an issue button, Swift URL allowlist, and translations');
