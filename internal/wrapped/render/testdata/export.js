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
    return ctx.getImageData(0, 0, canvas.width, canvas.height).data;
  }
  // Blank name, or any card but the persona: the baked PNG byte for byte.
  // A named persona export repaints only its kicker box, nothing below it.
  async function check(blob, button, named) {
    const ref = atob(button.dataset.png.split(',')[1]);
    const raw = Uint8Array.from(ref, c => c.charCodeAt(0));
    const lede = button.dataset.lede && JSON.parse(button.dataset.lede);
    if (!named || !lede) {
      const bytes = new Uint8Array(await blob.arrayBuffer());
      if (bytes.length !== raw.length || !bytes.every((b,i) => b === raw[i])) throw Error('Export changed: ' + button.dataset.file);
      return;
    }
    const before = await pixels(new Blob([raw], {type:'image/png'}));
    const after = await pixels(blob);
    let inside = 0, outside = 0;
    for (let i = 0; i < before.length; i += 4) {
      const y = Math.floor(i / 4 / 1080);
      if (Math.abs(before[i] - after[i]) <= 100) continue;
      if (y >= lede.y && y < lede.y + lede.h) inside++; else outside++;
    }
    if (inside < 100) throw Error('No name in the persona kicker: ' + inside);
    if (outside) throw Error('Export changed outside the kicker: ' + outside);
  }
  for (const named of [true, false]) {
    if (!named) type('');
    for (const selector of ['.sv', '.sx', '.sa']) {
      const btn = document.querySelector(selector === '.sv' ? '.c5 .sv' : selector);
      if (selector === '.sv' && !btn.dataset.lede) throw Error('Persona Save has no kicker box');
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
