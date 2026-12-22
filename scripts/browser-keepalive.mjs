#!/usr/bin/env node
// Lightweight browser login keep-alive checker for Fennec Routines (FEN-647).
//
// Connects to the shared resident cloud browser over loopback CDP
// (`fennec-server computer cdp`), opens a background tab in the fixed
// persistent profile, checks whether a service is still signed in (refreshing
// sliding session cookies automatically), closes the temporary tab, and emits
// a single Routine FIRE JSON line only when the session has expired.
//
// Security: never exports, reads, or logs cookies, tokens, headers, or bodies.

import { execFileSync } from "node:child_process";
import fs from "node:fs";
import http from "node:http";
import os from "node:os";
import path from "node:path";

export const BUILTIN_SERVICES = {
  google: {
    name: "Google",
    check_url: "https://myaccount.google.com/",
    login_url: "https://accounts.google.com/",
    logged_out_patterns: [
      "accounts.google.com/v3/signin",
      "accounts.google.com/ServiceLogin",
      "accounts.google.com/signin",
      "accounts.google.com/InteractiveLogin",
    ],
    logged_in_patterns: ["myaccount.google.com"],
    every: "6h",
    rationale:
      "Google web sessions typically last 14-30 days (1-7 days under stricter Workspace policies); checking every 6h refreshes sliding cookies and catches Workspace expiry promptly.",
  },
  stripe: {
    name: "Stripe",
    check_url: "https://dashboard.stripe.com/",
    login_url: "https://dashboard.stripe.com/login",
    logged_out_patterns: [
      "dashboard.stripe.com/login",
      "dashboard.stripe.com/signin",
      "dashboard.stripe.com/verify",
    ],
    logged_in_patterns: ["dashboard.stripe.com/"],
    every: "4h",
    rationale:
      "Stripe Dashboard sessions often expire after 12-24h of inactivity; checking every 4h keeps the sliding session warm inside the idle window.",
  },
  metronome: {
    name: "Metronome",
    check_url: "https://app.metronome.com/",
    login_url: "https://app.metronome.com/",
    logged_out_patterns: [
      "auth.metronome.com",
      "accounts.google.com/",
      "/login",
      "/u/login",
    ],
    logged_in_patterns: ["app.metronome.com"],
    every: "4h",
    rationale:
      "Metronome uses Auth0/OIDC web sessions typically expiring after 12-24h idle; checking every 4h refreshes the session and avoids repeated SSO/CAPTCHA logins.",
  },
  discord: {
    name: "Discord",
    check_url: "https://discord.com/channels/@me",
    login_url: "https://discord.com/login",
    logged_out_patterns: ["discord.com/login", "discord.com/register"],
    logged_in_patterns: ["discord.com/channels/"],
    every: "12h",
    rationale:
      "Discord web sessions are long-lived; 12h keep-alive is low-noise and avoids anti-automation flags. Skip if discord-web-dm Routine is already polling.",
  },
  github: {
    name: "GitHub",
    check_url: "https://github.com/settings/profile",
    login_url: "https://github.com/login",
    logged_out_patterns: ["github.com/login", "github.com/sessions/two-factor"],
    logged_in_patterns: ["github.com/settings/"],
    every: "12h",
    rationale:
      "GitHub web sessions last ~14 days sliding; checking every 12h refreshes cookies with minimal requests.",
  },
};

export function defaultRegistryPath(home = os.homedir()) {
  return path.join(home, ".fen", "computer", "keepalive-services.json");
}

export function loadServices(registryPath = defaultRegistryPath()) {
  const merged = {};
  for (const [id, svc] of Object.entries(BUILTIN_SERVICES)) {
    merged[id] = { ...svc, builtin: true };
  }
  if (fs.existsSync(registryPath)) {
    const raw = JSON.parse(fs.readFileSync(registryPath, "utf8"));
    for (const [id, svc] of Object.entries(raw)) {
      merged[id] = { ...(merged[id] || {}), ...svc, builtin: false };
    }
  }
  return merged;
}

export function saveCustomService(id, entry, registryPath = defaultRegistryPath()) {
  const cleanId = id.trim().toLowerCase();
  if (!/^[a-z0-9][a-z0-9_-]*$/.test(cleanId)) {
    throw new Error("service id must match ^[a-z0-9][a-z0-9_-]*$");
  }
  let current = {};
  if (fs.existsSync(registryPath)) {
    current = JSON.parse(fs.readFileSync(registryPath, "utf8"));
  }
  current[cleanId] = entry;
  fs.mkdirSync(path.dirname(registryPath), { recursive: true, mode: 0o700 });
  const tmp = `${registryPath}.tmp.${process.pid}`;
  fs.writeFileSync(tmp, `${JSON.stringify(current, null, 2)}\n`, { mode: 0o600 });
  fs.renameSync(tmp, registryPath);
  return cleanId;
}

export function classifyLoginState(service, finalURL, hasPasswordField) {
  const url = String(finalURL || "");
  if (!url || url === "about:blank" || url.startsWith("chrome-error://")) {
    return { state: "error", reason: "page failed to load" };
  }
  const loggedOutPatterns = service.logged_out_patterns || [];
  for (const pat of loggedOutPatterns) {
    if (pat && url.includes(pat)) {
      return { state: "logged_out", reason: `redirected to login (${pat})` };
    }
  }
  if (hasPasswordField) {
    return { state: "logged_out", reason: "login password form detected" };
  }
  const loggedInPatterns = service.logged_in_patterns || [];
  if (loggedInPatterns.length === 0 || loggedInPatterns.some((pat) => url.includes(pat))) {
    return { state: "logged_in", reason: "session active" };
  }
  return { state: "logged_out", reason: "unexpected post-navigation URL" };
}

export function buildExpiredEvent(serviceId, service, now = new Date()) {
  const day = now.toISOString().slice(0, 10);
  const label = service.name || serviceId;
  return {
    fire: `${label} login expired — please re-login in the cloud browser`,
    key: `browser-keepalive-${serviceId}-${day}`,
    link: service.login_url || service.check_url,
    detail:
      `The ${label} (${serviceId}) session in the shared cloud browser profile is logged out. ` +
      `Open a cloud browser screen for ${service.login_url || service.check_url} so the user can sign in once; ` +
      `do not attempt automated credential entry or CAPTCHA bypass.`,
  };
}

export function queryCDPUnixSocket(socketPath, timeoutMs = 15000) {
  return new Promise((resolve, reject) => {
    const req = http.request(
      {
        socketPath,
        path: "/cdp",
        method: "GET",
        headers: { Host: "computer.fennec" },
        timeout: timeoutMs,
      },
      (res) => {
        let body = "";
        res.setEncoding("utf8");
        res.on("data", (chunk) => {
          body += chunk;
        });
        res.on("end", () => {
          if (res.statusCode !== 200) {
            reject(new Error(`computer service /cdp returned HTTP ${res.statusCode}`));
            return;
          }
          try {
            const parsed = JSON.parse(body);
            if (!parsed?.ws_url) {
              reject(new Error("computer service /cdp returned no ws_url"));
              return;
            }
            resolve(parsed);
          } catch (err) {
            reject(err);
          }
        });
      },
    );
    req.on("timeout", () => req.destroy(new Error("computer service /cdp timed out")));
    req.on("error", reject);
    req.end();
  });
}

async function readDevToolsPortFallback() {
  const candidates = [];
  if (process.env.FENNEC_COMPUTER_PROFILE) {
    candidates.push(process.env.FENNEC_COMPUTER_PROFILE);
  }
  candidates.push(
    "/var/lib/fennec-browser/.fennec-computer/profile",
    path.join(os.homedir(), ".fennec-computer", "profile"),
    "/home/runta/.fennec-computer/profile",
  );
  for (const dir of candidates) {
    const portFile = path.join(dir, "DevToolsActivePort");
    if (!fs.existsSync(portFile)) continue;
    try {
      const port = Number(fs.readFileSync(portFile, "utf8").split("\n")[0].trim());
      if (!Number.isInteger(port) || port < 1 || port > 65535) continue;
      const resp = await fetch(`http://127.0.0.1:${port}/json/version`, {
        signal: AbortSignal.timeout(2000),
      });
      if (!resp.ok) continue;
      const info = await resp.json();
      if (info?.webSocketDebuggerUrl) {
        return {
          profile: dir,
          http_url: `http://127.0.0.1:${port}`,
          ws_url: info.webSocketDebuggerUrl,
          port,
          running: true,
        };
      }
    } catch {}
  }
  return null;
}

async function resolveCDPEndpoint() {
  if (process.env.FENNEC_CDP_WS_URL) {
    return { ws_url: process.env.FENNEC_CDP_WS_URL, http_url: process.env.FENNEC_CDP_HTTP_URL || "" };
  }
  const home = os.homedir();
  const socketPath = path.join(home, ".fen", "computer", "service.sock");
  if (fs.existsSync(socketPath)) {
    try {
      return await queryCDPUnixSocket(socketPath);
    } catch {}
  }
  const bins = [];
  const override = process.env.FENNEC_SERVER_BIN || process.env.FENNEC_TERMINAL_BIN;
  if (override) {
    bins.push(override);
  } else {
    const dir = path.join(home, ".local", "fennec", "bin");
    const installed = ["fennec-server", "fennec-terminal"].map(name => path.join(dir, name)).find(bin => fs.existsSync(bin));
    if (installed) bins.push(installed);
    bins.push("fennec-server", "fennec-terminal");
  }
  let lastErr = null;
  for (const bin of bins) {
    try {
      const out = execFileSync(bin, ["computer", "cdp"], {
        encoding: "utf8",
        timeout: 25000,
        stdio: ["ignore", "pipe", "pipe"],
      });
      return JSON.parse(out);
    } catch (err) {
      lastErr = err;
    }
  }
  const fallback = await readDevToolsPortFallback();
  if (fallback) return fallback;
  throw lastErr || new Error("browser CDP endpoint unavailable");
}

class CDPClient {
  constructor(wsURL) {
    this.wsURL = wsURL;
    this.nextID = 1;
    this.pending = new Map();
    this.ws = null;
  }

  async connect(timeoutMs = 5000) {
    this.ws = new WebSocket(this.wsURL);
    await new Promise((resolve, reject) => {
      const timer = setTimeout(() => reject(new Error("CDP websocket connect timeout")), timeoutMs);
      this.ws.addEventListener("open", () => {
        clearTimeout(timer);
        resolve();
      });
      this.ws.addEventListener("error", (err) => {
        clearTimeout(timer);
        reject(new Error(`CDP websocket error: ${err.message || "connection failed"}`));
      });
    });
    this.ws.addEventListener("message", (event) => {
      let msg;
      try {
        msg = JSON.parse(String(event.data));
      } catch {
        return;
      }
      if (msg.id && this.pending.has(msg.id)) {
        const { resolve, reject, timer } = this.pending.get(msg.id);
        clearTimeout(timer);
        this.pending.delete(msg.id);
        if (msg.error) {
          reject(new Error(msg.error.message || "CDP call failed"));
        } else {
          resolve(msg.result || {});
        }
      }
    });
  }

  send(method, params = {}, sessionId = undefined, timeoutMs = 10000) {
    return new Promise((resolve, reject) => {
      const id = this.nextID++;
      const timer = setTimeout(() => {
        this.pending.delete(id);
        reject(new Error(`CDP timeout: ${method}`));
      }, timeoutMs);
      this.pending.set(id, { resolve, reject, timer });
      const payload = { id, method, params };
      if (sessionId) payload.sessionId = sessionId;
      this.ws.send(JSON.stringify(payload));
    });
  }

  close() {
    for (const { reject, timer } of this.pending.values()) {
      clearTimeout(timer);
      reject(new Error("CDP connection closed"));
    }
    this.pending.clear();
    if (this.ws) {
      try {
        this.ws.close();
      } catch {}
    }
  }
}

async function checkServiceViaCDP(service, wsURL, timeoutMs = 20000) {
  const cdp = new CDPClient(wsURL);
  await cdp.connect();
  let targetId = "";
  try {
    const created = await cdp.send("Target.createTarget", {
      url: "about:blank",
      background: true,
    });
    targetId = created.targetId;
    const attached = await cdp.send("Target.attachToTarget", {
      targetId,
      flatten: true,
    });
    const sessionId = attached.sessionId;
    await cdp.send("Page.enable", {}, sessionId);
    await cdp.send("Page.navigate", { url: service.check_url }, sessionId);

    const deadline = Date.now() + timeoutMs;
    let finalURL = "";
    let hasPasswordField = false;
    while (Date.now() < deadline) {
      await new Promise((r) => setTimeout(r, 750));
      let evaluated;
      try {
        evaluated = await cdp.send(
          "Runtime.evaluate",
          {
            expression: `(() => ({
              ready: document.readyState,
              href: window.location.href,
              hasPassword: !!document.querySelector('input[type="password"]')
            }))()`,
            returnByValue: true,
          },
          sessionId,
          3000,
        );
      } catch {
        continue;
      }
      const val = evaluated?.result?.value;
      if (!val || !val.href || val.href === "about:blank") continue;
      finalURL = val.href;
      hasPasswordField = Boolean(val.hasPassword);
      if (val.ready === "complete") {
        // Give client-side OAuth/SSO redirects a brief moment to settle.
        await new Promise((r) => setTimeout(r, 1500));
        try {
          const settled = await cdp.send(
            "Runtime.evaluate",
            {
              expression: `(() => ({
                href: window.location.href,
                hasPassword: !!document.querySelector('input[type="password"]')
              }))()`,
              returnByValue: true,
            },
            sessionId,
            3000,
          );
          if (settled?.result?.value?.href) {
            finalURL = settled.result.value.href;
            hasPasswordField = Boolean(settled.result.value.hasPassword);
          }
        } catch {}
        break;
      }
    }
    return classifyLoginState(service, finalURL, hasPasswordField);
  } finally {
    if (targetId) {
      try {
        await cdp.send("Target.closeTarget", { targetId }, undefined, 3000);
      } catch {}
    }
    cdp.close();
  }
}

function parseArgs(argv) {
  const opts = { flags: {}, positionals: [] };
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    if (arg.startsWith("--")) {
      const key = arg.slice(2);
      const next = argv[i + 1];
      if (!next || next.startsWith("--")) {
        opts.flags[key] = true;
      } else {
        if (opts.flags[key] === undefined) {
          opts.flags[key] = next;
        } else if (Array.isArray(opts.flags[key])) {
          opts.flags[key].push(next);
        } else {
          opts.flags[key] = [opts.flags[key], next];
        }
        i++;
      }
    } else {
      opts.positionals.push(arg);
    }
  }
  return opts;
}

async function main() {
  const { flags } = parseArgs(process.argv.slice(2));
  const registryPath = typeof flags.registry === "string" ? flags.registry : defaultRegistryPath();

  if (flags.list) {
    const services = loadServices(registryPath);
    for (const [id, svc] of Object.entries(services)) {
      console.log(`${id}\t${svc.every || "6h"}\t${svc.name || id}\t${svc.check_url}`);
    }
    return;
  }

  if (typeof flags.add === "string") {
    const checkURL = flags["check-url"];
    const loginURL = flags["login-url"] || checkURL;
    if (typeof checkURL !== "string" || !/^https?:\/\//.test(checkURL)) {
      console.error("error: --check-url must be a valid http(s) URL");
      process.exit(2);
    }
    const toList = (v) => (Array.isArray(v) ? v : typeof v === "string" ? [v] : []);
    const entry = {
      name: typeof flags.name === "string" ? flags.name : flags.add,
      check_url: checkURL,
      login_url: loginURL,
      logged_out_patterns: toList(flags["logged-out"]),
      logged_in_patterns: toList(flags["logged-in"]),
      every: typeof flags.every === "string" ? flags.every : "6h",
    };
    const savedId = saveCustomService(flags.add, entry, registryPath);
    console.log(`registered keepalive service: ${savedId} (${registryPath})`);
    return;
  }

  const serviceId = typeof flags.service === "string" ? flags.service.trim().toLowerCase() : "";
  if (!serviceId) {
    console.error(
      "usage: browser-keepalive.mjs --service <id> | --list | --add <id> --check-url <url> [--login-url <url>] [--logged-out <substr>] [--every <span|6h>]",
    );
    process.exit(2);
  }

  const services = loadServices(registryPath);
  const service = services[serviceId];
  if (!service) {
    console.error(`unknown service: ${serviceId} (use --list or --add)`);
    process.exit(2);
  }

  const endpoint = await resolveCDPEndpoint();
  if (!endpoint?.ws_url) {
    console.error("browser CDP endpoint unavailable");
    process.exit(1);
  }

  const timeoutMs = Number(flags.timeout || 20000);
  const result = await checkServiceViaCDP(service, endpoint.ws_url, timeoutMs);
  if (result.state === "logged_in") {
    console.log(`ok: ${serviceId} (${result.reason})`);
    return;
  }
  if (result.state === "logged_out") {
    console.log(JSON.stringify(buildExpiredEvent(serviceId, service)));
    return;
  }
  console.error(`error: ${serviceId} check inconclusive (${result.reason})`);
  process.exit(1);
}

const isMain = process.argv[1] && path.resolve(process.argv[1]) === path.resolve(new URL(import.meta.url).pathname);
if (isMain) {
  main().catch((err) => {
    console.error(`keepalive error: ${err.message}`);
    process.exit(1);
  });
}
