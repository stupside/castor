import assert from "node:assert/strict";
import test from "node:test";
import { Code } from "@connectrpc/connect";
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
    watchState(state, {
      type: "lost",
      code: Code.Unavailable,
      error: "late failure",
    }),
    state,
  );
  assert.equal(watchState(state, { type: "status", status: {} }), state);
});

test("reconnecting clears the previous outcome and accepts fresh status", () => {
  const lost = watchState(
    { phase: "watching" },
    { type: "lost", code: Code.Unavailable, error: "offline" },
  );
  assert.equal(lost.phase, "lost");
  const watching = watchState(lost, { type: "restart" });
  assert.deepEqual(watching, { phase: "watching" });
  const status = { state: { case: "measuring" } };
  assert.deepEqual(watchState(watching, { type: "status", status }), {
    phase: "watching",
    status,
  });
});

test("a cast the server no longer knows is gone, not a connection to retry", () => {
  const state = watchState(
    { phase: "watching" },
    { type: "lost", code: Code.NotFound, error: 'no cast "old"' },
  );
  assert.equal(state.phase, "gone");
});
