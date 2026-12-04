#!/usr/bin/env bun
import { createPrivateKey, sign } from "node:crypto";
import { mkdirSync, readFileSync, writeFileSync, renameSync, openSync, closeSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { dlopen, FFIType } from "bun:ffi";

const service = "app-store-connect";
const origin = "https://api.appstoreconnect.apple.com";
const args = process.argv.slice(2);
const command = args.shift();
const options = new Map<string, string>();
const flags = new Set<string>();
for (let index = 0; index < args.length; index++) {
  const name = args[index];
  if (["--summary", "--baseline"].includes(name)) flags.add(name);
  else if (["--scope-file", "--state", "--interval"].includes(name) && args[index + 1] && !args[index + 1].startsWith("--")) options.set(name, args[++index]);
  else throw new Error("Unknown option or missing option value");
}

type Resource = { id: string; type: string; attributes?: Record<string, any>; relationships?: Record<string, any> };
type Feedback = { id: string; kind: string; app_id: string; created_at: string | null; version: string | null; [key: string]: any };
type Event = { fire: boolean; key: string; link: string; detail: string; data: Feedback };
type State = { schema: number; app_id: string; seen: Record<string, true>; pending: Event[]; last_success: string | null };

class APIError extends Error {
  constructor(public status: number, path: string, codes: string[]) {
    super(`App Store Connect GET ${path}: HTTP ${status}${codes.length ? ` (${codes.join(", ")})` : ""}. ` +
      (status === 403 ? "Existing key lacks access to this resource. Check its App Store Connect role and app access; do not create or substitute a key. Checkpoint retained." :
        status === 401 ? "Existing release key was rejected; check key ID, issuer, expiry/revocation and clock. Checkpoint retained." : "Read failed; checkpoint retained."));
  }
}

function jsonFile(path: string): any {
  try { return JSON.parse(readFileSync(path, "utf8")); }
  catch { throw new Error(`Cannot read valid JSON from ${path}`); }
}

async function main() {
  if (!["read", "poll", "listen"].includes(command || "")) throw new Error("Usage: bun app-store-connect.ts read|poll|listen --scope-file FILE [--summary] [--state FILE] [--baseline] [--interval SECONDS]");
  if (flags.has("--summary") && command !== "read") throw new Error("--summary is only valid with read");
  if (flags.has("--baseline") && command === "read") throw new Error("--baseline is only valid with poll/listen");
  const scopePath = options.get("--scope-file");
  if (!scopePath) throw new Error("--scope-file is required");
  const scope = jsonFile(scopePath);
  if (typeof scope.app_id !== "string" || !/^\d+$/.test(scope.app_id)) throw new Error("Scope requires a numeric app_id string");
  const app = scope.app_id;
  const interval = Number(options.get("--interval") ?? scope.interval_seconds ?? 300);
  if (!Number.isInteger(interval) || interval < 30 || interval > 86400) throw new Error("Polling interval must be 30..86400 seconds");
  const keyID = process.env.APPLE_ASC_KEY_ID;
  const issuer = process.env.APPLE_ASC_ISSUER_ID;
  const keyPath = process.env.APPLE_ASC_KEY_PATH;
  const keyBase64 = process.env.APPLE_ASC_KEY_BASE64;
  if (!keyID || !issuer || (!keyPath && !keyBase64)) throw new Error("Use existing release credentials: APPLE_ASC_KEY_ID, APPLE_ASC_ISSUER_ID and APPLE_ASC_KEY_PATH or APPLE_ASC_KEY_BASE64");
  let key: ReturnType<typeof createPrivateKey>;
  try { key = createPrivateKey(keyPath ? readFileSync(keyPath) : Buffer.from(keyBase64!, "base64")); }
  catch { throw new Error("Cannot load the existing App Store Connect private key"); }
  if (key.asymmetricKeyType !== "ec" || key.asymmetricKeyDetails?.namedCurve !== "prime256v1") throw new Error("The App Store Connect key must be ES256/P-256");
  let token = "", expires = 0;
  function bearer() {
    const now = Math.floor(Date.now() / 1000);
    if (now < expires - 30) return token;
    expires = now + 600;
    const encode = (value: any) => Buffer.from(JSON.stringify(value)).toString("base64url");
    const payload = `${encode({ alg: "ES256", kid: keyID, typ: "JWT" })}.${encode({ iss: issuer, iat: now - 10, exp: expires, aud: "appstoreconnect-v1" })}`;
    token = `${payload}.${sign("sha256", Buffer.from(payload), { key, dsaEncoding: "ieee-p1363" }).toString("base64url")}`;
    return token;
  }
  async function get(path: string): Promise<any> {
    const url = new URL(path, origin);
    if (url.origin !== origin || url.username || url.password || !url.pathname.startsWith("/v1/")) throw new Error("Refusing an API link outside App Store Connect v1");
    for (let attempt = 0; attempt < 4; attempt++) {
      let response: Response;
      try { response = await fetch(url, { headers: { Authorization: `Bearer ${bearer()}` }, redirect: "error", signal: AbortSignal.timeout(45000) }); }
      catch { if (attempt < 3) { await Bun.sleep(1000 * 2 ** attempt); continue; } throw new Error(`App Store Connect network failure at ${url.pathname}; checkpoint retained`); }
      if ((response.status === 429 || response.status >= 500) && attempt < 3) {
        const retry = response.headers.get("retry-after");
        const delay = retry ? (/^\d+$/.test(retry) ? Number(retry) * 1000 : Date.parse(retry) - Date.now()) : 1000 * 2 ** attempt;
        await response.body?.cancel();
        await Bun.sleep(Math.max(1000, Math.min(Number.isFinite(delay) ? delay : 5000, 300000)));
        continue;
      }
      let body: any;
      try { body = await response.json(); } catch { throw new Error(`Invalid App Store Connect response at ${url.pathname}; checkpoint retained`); }
      if (!response.ok) throw new APIError(response.status, url.pathname, (body.errors || []).map((error: any) => error.code).filter((code: any) => typeof code === "string" && /^[A-Z0-9_.-]+$/.test(code)));
      return body;
    }
    throw new Error("App Store Connect retry limit reached");
  }
  async function list(path: string) {
    const data = new Map<string, Resource>(), included = new Map<string, Resource>(), pages = new Set<string>();
    let next: string | null = path;
    while (next) {
      if (pages.has(next)) throw new Error("API pagination cycle; checkpoint retained");
      pages.add(next);
      const body = await get(next);
      if (!Array.isArray(body.data)) throw new Error("API list is missing data; checkpoint retained");
      for (const item of body.data) {
        if (!item.id || !item.type) throw new Error("API resource is missing its identity");
        data.set(`${item.type}:${item.id}`, item);
      }
      for (const item of body.included || []) included.set(`${item.type}:${item.id}`, item);
      next = body.links?.next || null;
    }
    return { data: [...data.values()], included };
  }
  async function collect(): Promise<Feedback[]> {
    const records: Feedback[] = [];
    const versions = new Map<string, string | null>();
    for (const [resource, kind] of [["betaFeedbackScreenshotSubmissions", "testflight_screenshot"], ["betaFeedbackCrashSubmissions", "testflight_crash"]]) {
      const result = await list(`/v1/apps/${app}/${resource}?limit=200&sort=-createdDate&include=build`);
      for (const item of result.data) {
        const attrs = item.attributes || {};
        const buildID = item.relationships?.build?.data?.id;
        let build = buildID ? result.included.get(`builds:${buildID}`) : undefined;
        if (buildID && !build) build = (await get(`/v1/builds/${encodeURIComponent(buildID)}`)).data;
        if (buildID && !versions.has(buildID)) {
          const prerelease = await get(`/v1/builds/${encodeURIComponent(buildID)}/preReleaseVersion`);
          versions.set(buildID, prerelease.data?.attributes?.version ?? null);
        }
        records.push({ id: item.id, kind, app_id: app, created_at: attrs.createdDate ?? null,
          text: attrs.comment ?? "", version: buildID ? versions.get(buildID) ?? null : null,
          build_number: build?.attributes?.version ?? null, build_id: buildID ?? null,
          device: attrs.deviceModel ?? null, os_version: attrs.osVersion ?? null,
          platform: attrs.appPlatform ?? null, locale: attrs.locale ?? null,
          screenshots: (attrs.screenshots || []).map((image: any) => ({ url: image.url ?? null, expires_at: image.expirationDate ?? null, width: image.width ?? null, height: image.height ?? null })),
          crash_log_endpoint: kind === "testflight_crash" ? `/v1/betaFeedbackCrashSubmissions/${encodeURIComponent(item.id)}/crashLog` : null });
      }
    }
    const reviews = await list(`/v1/apps/${app}/customerReviews?limit=200&sort=-createdDate`);
    const reviewVersions = new Map<string, string[]>();
    if (reviews.data.length) {
      const releases = await list(`/v1/apps/${app}/appStoreVersions?limit=200&fields[appStoreVersions]=versionString`);
      for (const release of releases.data) {
        const versionReviews = await list(`/v1/appStoreVersions/${encodeURIComponent(release.id)}/customerReviews?limit=200`);
        for (const review of versionReviews.data) {
          const values = reviewVersions.get(review.id) || [];
          if (release.attributes?.versionString && !values.includes(release.attributes.versionString)) values.push(release.attributes.versionString);
          reviewVersions.set(review.id, values);
        }
      }
    }
    for (const review of reviews.data) {
      const attrs = review.attributes || {}, matched = reviewVersions.get(review.id) || [];
      records.push({ id: review.id, kind: "app_store_review", app_id: app, created_at: attrs.createdDate ?? null,
        rating: attrs.rating ?? null, title: attrs.title ?? "", text: attrs.body ?? "", territory: attrs.territory ?? null,
        version: matched.length === 1 ? matched[0] : null, versions: matched });
    }
    return records.sort((left, right) => (left.created_at || "").localeCompare(right.created_at || "") || left.kind.localeCompare(right.kind) || left.id.localeCompare(right.id));
  }
  const eventKey = (record: Feedback) => `${service}:${app}:${record.kind}:${record.id}`;
  const event = (record: Feedback): Event => ({ fire: true, key: eventKey(record),
    link: `https://appstoreconnect.apple.com/apps/${app}/${record.kind === "app_store_review" ? "distribution/ratings" : "testflight"}`,
    detail: `${record.kind}: ${record.version ?? "unknown version"}${record.build_number ? ` (${record.build_number})` : ""}${record.rating != null ? `, ${record.rating}/5` : ""}`,
    data: record });
  if (command === "read") {
    const data = await collect();
    if (!flags.has("--summary")) console.log(JSON.stringify({ service, app_id: app, data }));
    else console.log(JSON.stringify({ service, app_id: app, count: data.length,
      counts: Object.fromEntries(["testflight_screenshot", "testflight_crash", "app_store_review"].map(kind => [kind, data.filter(record => record.kind === kind).length])),
      latest: data.slice(-5).reverse().map(record => ({ kind: record.kind, created_at: record.created_at, version: record.version, build_number: record.build_number, rating: record.rating, territory: record.territory, device: record.device, has_text: Boolean(record.text), screenshots: record.screenshots?.length })) }));
    return;
  }
  const statePath = options.get("--state") || (process.env.FENNEC_TRIGGER_STATE ? join(process.env.FENNEC_TRIGGER_STATE, "app-store-connect.json") : "");
  if (!statePath) throw new Error("--state FILE or FENNEC_TRIGGER_STATE is required");
  const path = resolve(statePath), lock = `${path}.skill-lock`;
  mkdirSync(dirname(path), { recursive: true, mode: 0o700 });
  if (!["linux", "darwin"].includes(process.platform)) throw new Error("Monitoring requires Linux or macOS file locking");
  const native = dlopen(process.platform === "darwin" ? "/usr/lib/libSystem.B.dylib" : "libc.so.6", {
    flock: { args: [FFIType.i32, FFIType.i32], returns: FFIType.i32 },
  });
  const descriptor = openSync(lock, "a", 0o600);
  if (native.symbols.flock(descriptor, 2 | 4) !== 0) {
    closeSync(descriptor);
    native.close();
    throw new Error("Cannot acquire checkpoint lock; another process may own it");
  }
  const cleanup = () => { closeSync(descriptor); native.close(); };
  for (const signal of ["SIGTERM", "SIGINT"] as const) process.on(signal, () => { cleanup(); process.exit(0); });
  try {
    let state: State;
    try { state = JSON.parse(readFileSync(path, "utf8")); }
    catch (error: any) {
      if (error.code !== "ENOENT") throw new Error("Checkpoint is unreadable or corrupt; refusing to reset it");
      state = { schema: 1, app_id: app, seen: {}, pending: [], last_success: null };
    }
    if (state.schema !== 1 || state.app_id !== app || !state.seen || typeof state.seen !== "object" || Array.isArray(state.seen) || !Array.isArray(state.pending)) throw new Error("Checkpoint schema/app mismatch; refusing to reset it");
    function save() {
      const temporary = `${path}.${process.pid}.tmp`;
      writeFileSync(temporary, JSON.stringify(state), { mode: 0o600 });
      renameSync(temporary, path);
    }
    async function drain() {
      while (state.pending.length) {
        const pending = state.pending[0];
        await Bun.write(Bun.stdout, JSON.stringify(pending) + "\n");
        state.seen[pending.key] = true;
        state.pending.shift();
        save();
      }
    }
    do {
      await drain();
      try {
        const data = await collect();
        const fresh = data.filter(record => !state.seen[eventKey(record)]);
        const baseline = flags.has("--baseline") && state.last_success === null;
        if (baseline) for (const record of fresh) state.seen[eventKey(record)] = true;
        else state.pending = fresh.map(event);
        state.last_success = new Date().toISOString();
        save();
        await drain();
        console.error(JSON.stringify({ service, collected: data.length, emitted: baseline ? 0 : fresh.length, baseline }));
      } catch (error) {
        if (command !== "listen" || (error instanceof APIError && error.status >= 400 && error.status < 500 && error.status !== 429)) throw error;
        console.error(JSON.stringify({ service, error: error instanceof Error ? error.message : "Polling failed", retry_seconds: interval }));
      }
      if (command === "listen") await Bun.sleep(interval * 1000);
    } while (command === "listen");
  } finally { cleanup(); }
}

main().catch(error => {
  console.error(JSON.stringify({ service, error: error instanceof Error ? error.message : "Command failed" }));
  process.exitCode = 1;
});
