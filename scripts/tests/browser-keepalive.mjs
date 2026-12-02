import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import {
  BUILTIN_SERVICES,
  buildExpiredEvent,
  classifyLoginState,
  loadServices,
  saveCustomService,
} from "../browser-keepalive.mjs";

test("classifyLoginState detects signed-in, logged-out, and load errors", () => {
  assert.equal(
    classifyLoginState(BUILTIN_SERVICES.google, "https://myaccount.google.com/?pli=1", false).state,
    "logged_in",
  );
  assert.equal(
    classifyLoginState(
      BUILTIN_SERVICES.google,
      "https://accounts.google.com/v3/signin/identifier?continue=...",
      false,
    ).state,
    "logged_out",
  );
  assert.equal(
    classifyLoginState(BUILTIN_SERVICES.stripe, "https://dashboard.stripe.com/test/dashboard", false).state,
    "logged_in",
  );
  assert.equal(
    classifyLoginState(BUILTIN_SERVICES.stripe, "https://dashboard.stripe.com/login", true).state,
    "logged_out",
  );
  assert.equal(
    classifyLoginState(BUILTIN_SERVICES.metronome, "https://auth.metronome.com/u/login", false).state,
    "logged_out",
  );
  assert.equal(
    classifyLoginState(BUILTIN_SERVICES.metronome, "https://app.metronome.com/customers", false).state,
    "logged_in",
  );
  assert.equal(
    classifyLoginState(BUILTIN_SERVICES.google, "chrome-error://chromewebdata/", false).state,
    "error",
  );
  assert.equal(
    classifyLoginState(BUILTIN_SERVICES.google, "about:blank", false).state,
    "error",
  );
});

test("buildExpiredEvent formats Routine fire JSON without leaking credentials", () => {
  const ev = buildExpiredEvent(
    "stripe",
    BUILTIN_SERVICES.stripe,
    new Date("2026-12-03T02:00:00Z"),
  );
  assert.equal(ev.key, "browser-keepalive-stripe-2026-12-03");
  assert.equal(ev.link, "https://dashboard.stripe.com/login");
  assert.match(ev.fire, /Stripe/);
  assert.match(ev.detail, /stripe/);
});

test("saveCustomService persists new services cleanly for loadServices", () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "fennec-keepalive-"));
  try {
    const registry = path.join(dir, "keepalive-services.json");
    saveCustomService(
      "linear",
      {
        name: "Linear",
        check_url: "https://linear.app/",
        login_url: "https://linear.app/login",
        logged_out_patterns: ["linear.app/login"],
        logged_in_patterns: ["linear.app/"],
        every: "6h",
      },
      registry,
    );
    const services = loadServices(registry);
    assert.ok(services.google);
    assert.ok(services.linear);
    assert.equal(services.linear.name, "Linear");
    assert.equal(services.linear.every, "6h");
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});
