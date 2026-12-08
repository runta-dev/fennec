"use strict";
// Fenbase administrator dashboard. It reads /admin/api/status, the same
// Server.AdminStatus value that `fen admin status --json` prints.

const REFRESH_MS = 5000;
const $ = (id) => document.getElementById(id);
const encoder = new TextEncoder();
let timer = null;
let last = null;

function b64(bytes) {
  let text = "";
  for (const byte of new Uint8Array(bytes)) text += String.fromCharCode(byte);
  return btoa(text);
}
function unb64(text) {
  return Uint8Array.from(atob(text), (c) => c.charCodeAt(0));
}
async function hmac(key, text) {
  const imported = await crypto.subtle.importKey("raw", key, { name: "HMAC", hash: "SHA-256" }, false, ["sign"]);
  return new Uint8Array(await crypto.subtle.sign("HMAC", imported, encoder.encode(text)));
}

async function post(path, body) {
  const response = await fetch(path, {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body || {}),
  });
  const data = await response.json().catch(() => ({}));
  if (!response.ok) throw Object.assign(new Error(data.error || response.statusText), { status: response.status });
  return data;
}

// SCRAM-SHA-256, the same exchange the fenbase/1 protocol uses. The password
// stays in the page; the server sees only the proof.
async function signIn(username, password) {
  if (!window.isSecureContext || !crypto.subtle) {
    throw new Error("Open the dashboard over HTTPS or on localhost to sign in.");
  }
  const nonce = b64(crypto.getRandomValues(new Uint8Array(24)));
  const escaped = username.replaceAll("=", "=3D").replaceAll(",", "=2C");
  const first = `n=${escaped},r=${nonce}`;
  const begin = await post("api/auth/begin", { username, first });
  const fields = Object.fromEntries(begin.server.split(",").map((part) => [part[0], part.slice(2)]));
  if (!fields.r || !fields.r.startsWith(nonce) || fields.r.length <= nonce.length || !fields.s) {
    throw new Error("Invalid server challenge.");
  }
  const rounds = Number(fields.i);
  if (!Number.isInteger(rounds) || rounds < 10000 || rounds > 1000000) throw new Error("Invalid server challenge.");
  const material = await crypto.subtle.importKey("raw", encoder.encode(password), "PBKDF2", false, ["deriveBits"]);
  const salted = new Uint8Array(await crypto.subtle.deriveBits({ name: "PBKDF2", hash: "SHA-256", salt: unb64(fields.s), iterations: rounds }, material, 256));
  const clientKey = await hmac(salted, "Client Key");
  const storedKey = new Uint8Array(await crypto.subtle.digest("SHA-256", clientKey));
  const final = `c=biws,r=${fields.r}`;
  const message = `${first},${begin.server},${final}`;
  const signature = await hmac(storedKey, message);
  const proof = clientKey.map((byte, index) => byte ^ signature[index]);
  const result = await post("api/auth/final", { id: begin.id, final: `${final},p=${b64(proof)}` });
  const expected = "v=" + b64(await hmac(await hmac(salted, "Server Key"), message));
  if (result.server !== expected) throw new Error("The server could not prove it knows your password.");
  return result.user;
}

function bytes(value) {
  if (value === undefined || value === null) return "–";
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let size = value;
  let unit = 0;
  while (size >= 1024 && unit < units.length - 1) {
    size /= 1024;
    unit++;
  }
  return `${unit === 0 ? size : size.toFixed(size >= 100 ? 0 : 1)} ${units[unit]}`;
}
function percent(value) {
  return value === undefined || value === null ? "–" : `${value.toFixed(1)}%`;
}
function duration(seconds) {
  seconds = Math.max(0, Math.floor(seconds));
  const days = Math.floor(seconds / 86400);
  const hours = Math.floor((seconds % 86400) / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  if (days) return `${days}d ${hours}h`;
  if (hours) return `${hours}h ${minutes}m`;
  if (minutes) return `${minutes}m`;
  return `${seconds}s`;
}
function clock(value) {
  if (!value) return "–";
  const date = new Date(value);
  const sameDay = date.toDateString() === new Date().toDateString();
  return sameDay ? date.toLocaleTimeString() : date.toLocaleString();
}
function setBar(id, ratio) {
  const bar = $(id);
  const value = Number.isFinite(ratio) ? Math.min(1, Math.max(0, ratio)) : 0;
  bar.style.width = `${(value * 100).toFixed(1)}%`;
  bar.classList.toggle("high", value >= 0.9);
}
function cell(text, className) {
  const td = document.createElement("td");
  td.textContent = text;
  if (className) td.className = className;
  return td;
}
function emptyRow(body, columns, text) {
  const row = document.createElement("tr");
  const td = cell(text, "empty");
  td.colSpan = columns;
  row.append(td);
  body.replaceChildren(row);
}

function render(status) {
  const counts = status.counts;
  $("listen").textContent = status.server.listen || "";
  $("updated").textContent = `Updated ${new Date(status.generated_at).toLocaleTimeString()}`;
  $("m-running").textContent = counts.sessions_running;
  $("m-running-sub").textContent = `${counts.connections} connections · ${counts.workers} workers`;
  $("m-total").textContent = counts.sessions_total;
  $("m-total-sub").textContent = `${bytes(counts.sessions_bytes)} stored · ${counts.sessions_stored} kept · ${counts.sessions_deleted} deleted`;
  $("m-workspaces").textContent = counts.workspaces;
  $("m-workspaces-sub").textContent = `${bytes(status.disk.workspace_files_bytes)} of files`;
  $("m-users").textContent = counts.users;
  $("m-users-sub").textContent = `${counts.admins} ${counts.admins === 1 ? "administrator" : "administrators"}`;

  const host = status.host;
  const service = status.service;
  $("r-cpu").textContent = percent(host.cpu_percent);
  setBar("r-cpu-bar", (host.cpu_percent || 0) / 100);
  const load = host.load1 === undefined ? "" : ` · load ${host.load1.toFixed(2)}`;
  $("r-cpu-sub").textContent = `Fenbase ${percent(service.cpu_percent)} of one core · ${host.cpus} cores${load}`;
  if (host.memory_total_bytes) {
    $("r-mem").textContent = `${bytes(host.memory_used_bytes)} / ${bytes(host.memory_total_bytes)}`;
    setBar("r-mem-bar", host.memory_used_bytes / host.memory_total_bytes);
  } else {
    $("r-mem").textContent = "–";
    setBar("r-mem-bar", 0);
  }
  $("r-mem-sub").textContent = `Fenbase ${bytes(service.rss_bytes)} across ${service.processes} ${service.processes === 1 ? "process" : "processes"}`;
  const disk = status.disk;
  $("r-disk").textContent = disk.filesystem_bytes ? `${bytes(disk.filesystem_used_bytes)} / ${bytes(disk.filesystem_bytes)}` : "–";
  setBar("r-disk-bar", disk.filesystem_bytes ? disk.filesystem_used_bytes / disk.filesystem_bytes : 0);
  $("r-disk-sub").textContent = `Fenbase data ${bytes(disk.data_bytes)} · files ${bytes(disk.workspace_files_bytes)} · sessions ${bytes(disk.session_state_bytes)} · ${bytes(disk.filesystem_available_bytes)} free`;

  const active = $("active");
  $("active-count").textContent = status.active_sessions.length;
  if (!status.active_sessions.length) {
    emptyRow(active, 9, "No running sessions");
  } else {
    active.replaceChildren(...status.active_sessions.map((session) => {
      const row = document.createElement("tr");
      const state = session.state === "running" && !session.ready ? "starting" : session.state;
      const name = document.createElement("td");
      name.className = "session";
      const title = document.createElement("div");
      title.className = session.title ? "title" : "title untitled";
      title.textContent = session.title || "Untitled session";
      const id = document.createElement("div");
      id.className = "id mono";
      id.textContent = session.id;
      name.title = session.title ? `${session.title}\n${session.id}` : session.id;
      name.append(title, id);
      row.append(
        name,
        cell(session.harness),
        cell(session.workspace || session.workspace_id),
        cell(session.owner || session.owner_id),
        cell(state, `state-${state}`),
        cell(clock(session.started_at)),
        cell(percent(session.cpu_percent), "num"),
        cell(bytes(session.rss_bytes), "num"),
        cell(bytes(session.storage_bytes), "num"),
      );
      return row;
    }));
  }

  const workspaces = $("workspaces");
  if (!status.workspaces.length) {
    emptyRow(workspaces, 6, "No workspaces");
  } else {
    workspaces.replaceChildren(...status.workspaces.map((workspace) => {
      const row = document.createElement("tr");
      row.append(
        cell(workspace.name),
        cell(workspace.owner),
        cell(String(workspace.sessions), "num"),
        cell(String(workspace.running), "num"),
        cell(bytes(workspace.files_bytes), "num"),
        cell(bytes(workspace.session_state_bytes), "num"),
      );
      return row;
    }));
  }

  const server = status.server;
  $("footer").replaceChildren(...[
    `Up ${duration(server.uptime_seconds)}`,
    `PID ${server.pid}`,
    `${server.os}/${server.arch}`,
    server.protocol,
    `Data ${server.data_directory}`,
    `Disk measured ${clock(disk.measured_at)}`,
  ].map((text) => Object.assign(document.createElement("span"), { textContent: text })));
}

function showLogin(message) {
  clearTimeout(timer);
  last = null;
  $("app").hidden = true;
  $("login").hidden = false;
  $("login-error").textContent = message || "";
  $("username").focus();
}

async function refresh() {
  clearTimeout(timer);
  try {
    const response = await fetch("api/status", { credentials: "same-origin", cache: "no-store" });
    if (response.status === 401) {
      showLogin("");
      return;
    }
    const data = await response.json();
    if (!response.ok) throw new Error(data.error || response.statusText);
    last = data;
    $("login").hidden = true;
    $("app").hidden = false;
    $("failure").hidden = true;
    document.body.classList.remove("stale");
    render(data);
  } catch (error) {
    // Keep the last figures and retry quietly; say so only once data is stale.
    if (last) {
      document.body.classList.add("stale");
      $("failure").textContent = `Could not reach the server: ${error.message}`;
      $("failure").hidden = false;
    } else {
      showLogin(`Could not reach the server: ${error.message}`);
    }
  }
  timer = setTimeout(refresh, REFRESH_MS);
}

$("login-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  const button = $("sign-in");
  button.disabled = true;
  $("login-error").textContent = "";
  try {
    await signIn($("username").value.trim(), $("password").value);
    $("password").value = "";
    await refresh();
  } catch (error) {
    $("login-error").textContent = error.status === 403
      ? "This account is not a server administrator."
      : error.status === 401 ? "Wrong username or password." : error.message;
  } finally {
    button.disabled = false;
  }
});

$("sign-out").addEventListener("click", async () => {
  await post("api/logout").catch(() => {});
  showLogin("");
});

document.addEventListener("visibilitychange", () => {
  if (!document.hidden && !$("app").hidden) refresh();
});

refresh();
