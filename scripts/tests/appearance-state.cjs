const fs = require('node:fs');
const vm = require('node:vm');
const assert = require('node:assert/strict');

const source = fs.readFileSync('native/macos/UI/panel.js', 'utf8');
const start = source.indexOf('const appearance =');
const end = source.indexOf('window.renderMagpiePreference', start);
const appearanceSource = source.slice(start, end);
const renderStart = source.indexOf(" if(['system','light','dark'].includes(value.theme)){", end);
const renderEnd = source.indexOf('\n }', renderStart) + 3;
const renderAppearance = source.slice(renderStart, renderEnd);

function load(saved = {}) {
  const store = {...saved};
  const actions = [];
  const buttons = ['system', 'light', 'dark'].map(themeChoice => ({
    dataset: {themeChoice},
    attributes: {},
    setAttribute(name, value) { this.attributes[name] = value; },
    click() { this.onclick(); },
  }));
  const context = vm.createContext({
    window: {},
    document: {
      documentElement: {dataset: {}},
      querySelectorAll: selector => selector === '[data-theme-choice]' ? buttons : [],
    },
    localStorage: {
      getItem: key => store[key] ?? null,
      setItem: (key, value) => { store[key] = value; },
    },
    supportedLanguages: ['system', 'en-US', 'zh-CN'],
    send: action => actions.push(action),
  });
  vm.runInContext(appearanceSource, context);
  return {context, store, actions, buttons};
}

function render(context, theme, themeSet) {
  vm.runInContext(`(() => { const value = ${JSON.stringify({theme, theme_set: themeSet})};\n${renderAppearance}\n})()`, context);
}

const fresh = load();
assert.equal(fresh.context.document.documentElement.dataset.theme, 'system');
assert.deepEqual({...fresh.context.window.exportLocalPreferences()}, {});
assert.equal(fresh.store.appearance, undefined, 'a default must not become a saved choice');
render(fresh.context, 'system', false);
assert.deepEqual({...fresh.context.window.exportLocalPreferences()}, {});
assert.equal(fresh.store.appearance, undefined);

render(fresh.context, 'light', true);
assert.equal(fresh.context.document.documentElement.dataset.theme, 'light');
assert.equal(fresh.store.appearance, 'light');
assert.deepEqual({...fresh.context.window.exportLocalPreferences()}, {theme: 'light'});
fresh.buttons[0].click();
assert.equal(fresh.store.appearance, 'system');
assert.deepEqual({...fresh.context.window.exportLocalPreferences()}, {theme: 'system'});
assert.deepEqual(fresh.actions, ['settings:{"theme":"system"}']);

const legacy = load({appearance: 'system'});
assert.deepEqual({...legacy.context.window.exportLocalPreferences()}, {theme: 'system'});
console.log('PASS system menu bar default and explicit appearance persistence');
