import { once } from "node:events";
import { createServer } from "node:http";
import { StringValueSchema } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { connectNodeAdapter } from "@connectrpc/connect-node";
import { createConnectTransport } from "@connectrpc/connect-web";
import { apiTransport, unaryRoute, watchRoute } from "../src/lib/api.ts";

const watch = {
  name: "Watch",
  localName: "watch",
  methodKind: "server_streaming",
  parent: { typeName: "castor.v1.CastService" },
  input: StringValueSchema,
  output: StringValueSchema,
};
const stop = {
  name: "Stop",
  localName: "stop",
  methodKind: "unary",
  parent: { typeName: "castor.v1.CastService" },
  input: StringValueSchema,
  output: StringValueSchema,
};
const service = { methods: [watch, stop] };

export async function serve(t, handler) {
  const server = createServer(handler);
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  t.after(async () => {
    server.closeAllConnections();
    await new Promise((resolve) => server.close(resolve));
  });
  return `http://127.0.0.1:${server.address().port}`;
}

export function endpoint(t, implementation, method = watch) {
  return serve(
    t,
    connectNodeAdapter({
      routes(router) {
        router.rpc(method, implementation);
      },
    }),
  );
}

export function stopEndpoint(t, implementation) {
  return endpoint(t, implementation, stop);
}

function api(url, { token = "", authorize = async () => {} } = {}) {
  return createClient(service, apiTransport({ url, token }, authorize));
}

export function route(url, options) {
  return watchRoute(watch, api(url, options).watch);
}

export function stopRoute(url, options) {
  return unaryRoute(stop, api(url, options).stop);
}

export function browser(url, options = {}) {
  const { handle = route(url, options) } = options;
  return createClient(
    service,
    createConnectTransport({
      baseUrl: "http://castor.test/rpc/api",
      useBinaryFormat: options.binary,
      async fetch(url, init) {
        const response = await handle(new Request(url, init));
        options.onResponse?.(response);
        return response;
      },
    }),
  );
}
