import assert from "node:assert/strict";
import test from "node:test";
import { watchState } from "../src/features/casts/watch-state.ts";

test("completion retains progress and cannot become a transport failure", () => {
  const status = { state: { case: "casting" } };
  const ended = { result: { case: "completed", value: {} } };
  const state = watchState(
    { phase: "watching", status },
    { type: "ended", ended },
  );
  assert.deepEqual(state, { phase: "ended", status, ended });
  assert.equal(
    watchState(state, { type: "lost", error: new Error("late failure") }),
    state,
  );
  assert.equal(watchState(state, { type: "status", status: {} }), state);
});

test("a lost stream keeps the last status and is watched again with the next one", () => {
  const status = { state: { case: "measuring" } };
  const error = new Error("offline");
  const lost = watchState(
    { phase: "watching", status },
    { type: "lost", error },
  );
  assert.deepEqual(lost, { phase: "lost", status, error });
  const casting = { state: { case: "casting" } };
  assert.deepEqual(watchState(lost, { type: "status", status: casting }), {
    phase: "watching",
    status: casting,
  });
  const ended = { result: { case: "stopped", value: {} } };
  assert.equal(watchState(lost, { type: "ended", ended }).phase, "ended");
});
