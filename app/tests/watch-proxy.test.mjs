import assert from "node:assert/strict";
import { once } from "node:events";
import { createServer } from "node:http";
import test from "node:test";
import { gzipSync } from "node:zlib";
import { Code } from "@connectrpc/connect";
import {
  endStreamFlag,
  endStreamFromJson,
} from "@connectrpc/connect/protocol-connect";
import { proxyWatch } from "../src/lib/watch-proxy.ts";

// endedWith is the error a stream's client reads from the message ending response.
async function endedWith(response) {
  assert.equal(response.status, 200);
  const frame = new Uint8Array(await response.arrayBuffer());
  assert.equal(frame[0] & endStreamFlag, endStreamFlag);
  return endStreamFromJson(frame.subarray(5)).error;
}

const watch = { name: "Watch", parent: { typeName: "castor.v1.CastService" } };

async function serve(t, handler) {
  const server = createServer(handler);
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  t.after(async () => {
    server.closeAllConnections();
    await new Promise((resolve) => server.close(resolve));
  });
  return `http://127.0.0.1:${server.address().port}`;
}

function request(options = {}) {
  return new Request("http://castor.test/rpc/api/castor.v1.CastService/Watch", {
    method: "POST",
    body: new Uint8Array([0, 0, 0, 0, 1, 7]),
    headers: {
      "content-type": "application/connect+proto",
      "connect-protocol-version": "1",
    },
    ...options,
  });
}

test("the watch proxy relays bytes with server credentials and strips browser credentials and private HTTP headers", async (t) => {
  const payload = new Uint8Array([0, 0, 0, 0, 2, 8, 1]);
  let received;
  const url = await serve(t, async (req, res) => {
    const chunks = [];
    for await (const chunk of req) chunks.push(chunk);
    received = {
      path: req.url,
      headers: req.headers,
      body: Buffer.concat(chunks),
    };
    res.writeHead(200, {
      "content-type": "application/connect+proto",
      "set-cookie": "api-session=private",
      "access-control-allow-origin": "*",
      "x-private": "secret",
    });
    res.end(payload);
  });
  const response = await proxyWatch(
    watch,
    request({
      headers: {
        "content-type": "application/connect+proto",
        "connect-protocol-version": "1",
        authorization: "Bearer browser-token",
        cookie: "browser-session=private",
        "x-forwarded-host": "attacker.test",
        "accept-encoding": "gzip",
      },
    }),
    { url: `${url}/`, token: "server-token" },
  );
  assert.deepEqual(new Uint8Array(await response.arrayBuffer()), payload);
  assert.equal(received.path, "/castor.v1.CastService/Watch");
  assert.equal(received.headers.authorization, "Bearer server-token");
  assert.equal(received.headers.cookie, undefined);
  assert.equal(received.headers["x-forwarded-host"], undefined);
  assert.equal(received.headers["accept-encoding"], "identity");
  assert.equal(received.headers["content-type"], "application/connect+proto");
  assert.equal(received.headers["connect-protocol-version"], "1");
  assert.deepEqual(received.body, Buffer.from([0, 0, 0, 0, 1, 7]));
  for (const name of [
    "set-cookie",
    "access-control-allow-origin",
    "x-private",
  ]) {
    assert.equal(response.headers.get(name), null, name);
  }
  assert.equal(
    response.headers.get("content-type"),
    "application/connect+proto",
  );
  assert.equal(response.headers.get("cache-control"), "no-store");
});

test("a watch redirect is refused before credentials reach another endpoint", async (t) => {
  const paths = [];
  const url = await serve(t, (req, res) => {
    paths.push(req.url);
    if (req.url === "/castor.v1.CastService/Watch")
      res.writeHead(307, { location: "/other" });
    res.end();
  });
  const response = await proxyWatch(watch, request(), {
    url,
    token: "server-token",
  });
  assert.deepEqual(paths, ["/castor.v1.CastService/Watch"]);
  assert.equal((await endedWith(response)).code, Code.Unavailable);
});

test("a reply compressed against the request is refused, not relayed as noise", async (t) => {
  const url = await serve(t, (req, res) => {
    res.writeHead(200, {
      "content-type": "application/connect+proto",
      "content-encoding": "gzip",
    });
    res.end(gzipSync(new Uint8Array([0, 0, 0, 0, 0])));
  });
  const response = await proxyWatch(watch, request(), { url, token: "" });
  assert.equal((await endedWith(response)).code, Code.Unavailable);
});

test("a watch cut mid-stream fails instead of ending cleanly", async (t) => {
  const url = await serve(t, (req, res) => {
    res.writeHead(200, { "content-type": "application/connect+proto" });
    res.write(new Uint8Array([0, 0, 0, 0, 0]));
    setTimeout(() => req.socket.resetAndDestroy(), 50);
  });
  const response = await proxyWatch(watch, request(), { url, token: "" });
  await assert.rejects(response.arrayBuffer());
});

for (const cancelVia of ["response body", "request signal"]) {
  test(
    `cancelling the ${cancelVia} closes a quiet upstream watch`,
    { timeout: 5000 },
    async (t) => {
      let closed;
      const disconnected = new Promise((resolve) => {
        closed = resolve;
      });
      const url = await serve(t, (req, res) => {
        res.once("close", closed);
        res.writeHead(200, { "content-type": "application/connect+proto" });
        res.write(new Uint8Array([0, 0, 0, 0, 0]));
      });
      const abort = new AbortController();
      const response = await proxyWatch(
        watch,
        request({ signal: abort.signal }),
        {
          url,
          token: "",
        },
      );
      const reader = response.body.getReader();
      assert.equal((await reader.read()).done, false);
      if (cancelVia === "response body") await reader.cancel();
      else {
        abort.abort();
        await assert.rejects(reader.read());
      }
      await disconnected;
    },
  );
}

test("an unavailable API returns a usable error without exposing the server token", async (t) => {
  const url = await serve(t, (req) => req.socket.destroy());
  const response = await proxyWatch(
    watch,
    request({ headers: { authorization: "Bearer browser-token" } }),
    { url, token: "secret-server-token" },
  );
  const error = await endedWith(response);
  assert.equal(error.code, Code.Unavailable);
  assert.equal(error.message.includes("secret-server-token"), false);
});
