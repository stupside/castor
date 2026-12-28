import assert from "node:assert/strict";
import test from "node:test";
import { stateBadge } from "../src/features/casts/labels.ts";

test("a cast paused on a device that reports no position shows as paused", () => {
  const casting = (value) => ({ state: { case: "casting", value } });
  assert.equal(stateBadge(casting({ paused: true })).label, "Paused");
  assert.equal(stateBadge(casting({ paused: false })).label, "Playing");
});
