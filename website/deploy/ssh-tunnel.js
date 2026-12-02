export async function sshTunnel(request, connect, pairFactory = () => new WebSocketPair(), responseFactory = (client) => new Response(null, { status: 101, webSocket: client, headers: { 'Sec-WebSocket-Protocol': 'fen-ssh-v1' } })) {
  const url = new URL(request.url);
  const hosts = { '/connect/ssh': 'ssh.runta.com', '/connect/ssh/integration': 'ssh.runta.xyz' };
  if (!Object.hasOwn(hosts, url.pathname) || url.search) return new Response('Not found\n', { status: 404 });
  if (request.method !== 'GET') return new Response('Method not allowed\n', { status: 405 });
  if (request.headers.has('Origin')) return new Response('Browser connections are not supported\n', { status: 403 });
  if (request.headers.get('Upgrade')?.toLowerCase() !== 'websocket' || !request.headers.get('Sec-WebSocket-Protocol')?.split(',').map(value => value.trim()).includes('fen-ssh-v1')) {
    return new Response('WebSocket protocol fen-ssh-v1 required\n', { status: 426 });
  }
  const socket = connect({ hostname: hosts[url.pathname], port: 22 });
  socket.closed.catch(() => {});
  let timer;
  try {
    await Promise.race([socket.opened, new Promise((_, reject) => { timer = setTimeout(() => reject(new Error('connect timeout')), 10000); })]);
  } catch {
    socket.close().catch(() => {});
    return new Response('SSH gateway unavailable\n', { status: 503 });
  } finally {
    clearTimeout(timer);
  }
  const [client, server] = Object.values(pairFactory());
  server.binaryType = 'arraybuffer';
  server.accept();
  pipeSSH(server, socket);
  return responseFactory(client);
}

export function pipeSSH(server, socket) {
  const writer = socket.writable.getWriter();
  const reader = socket.readable.getReader();
  let closed = false;
  let queued = 0;
  let writes = Promise.resolve();
  let idle;
  const close = () => {
    if (closed) return;
    closed = true;
    clearTimeout(idle);
    try { server.close(1000, 'SSH transport closed'); } catch {}
    reader.cancel().catch(() => {});
    writer.abort().catch(() => {});
    socket.close().catch(() => {});
  };
  const touch = () => { clearTimeout(idle); idle = setTimeout(close, 120000); };
  touch();
  socket.closed.catch(close);
  server.addEventListener('close', close);
  server.addEventListener('error', close);
  server.addEventListener('message', event => {
    const data = event.data;
    if (closed) return;
    if (!(data instanceof ArrayBuffer) || data.byteLength > 65536 || queued + data.byteLength > 4 * 1024 * 1024) { close(); return; }
    queued += data.byteLength;
    touch();
    writes = writes.then(() => writer.write(data)).then(() => { queued -= data.byteLength; }).catch(close);
  });
  (async () => {
    try {
      while (!closed) {
        const { value, done } = await reader.read();
        if (done) break;
        touch();
        for (let offset = 0; offset < value.byteLength; offset += 32768) server.send(value.slice(offset, offset + 32768));
      }
    } catch {} finally { close(); }
  })();
  return close;
}
