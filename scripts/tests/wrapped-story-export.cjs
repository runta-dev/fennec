const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const {File} = require('node:buffer');
const story = fs.readFileSync(require.resolve('../../internal/wrapped/render/assets/story.js'), 'utf8');

function button(attributes) {
  return {
    getAttribute: key => attributes[key],
    addEventListener(event, fn) { this[event] = fn; },
    closest: () => ({})
  };
}
const original = 'bare pixels';
const png = 'data:image/png;base64,' + Buffer.from(original).toString('base64');
const save = button({'data-png': png, 'data-file': 'one.png'});
const second = button({'data-png': png, 'data-file': 'two.png'});
const all = button({'data-zip': 'all.zip'});
const share = button({'data-png': png, 'data-share': 'My Agents Wrapped'});
const field = button({});
const note = {dataset: {base: 'You ship.', greeting: 'you ship.'}};
const elements = {'.sv':[save,second], '.stage .sv':[save,second], '.sx':[share], '.sa':[all], '.ntext[data-base]':[note]};
const style = {setProperty() {}};
const classList = {contains: () => false, toggle() {}};
elements['.story .stage .card'] = [{classList}];
const controls = {nm: field, stage: button({}), go: button({})};
const document = {
  body: {style, classList, appendChild() {}}, documentElement: {style},
  querySelectorAll: s => elements[s] || [],
  getElementById: id => controls[id] || null,
  querySelector: () => null,
  createElement(tag) {
    if (tag === 'a') return {style:{}, click(){receive(this.href);}};
    assert.equal(tag, 'canvas');
    let label;
    return {
      getContext: () => ({drawImage(){}, getImageData: () => ({data:[255,255,255,255]}), scale(){}, fillText(text){label=text;}}),
      toBlob: done => done(new Blob([original, label]))
    };
  }
};
let receive;
field.value = '';
const ctx = {document, Blob, File, Uint8Array, TextEncoder, atob,
  Image: class {async decode() {}}, getComputedStyle: () => ({fontFamily:'sans-serif'}),
  innerWidth: 1080, innerHeight: 1920, addEventListener(){}, clearTimeout(){}, setTimeout(){},
  window: {matchMedia: () => ({matches:true})}, URL: {createObjectURL: blob => blob},
  navigator: {canShare: () => true, share: async ({files}) => receive(files[0])}
};
vm.runInNewContext(story, ctx);
for (const control of [save, second, all, share]) assert.equal(typeof control.click, "function");

async function check() {
  for (const typed of ['Ke', 'Renée', '  ']) {
    field.value = typed;
    field.input(); // No control bridge, network, navigation or file APIs available.
    const name = typed.trim();
    assert.equal(note.textContent, name ? name + ', you ship.' : 'You ship.');
    for (const action of [save, all, share]) {
      const result = new Promise(resolve => {receive=resolve;});
      action.click({preventDefault(){}, stopPropagation(){}});
      const blob = await result;
      const bytes = Buffer.from(await blob.arrayBuffer());
      const expected = Buffer.from(original + name);
      if (action !== all) assert.deepEqual(bytes, expected);
      else {
        let offset = 0;
        for (const filename of ['one.png','two.png']) {
          assert.equal(bytes.readUInt32LE(offset), 0x04034b50);
          const size = bytes.readUInt32LE(offset+18);
          const start = offset+30+bytes.readUInt16LE(offset+26);
          assert.equal(bytes.toString('utf8', offset+30, start), filename);
          assert.deepEqual(bytes.subarray(start,start+size), expected);
          offset=start+size;
        }
      }
    }
  }
}
const timeout = setTimeout(() => {throw Error('Export did not complete');}, 3000);
check().then(() => clearTimeout(timeout)).catch(err => {clearTimeout(timeout); throw err;});
