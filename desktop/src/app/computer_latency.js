(() => {
  if (window.fennecLatency) return;
  const canvas = document.querySelector('#screen canvas');
  const context = canvas.getContext('2d');
  const result = window.fennecLatency = {samples: [], timedOut: 0, boundary: 'WebView keydown to remote input marker painted in the local RFB canvas'};
  let pending;
  let timer;
  const pixel = () => context.getImageData(24, 680, 1, 1).data[0];
  const check = () => {
    if (pending && Math.abs(pixel() - pending.pixel) > 100) {
      result.samples.push(performance.now() - pending.at);
      clearTimeout(timer);
      pending = undefined;
    }
  };
  for (const method of ['drawImage', 'putImageData', 'fillRect']) {
    const original = context[method];
    context[method] = function(...args) {
      const value = original.apply(this, args);
      queueMicrotask(check);
      return value;
    };
  }
  document.addEventListener('keydown', event => {
    if (event.key.length !== 1 || event.metaKey || event.ctrlKey) return;
    if (pending) result.timedOut++;
    clearTimeout(timer);
    pending = {at: performance.now(), pixel: pixel()};
    timer = setTimeout(() => { if (pending) result.timedOut++; pending = undefined; }, 10000);
  }, true);
})();
