import assert from "node:assert/strict";
import test from "node:test";
import { toBinary } from "@bufbuild/protobuf";
import { durationFromMs, DurationSchema } from "@bufbuild/protobuf/wkt";
import {
  elapsedAfter,
  livePosition,
  seekPosition,
  seekShown,
} from "../src/features/casts/playhead-state.ts";

test("the End key and jumps stay inside the playable interval", () => {
  assert.equal(seekPosition(60_220, 60_220), 60_219);
  assert.equal(seekPosition(65_000, 60_220), 60_219);
  assert.equal(seekPosition(1, 1), 0);
  assert.equal(seekPosition(-500), 0);
  assert.equal(seekPosition(65_000), 65_000);
});

test("a seek holds over reports of the stream it leaves until its answer", () => {
  const asked = { request: 1, to: 600_000, from: 40_000, answered: false };
  const before = seekShown(asked, 45_000);
  assert.equal(
    before?.to,
    600_000,
    "a report before the answer cleared the seek",
  );
  const answered = { ...before, answered: true };
  assert.equal(seekShown(answered, 45_000), answered);
  assert.equal(seekShown(answered, 601_000), undefined);
});

test("a seek leaves with the playhead instead of taking its absence for a report", () => {
  const asked = { request: 1, to: 600_000, from: 40_000, answered: false };
  assert.equal(seekShown(asked, undefined), undefined);
});

test("the clock keeps the time played since the last report across a pause", () => {
  let elapsed = { from: 40_000, ms: 0 };
  elapsed = elapsedAfter(elapsed, 40_000, 3_000);
  assert.equal(
    livePosition(elapsed, 40_000),
    43_000,
    "paused, the clock went back",
  );
  elapsed = elapsedAfter(elapsed, 40_000, 250);
  assert.equal(
    livePosition(elapsed, 40_000),
    43_250,
    "resumed, the clock started over",
  );
  assert.equal(livePosition(elapsedAfter(elapsed, 50_000, 0), 50_000), 50_000);
});

test("a jump from a clock between two milliseconds is a position a seek can send", () => {
  const elapsed = elapsedAfter({ from: 40_000, ms: 0 }, 40_000, 3_250.3);
  const jumped = livePosition(elapsed, 40_000) + 10_000;
  assert.doesNotThrow(() => toBinary(DurationSchema, durationFromMs(jumped)));
});
