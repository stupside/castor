import assert from "node:assert/strict";
import test from "node:test";
import { gzipSync } from "node:zlib";
import { Code, ConnectError } from "@connectrpc/connect";
import {
  browser,
  endpoint,
  route,
  serve,
  stopEndpoint,
  stopRoute,
} from "./watch-fixture.mjs";

test(
  "the browser receives an update before the API ends the stream with NotFound",
  { timeout: 5000 },
  async (t) => {
    const finish = Promise.withResolvers();
    const url = await endpoint(t, async function* () {
      yield { value: "playing" };
      await finish.promise;
      throw new ConnectError("cast expired", Code.NotFound);
    });
    t.after(finish.resolve);
    const updates = browser(url).watch({})[Symbol.asyncIterator]();
    assert.equal((await updates.next()).value.value, "playing");
    finish.resolve();
    await assert.rejects(updates.next(), {
      code: Code.NotFound,
      rawMessage: "cast expired",
    });
  },
);

test("watch authenticates on the server and shares only RPC messages with the browser", async (t) => {
  let received,
    response,
    authorized = 0;
  const url = await endpoint(t, async function* (input, ctx) {
    received = ctx.requestHeader;
    ctx.responseHeader.set("set-cookie", "api-session=private");
    ctx.responseHeader.set("access-control-allow-origin", "*");
    ctx.responseHeader.set("x-private", "secret");
    yield input;
  });
  const client = browser(url + "/", {
    token: "server-token",
    authorize: async () => {
      authorized++;
    },
    onResponse: (res) => {
      response = res;
    },
  });
  const updates = await Array.fromAsync(
    client.watch(
      { value: "cast-id" },
      {
        headers: {
          authorization: "Bearer browser-token",
          cookie: "browser-session=private",
          "x-forwarded-host": "browser.test",
        },
      },
    ),
  );
  assert.equal(authorized, 1);
  assert.equal(updates[0].value, "cast-id");
  assert.equal(received.get("authorization"), "Bearer server-token");
  assert.equal(received.get("cookie"), null);
  assert.equal(received.get("x-forwarded-host"), null);
  for (const name of [
    "set-cookie",
    "access-control-allow-origin",
    "x-private",
  ]) {
    assert.equal(response.headers.get(name), null, name);
  }
  assert.equal(response.headers.get("cache-control"), "no-store");
  assert.equal(response.headers.get("x-accel-buffering"), "no");
});

async function unavailable(url) {
  await assert.rejects(
    Array.fromAsync(browser(url, { token: "secret-server-token" }).watch({})),
    { code: Code.Unavailable, rawMessage: "the Castor API is unreachable" },
  );
}

test("a watch redirect is refused before credentials reach another endpoint", async (t) => {
  const paths = [];
  const url = await serve(t, (req, res) => {
    paths.push(req.url);
    if (req.url === "/castor.v1.CastService/Watch")
      res.writeHead(307, { location: "/other" });
    res.end();
  });
  await unavailable(url);
  assert.deepEqual(paths, ["/castor.v1.CastService/Watch"]);
});

test("a reply explicitly marked as identity is already usable", async (t) => {
  const url = await endpoint(t, async function* (_, ctx) {
    ctx.responseHeader.set("content-encoding", "identity");
    yield { value: "playing" };
  });
  const updates = await Array.fromAsync(
    browser(url, { binary: true }).watch({}),
  );
  assert.equal(updates[0].value, "playing");
});

test("a reply compressed against the request is refused", async (t) => {
  const url = await serve(t, (_, res) => {
    res.writeHead(200, {
      "content-type": "application/connect+proto",
      "content-encoding": "gzip",
    });
    res.end(gzipSync(new Uint8Array([0, 0, 0, 0, 0])));
  });
  await unavailable(url);
});

test("a watch cut mid-stream fails instead of ending cleanly", async (t) => {
  const url = await serve(t, (req, res) => {
    res.writeHead(200, { "content-type": "application/connect+proto" });
    res.write(new Uint8Array([0, 0, 0, 0, 0]));
    setTimeout(() => req.socket.resetAndDestroy(), 50);
  });
  const updates = browser(url).watch({})[Symbol.asyncIterator]();
  assert.equal((await updates.next()).done, false);
  await assert.rejects(updates.next(), { code: Code.Unavailable });
});

for (const cancelVia of ["response body", "request signal"]) {
  test(
    `cancelling the ${cancelVia} closes a quiet upstream watch`,
    { timeout: 5000 },
    async (t) => {
      const disconnected = Promise.withResolvers();
      const url = await serve(t, (_, res) => {
        res.once("close", disconnected.resolve);
        res.writeHead(200, { "content-type": "application/connect+proto" });
        res.write(new Uint8Array([0, 0, 0, 0, 0]));
      });
      const abort = new AbortController();
      const response = await route(url)(
        new Request("http://castor.test/rpc/api/castor.v1.CastService/Watch", {
          method: "POST",
          headers: {
            "content-type": "application/connect+proto",
            "connect-protocol-version": "1",
          },
          body: new Uint8Array(5),
          signal: abort.signal,
        }),
      );
      const reader = response.body.getReader();
      assert.equal((await reader.read()).done, false);
      if (cancelVia === "response body") await reader.cancel();
      else abort.abort();
      await disconnected.promise;
    },
  );
}

test("an unavailable API returns a usable error without exposing the server token", async (t) => {
  const url = await serve(t, (req) => req.socket.destroy());
  await unavailable(url);
});

test("Stop reaches the API with the server's token and none of the browser's", async (t) => {
  let received, stopped, response;
  const url = await stopEndpoint(t, async (input, ctx) => {
    received = ctx.requestHeader;
    stopped = input.value;
    ctx.responseHeader.set("set-cookie", "api-session=private");
    return input;
  });
  const client = browser(url, {
    handle: stopRoute(url, { token: "server-token" }),
    onResponse: (res) => {
      response = res;
    },
  });
  await client.stop(
    { value: "cast-id" },
    { headers: { cookie: "browser-session=private" } },
  );
  assert.equal(stopped, "cast-id");
  assert.equal(received.get("authorization"), "Bearer server-token");
  assert.equal(received.get("cookie"), null);
  assert.equal(response.headers.get("set-cookie"), null);
  assert.equal(response.headers.get("cache-control"), "no-store");
});

test("a refused Stop carries the API's reason, an unreachable API only that", async (t) => {
  const refusing = await stopEndpoint(t, async () => {
    throw new ConnectError('no cast "old"', Code.NotFound);
  });
  await assert.rejects(
    browser(refusing, { handle: stopRoute(refusing) }).stop({}),
    { code: Code.NotFound, rawMessage: 'no cast "old"' },
  );
  const down = await serve(t, (req) => req.socket.destroy());
  await assert.rejects(browser(down, { handle: stopRoute(down) }).stop({}), {
    code: Code.Unavailable,
    rawMessage: "the Castor API is unreachable",
  });
});

test("another site cannot stop a cast with a plain form post", async (t) => {
  let reached = false;
  const url = await stopEndpoint(t, async (input) => {
    reached = true;
    return input;
  });
  const response = await stopRoute(url)(
    new Request("http://castor.test/rpc/api/castor.v1.CastService/Stop", {
      method: "POST",
      headers: { "content-type": "text/plain" },
      body: '"cast-id"',
    }),
  );
  assert.equal(response.status, 415);
  assert.equal(reached, false);
});
