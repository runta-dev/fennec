import { expect, test } from "bun:test";
import { errorsByKind } from "./launch-watch";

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
