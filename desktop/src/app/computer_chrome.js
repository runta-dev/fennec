options => {
  for (const name of ['background', 'muted', 'text', 'hover']) document.documentElement.style.setProperty(`--computer-${name}`, options[name]);
  const existing = document.getElementById('fennec-computer-close');
  if (existing) {
    if (options.icon) existing.innerHTML = options.icon;
    existing.title = options.label;
    existing.setAttribute('aria-label', options.label);
    return;
  }
  const style = document.createElement('style');
  style.textContent = `
    html.fennec-fullscreen,html.fennec-fullscreen body{background:var(--computer-background)}
    #fennec-computer-close{display:none;position:absolute;right:4px;top:4px;width:28px;height:28px;padding:0;border:0;border-radius:50%;background:transparent;color:var(--computer-muted);align-items:center;justify-content:center;cursor:pointer;box-shadow:none}
    #fennec-computer-close svg{width:17px;height:17px;stroke:currentColor}
    #fennec-computer-close:hover{background:var(--computer-hover);color:var(--computer-text)}
    #fennec-computer-close:active{background:color-mix(in srgb,var(--computer-text) 12%,transparent)}
    html.fennec-fullscreen #fennec-computer-close{display:flex}
    html.fennec-fullscreen #screen{position:absolute;top:40px;height:calc(100% - 40px)}
  `;
  document.head.append(style);
  const button = document.createElement('button');
  button.id = 'fennec-computer-close';
  button.title = options.label;
  button.setAttribute('aria-label', options.label);
  button.innerHTML = options.icon;
  button.addEventListener('mousedown', event => event.stopPropagation());
  button.addEventListener('click', event => {
    event.stopPropagation();
    window.webkit.messageHandlers.computer.postMessage('close');
  });
  document.body.append(button);
  const mode = window.fennecComputerMode;
  window.fennecComputerMode = active => {
    if (active) document.documentElement.classList.add('fennec-fullscreen');
    mode?.(active);
    window.dispatchEvent(new Event('resize'));
  };
  window.fennecComputerInline = () => {
    document.documentElement.classList.remove('fennec-fullscreen');
    window.dispatchEvent(new Event('resize'));
  };
}
