const {test} = require('node:test');
const assert = require('node:assert/strict');
const {readFileSync} = require('node:fs');
const vm = require('node:vm');

function chrome() {
  const elements = [];
  const classes = new Set();
  const messages = [];
  const modes = [];
  const properties = {};
  const document = {
    getElementById: id => elements.find(element => element.id === id),
    createElement: () => ({handlers: {}, setAttribute() {}, addEventListener(name, callback) { this.handlers[name] = callback; }}),
    head: {append: element => elements.push(element)},
    body: {append: element => elements.push(element)},
    documentElement: {style: {setProperty(name, value) { properties[name] = value; }}, classList: {add: value => classes.add(value), remove: value => classes.delete(value)}},
  };
  const window = {fennecComputerMode: value => modes.push(value), dispatchEvent() {}, webkit: {messageHandlers: {computer: {postMessage: value => messages.push(value)}}}};
  const install = vm.runInNewContext(`(${readFileSync(__dirname + '/computer_chrome.js', 'utf8')})`, {document, window, Event: class {}});
  install({icon: '<svg></svg>', label: 'Minimize', muted: '#888', text: '#eee', hover: '#222', background: '#111'});
  return {window, classes, modes, messages, properties, install, elements, button: document.getElementById('fennec-computer-close')};
}

test('exit disables input immediately without resizing the live desktop during its fade', () => {
  const check = chrome();
  check.window.fennecComputerMode(true);
  check.window.fennecComputerMode(false);
  assert.deepEqual(check.modes, [true, false]);
  assert.equal(check.classes.has('fennec-fullscreen'), true);
  check.window.fennecComputerInline();
  assert.equal(check.classes.has('fennec-fullscreen'), false);
  check.window.fennecComputerMode(true);
  assert.equal(check.classes.has('fennec-fullscreen'), true);
});

test('minimize stays local to the desktop and only asks the native side to collapse', () => {
  const check = chrome();
  let stopped = false;
  check.button.handlers.click({stopPropagation() { stopped = true; }});
  assert.equal(stopped, true);
  assert.deepEqual(check.messages, ['close']);
});

test('theme and language update without replacing the close button or input handler', () => {
  const check = chrome();
  assert.equal(check.properties['--computer-background'], '#111');
  const mode = check.window.fennecComputerMode;
  const count = check.elements.length;
  check.install({background: '#fafafa', muted: '#666', text: '#111', hover: '#ddd', label: 'Dismiss'});
  assert.equal(check.properties['--computer-background'], '#fafafa');
  assert.equal(check.button.title, 'Dismiss');
  check.install({background: '#111', muted: '#888', text: '#eee', hover: '#222', label: 'Minimize', icon: '<svg id="line"></svg>'});
  assert.equal(check.button.innerHTML, '<svg id="line"></svg>');
  assert.equal(check.elements.length, count);
  assert.equal(check.window.fennecComputerMode, mode);
});
