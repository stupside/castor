import assert from "node:assert/strict";
import test from "node:test";
import { browser, endpoint } from "./watch-fixture.mjs";

// Run in isolation because the clock is accelerated for this entire process.
test("a stream quiet for ten minutes stays open", async (t) => {
  const realTimeout = globalThis.setTimeout;
  const url = await endpoint(t, async function* () {
    yield { value: "paused" };
    await new Promise((resolve) => realTimeout(resolve, 1500));
    yield { value: "playing" };
  });
  t.mock.method(globalThis, "setTimeout", (callback, ms, ...args) =>
    realTimeout(callback, ms / 1000, ...args),
  );
  const updates = await Array.fromAsync(browser(url).watch({}));
  assert.deepEqual(
    updates.map((update) => update.value),
    ["paused", "playing"],
  );
});
