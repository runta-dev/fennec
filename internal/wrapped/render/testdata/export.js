(async () => {
  const field = document.querySelector('#nm');
  function type(value) {
    field.value = value;
    field.dispatchEvent(new Event('input', {bubbles: true}));
  }
  type('Renée');
  document.querySelector('#go').click();
  const saves = [...document.querySelectorAll('.stage .sv')];
  if (!saves.length) throw Error('No baked cards');
  let capture;
  const blobs = new Map();
  URL.createObjectURL = blob => { const key = 'blob:' + blobs.size; blobs.set(key, blob); return key; };
  HTMLAnchorElement.prototype.click = function () { capture(blobs.get(this.href)); };
  navigator.canShare = () => true;
  navigator.share = async ({files}) => capture(files[0]);
  window.open = () => { throw Error('Unexpected share fallback'); };

  async function pixels(blob) {
    const bitmap = await createImageBitmap(blob);
    const canvas = document.createElement('canvas');
    canvas.width = bitmap.width;
    canvas.height = bitmap.height;
    const ctx = canvas.getContext('2d');
    ctx.drawImage(bitmap, 0, 0);
    bitmap.close();
    return ctx.getImageData(0, 1840, canvas.width, 60).data;
  }
  async function check(blob, button, named) {
    const ref = atob(button.dataset.png.split(',')[1]);
    const raw = Uint8Array.from(ref, c => c.charCodeAt(0));
    if (!named) {
      const bytes = new Uint8Array(await blob.arrayBuffer());
      if (bytes.length !== raw.length || !bytes.every((b,i) => b === raw[i])) throw Error('Blank export changed');
      return;
    }
    const before = await pixels(new Blob([raw], {type:'image/png'}));
    const after = await pixels(blob);
    let changed = 0;
    for (let i = 0; i < before.length; i += 4) {
      if (Math.abs(before[i] - after[i]) > 100) changed++;
    }
    if (changed < 100) throw Error('No legible byline on ' + button.dataset.file + ': ' + changed);
  }
  for (const named of [true, false]) {
    if (!named) type('');
    for (const selector of ['.sv', '.sx', '.sa']) {
      const btn = document.querySelector(selector);
      const result = new Promise(resolve => { capture = resolve; });
      btn.click();
      const blob = await Promise.race([result, new Promise((_, reject) =>
        setTimeout(() => reject(Error(selector + ' produced no export')), 15000))]);
      if (selector !== '.sa') {
        await check(blob, btn, named);
        continue;
      }
      const data = new DataView(await blob.arrayBuffer());
      let offset = 0;
      for (const sv of saves) {
        if (data.getUint32(offset, true) !== 0x04034b50) throw Error('Missing ZIP entry');
        const size = data.getUint32(offset + 18, true);
        const nameLength = data.getUint16(offset + 26, true);
        const filename = new TextDecoder().decode(new Uint8Array(data.buffer, offset+30, nameLength));
        if (filename !== sv.dataset.file) throw Error('Wrong ZIP member ' + filename);
        const start = offset + 30 + nameLength + data.getUint16(offset+28, true);
        await check(blob.slice(start, start + size, 'image/png'), sv, named);
        offset = start + size;
      }
    }
  }
  return 'ok';
})().catch(err => String(err.stack))
