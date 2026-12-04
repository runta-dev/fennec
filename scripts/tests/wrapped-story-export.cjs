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
const lede = JSON.stringify({x:96,y:865,w:888,h:56.69,base:907,size:42,ls:-1,weight:'500',color:'rgb(133, 133, 133)',bg:'rgb(255, 255, 255)'});
// one.png is the persona card (its buttons carry data-lede); two.png is not.
const save = button({'data-png': png, 'data-file': 'one.png', 'data-lede': lede});
const second = button({'data-png': png, 'data-file': 'two.png'});
const all = button({'data-zip': 'all.zip'});
const share = button({'data-png': png, 'data-share': 'My Year with Agents', 'data-lede': lede});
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
    const ctx = {font: '', fillStyle: '', letterSpacing: '0px', textAlign: '', textBaseline: '',
      tx: 0, ty: 0, sx: 1,
      drawImage(){}, getImageData: () => ({data:[255,255,255,255]}),
      scale(x){this.sx *= x;}, translate(x, y){this.tx += x; this.ty += y;},
      fillRect(x, y, w, h){painted.push({rect:[x, y, w, h], fill:this.fillStyle});},
      measureText: text => ({width: text.length * 20}),
      fillText(text, x, y){painted.push({text, x: this.tx + x, y: this.ty + y, font: this.font, fill: this.fillStyle});}};
    return {getContext: () => ctx, toBlob: done => done(new Blob([original, JSON.stringify(painted)]))};
  }
};
let painted = [];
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
  for (const typed of ['Alex', 'Renée', '  ']) {
    field.value = typed;
    field.input(); // No control bridge, network, navigation or file APIs available.
    const name = typed.trim();
    assert.equal(note.textContent, name ? name + ', you ship.' : 'You ship.');
    for (const action of [save, all, share]) {
      painted = [];
      const result = new Promise(resolve => {receive=resolve;});
      action.click({preventDefault(){}, stopPropagation(){}});
      const blob = await result;
      const bytes = Buffer.from(await blob.arrayBuffer());
      const entries = [];
      if (action !== all) entries.push(['one.png', bytes]);
      else {
        let offset = 0;
        for (const filename of ['one.png','two.png']) {
          assert.equal(bytes.readUInt32LE(offset), 0x04034b50);
          const size = bytes.readUInt32LE(offset+18);
          const start = offset+30+bytes.readUInt16LE(offset+26);
          assert.equal(bytes.toString('utf8', offset+30, start), filename);
          entries.push([filename, bytes.subarray(start,start+size)]);
          offset=start+size;
        }
      }
      for (const [filename, data] of entries) {
        // Blank name, or not the persona card: the baked PNG byte for byte.
        if (!name || filename !== 'one.png') { assert.deepEqual(data, Buffer.from(original)); continue; }
        assert.equal(data.subarray(0, original.length).toString(), original);
        const drawn = JSON.parse(data.subarray(original.length).toString());
        const texts = drawn.filter(d => 'text' in d);
        assert.deepEqual(drawn[0], {rect:[96, 865, 888, 56.69], fill:'rgb(255, 255, 255)'});
        assert.deepEqual(texts.map(d => d.text), [name + ',', " you're the"]);
        assert.equal(texts[0].fill, '#202020');
        assert.match(texts[0].font, /^600 42px /);
        assert.equal(texts[1].fill, 'rgb(133, 133, 133)');
        assert.match(texts[1].font, /^500 42px /);
        for (const t of texts) {
          assert.equal(t.y, 907);
          assert.ok(t.y < 1700, 'nothing drawn at the bottom');
          assert.notEqual(t.text, name, 'no bare-name byline');
        }
        assert.equal(texts[0].x, 96);
      }
    }
  }
}
const timeout = setTimeout(() => {throw Error('Export did not complete');}, 3000);
check().then(() => clearTimeout(timeout)).catch(err => {clearTimeout(timeout); throw err;});
