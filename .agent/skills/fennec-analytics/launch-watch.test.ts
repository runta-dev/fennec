import { expect, test } from "bun:test";
import { errorsByKind, launchWatch } from "./launch-watch";

const row = (op: string, events: number) => ({ event: "operation_finished", op, step: "", outcome: "timeout", error: "timeout", platform: "darwin", version: "0.5.61", account: "8ba6220e-0000-4000-8000-000000000000", events });

test("background requests count neither as error volume nor as an error type", () => {
  const counts = errorsByKind([row("request", 2), row("background_request", 9)]);
  expect(Object.keys(counts)).toEqual(["operation_finished/request//timeout"]);
  expect(counts["operation_finished/request//timeout"].events).toBe(2);
});

test("only operation_finished uses the op column for background requests", () => {
  // blob9 holds provider_state on onboarding_action; never drop those rows.
  const counts = errorsByKind([{ ...row("background_request", 1), event: "onboarding_action" }]);
  expect(Object.keys(counts)).toEqual(["onboarding_action/background_request//timeout"]);
});

test("preparation recovery settles only earlier steps in the same Mac session", async () => {
  const lastSeen = new Date(Date.now() - 3600000).toISOString();
  const start = {event: "onboarding_action", action: "start", account: "account", install: "mac", session_id: "session", agent: "", last_seen: lastSeen, last_ms: 1000};
  const recovery = {...start, event: "operation_finished", action: "ok", step: "", last_ms: 1003};
  const query = async (sql: string) => {
    if (!sql.includes(" AS last_ms")) return {data: []};
    expect(sql).toContain("blob1 = 'operation_finished' AND blob9 = 'reconnect' AND blob10 = 'ok'");
    return {data: [
      {...start, step: "cloud_request"}, {...start, step: "check_connectivity"}, recovery,
      {...start, step: "agent_list"}, {...start, step: "resolve", last_ms: 1004},
      {...start, step: "cloud_request", install: "other"},
      {...start, step: "check_connectivity", session_id: "other"},
      {...recovery, event: "relay_reconnected", install: "other"},
    ]};
  };
  const flag = (name: string, fallback = "") => name === "launch" ? lastSeen : fallback;
  const report = await launchWatch(query, "events", "prod", flag, name => name === "report");
  expect(report!.onboarding.stalled.map(item => item.step).sort()).toEqual(["agent_list", "check_connectivity", "cloud_request", "resolve"]);
  expect(report!.onboarding.details).toHaveLength(6);
});
