// Properties of the shared choice menu (native/macos/UI/menus.js) placement
// over generated trigger positions and menu widths.
const test = require('node:test');
const fs = require('node:fs');
const vm = require('node:vm');
const assert = require('node:assert/strict');
const { El } = require('./lib/dom.cjs');
const { property } = require('./lib/proptest.cjs');

const script = new vm.Script(fs.readFileSync('native/macos/UI/menus.js', 'utf8'), { filename: 'menus.js' });

// A menu whose width changes once layout settles (content measured early,
// fonts and icons later): its box follows its style and the current width.
class MenuEl extends El {
  constructor(layout) { super('div'); this.layout = layout; }
  getBoundingClientRect() {
    const { innerWidth, early, late, settled } = this.layout;
    const width = Math.max(settled ? late : early, parseFloat(this.style.minWidth) || 0);
    const left = this.style.right !== undefined && this.style.right !== 'auto' ? innerWidth - parseFloat(this.style.right) - width : parseFloat(this.style.left);
    const top = parseFloat(this.style.top) || 0;
    return { left, right: left + width, width, top, height: 120, bottom: top + 120 };
  }
}

// When the menu fits left of its trigger, its right edge stays on the
// trigger's right edge whatever width the menu settles at after measuring.
test('property: a choice menu keeps its right edge on the trigger after its width settles', () => {
  property(300, r => {
    const innerWidth = 300 + r.int(300), innerHeight = 400 + r.int(300);
    const width = 60 + r.int(200);
    const right = width + 10 + r.int(innerWidth - width - 20);
    const trigger = new El('button');
    trigger.rect = { left: right - width, top: 20 + r.int(innerHeight - 80), width, height: 28 };
    const options = Array.from({ length: 1 + r.int(5) }, (_, i) => ({ value: 'v' + i, textContent: r.text(20), dataset: {}, selected: false }));
    r.pick(options).selected = true;
    const select = { id: r.pick(['model', 'theme', 'language']), options, selectedOptions: options.filter(o => o.selected), labels: [], dataset: {}, dispatchEvent() {} };
    const layout = { innerWidth, early: 100 + r.int(220), late: 100 + r.int(220), settled: false };
    let menu = null;
    const ctx = vm.createContext({
      innerWidth, innerHeight, Event: class { constructor(type) { this.type = type; } }, select, trigger,
      document: {
        body: new El('body'), querySelector: () => ({ hidden: false }), querySelectorAll: () => [], addEventListener() {},
        createElement: tag => (tag !== 'div' || menu ? new El(tag) : (menu = new MenuEl(layout))),
      },
    });
    script.runInContext(ctx);
    vm.runInContext('openChoiceMenu(select, trigger)', ctx);
    layout.settled = true;
    const box = menu.getBoundingClientRect();
    const widest = Math.max(layout.early, box.width);
    const where = `trigger ${JSON.stringify(trigger.rect)} viewport ${innerWidth} widths ${layout.early}->${layout.late} style ${JSON.stringify(menu.style)}`;
    if (right - widest >= 10 && right <= innerWidth - 10) assert.equal(box.right, right, 'menu drifted from its trigger: ' + where);
  });
});
