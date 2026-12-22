import assert from "node:assert/strict";
import { once } from "node:events";
import { createServer } from "node:http";
import test from "node:test";
import { proxyWatch } from "../src/lib/watch-proxy.ts";

// Alone in its file: Node's fetch keeps the first clock it is given for the whole process.
test("a stream quiet for ten minutes stays open", async (t) => {
  const realTimeout = globalThis.setTimeout;
  const server = createServer((_, res) => {
    res.writeHead(200, { "content-type": "application/connect+proto" });
    res.write(new Uint8Array([1]));
    realTimeout(() => res.end(new Uint8Array([2])), 1500);
  });
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  t.after(() => {
    server.closeAllConnections();
    server.close();
  });
  t.mock.method(globalThis, "setTimeout", (callback, ms, ...args) =>
    realTimeout(callback, ms / 1000, ...args),
  );

  const response = await proxyWatch(
    { name: "Watch", parent: { typeName: "castor.v1.CastService" } },
    new Request("http://castor.test", { method: "POST" }),
    { url: `http://127.0.0.1:${server.address().port}`, token: "" },
  );
  assert.deepEqual(
    new Uint8Array(await response.arrayBuffer()),
    new Uint8Array([1, 2]),
  );
});
