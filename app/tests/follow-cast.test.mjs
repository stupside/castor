import assert from "node:assert/strict";
import test from "node:test";
import { Code, ConnectError } from "@connectrpc/connect";
import { followCast } from "../src/features/casts/follow-cast.ts";

const status = { state: { case: "casting" } };
const ended = { result: { case: "completed", value: {} } };
const playing = { update: { case: "status", value: status } };
const completed = { update: { case: "ended", value: ended } };

// Each watch takes the next stream, and one too many ends the test; waits pass at once and are recorded.
async function follow(t, streams, abort = new AbortController()) {
  const realTimeout = globalThis.setTimeout;
  const waits = [];
  t.mock.method(globalThis, "setTimeout", (callback, ms) => {
    waits.push(ms);
    return realTimeout(callback, 0);
  });
  const events = [];
  await followCast(
    () => {
      if (!streams.length) abort.abort();
      return streams.shift()();
    },
    (event) => events.push(event),
    abort.signal,
  );
  return { events, waits };
}

test("a dropped stream is followed again until the cast ends", async (t) => {
  const { events, waits } = await follow(t, [
    async function* () {
      yield playing;
      throw new ConnectError("offline", Code.Unavailable);
    },
    async function* () {
      yield playing;
    },
    async function* () {
      yield playing;
      yield completed;
    },
  ]);
  assert.deepEqual(
    events.map((event) => event.error?.rawMessage ?? event.type),
    [
      "status",
      "offline",
      "status",
      "The status stream closed before the cast ended",
      "status",
      "ended",
    ],
  );
  assert.deepEqual(waits, [3000, 3000]);
});

test("Ended releases the stream at once and nothing follows it", async (t) => {
  let released = false;
  const { events } = await follow(t, [
    async function* () {
      try {
        yield playing;
        yield completed;
        throw new Error("should not wait for another update after Ended");
      } finally {
        released = true;
      }
    },
  ]);
  assert.deepEqual(events, [
    { type: "status", status },
    { type: "ended", ended },
  ]);
  assert.equal(released, true);
});

test("a cast the server no longer knows is gone, not a connection to retry", async (t) => {
  const { events, waits } = await follow(t, [
    async function* () {
      throw new ConnectError('no cast "old"', Code.NotFound);
    },
  ]);
  assert.deepEqual(events, [{ type: "gone" }]);
  assert.deepEqual(waits, []);
});

test("a view that is left ignores late updates and reports no lost stream", async (t) => {
  const abort = new AbortController();
  let released = false;
  const { events, waits } = await follow(
    t,
    [
      async function* () {
        try {
          yield playing;
          abort.abort();
          yield completed;
        } finally {
          released = true;
        }
      },
    ],
    abort,
  );
  assert.deepEqual(events, [{ type: "status", status }]);
  assert.deepEqual(waits, []);
  assert.equal(released, true);
});
