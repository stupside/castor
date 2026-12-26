import type {
  DescMessage,
  DescMethodServerStreaming,
  MessageShape,
} from "@bufbuild/protobuf";
import {
  type CallOptions,
  Code,
  ConnectError,
  createConnectRouter,
} from "@connectrpc/connect";
import { createFetchHandler } from "@connectrpc/connect/protocol";
import { createConnectTransport } from "@connectrpc/connect-node";
import { context, propagation } from "@opentelemetry/api";

export function apiTransport(
  api: { url: string; token: string },
  authorize: () => Promise<void>,
) {
  return createConnectTransport({
    baseUrl: api.url,
    httpVersion: "1.1",
    interceptors: [
      (next) => async (req) => {
        await authorize();
        if (api.token) req.header.set("authorization", `Bearer ${api.token}`);
        propagation.inject(context.active(), req.header, {
          set: (headers, key, value) => headers.set(key, value),
        });
        return next(req);
      },
    ],
  });
}

// Each route implements one RPC using the same client as server actions.
export function watchRoute<I extends DescMessage, O extends DescMessage>(
  method: DescMethodServerStreaming<I, O>,
  watch: (
    request: MessageShape<I>,
    options: CallOptions,
  ) => AsyncIterable<MessageShape<O>>,
) {
  const router = createConnectRouter({ grpc: false, grpcWeb: false });
  router.rpc(method, async function* (request, ctx) {
    ctx.responseHeader.set("cache-control", "no-store");
    ctx.responseHeader.set("x-accel-buffering", "no");
    try {
      yield* watch(request, { signal: ctx.signal, timeoutMs: ctx.timeoutMs() });
    } catch (error) {
      if (error instanceof ConnectError && error.isWireError) throw error;
      throw new ConnectError("the Castor API is unreachable", Code.Unavailable);
    }
  });
  return createFetchHandler(router.handlers[0]);
}
