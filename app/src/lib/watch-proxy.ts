import { once } from "node:events";
import http, {
  type IncomingHttpHeaders,
  type IncomingMessage,
} from "node:http";
import https from "node:https";
import { Readable } from "node:stream";
import type { DescMethodServerStreaming } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { encodeEnvelope } from "@connectrpc/connect/protocol";
import {
  contentTypeStreamProto,
  createEndStreamSerialization,
  endStreamFlag,
} from "@connectrpc/connect/protocol-connect";
import { context, propagation } from "@opentelemetry/api";

const protocolHeaders = [
  "content-type",
  "connect-protocol-version",
  "connect-timeout-ms",
  "connect-content-encoding",
  "connect-accept-encoding",
];

function copyProtocolHeaders(from: IncomingHttpHeaders) {
  const headers = new Headers();
  for (const name of protocolHeaders) {
    const value = from[name];
    if (typeof value === "string") headers.set(name, value);
  }
  return headers;
}

// A browser follows server streams through here; every other call runs in a server action.
export async function proxyWatch(
  method: DescMethodServerStreaming,
  req: Request,
  api: { url: string; token: string },
): Promise<Response> {
  const headers = copyProtocolHeaders(Object.fromEntries(req.headers));
  propagation.inject(context.active(), headers, {
    set: (carrier, key, value) => carrier.set(key, value),
  });
  headers.set("accept-encoding", "identity");
  if (api.token) headers.set("authorization", `Bearer ${api.token}`);

  try {
    const url = `${api.url.replace(/\/+$/, "")}/${method.parent.typeName}/${method.name}`;
    const body = Buffer.from(await req.arrayBuffer());
    // Not fetch: it cuts a stream that stays quiet for five minutes, as a paused cast's does.
    const { request } = url.startsWith("https:") ? https : http;
    const upstream = request(url, {
      method: "POST",
      headers: Object.fromEntries(headers),
      signal: req.signal,
    });
    upstream.end(body);
    const [response]: IncomingMessage[] = await once(upstream, "response");
    const status = response.statusCode ?? 502;
    if (
      (status >= 300 && status < 400) ||
      response.headers["content-encoding"]
    ) {
      response.destroy();
      return unavailable(req.headers.get("content-type"));
    }
    const responseHeaders = copyProtocolHeaders(response.headers);
    responseHeaders.set("cache-control", "no-store");
    responseHeaders.set("x-accel-buffering", "no");
    return new Response(
      Readable.toWeb(response) as ReadableStream<Uint8Array>,
      { status, headers: responseHeaders },
    );
  } catch {
    return unavailable(req.headers.get("content-type"));
  }
}

// A stream's client reads an error only from the message that ends the stream, never from a failed response's body.
function unavailable(contentType: string | null): Response {
  const end = createEndStreamSerialization({}).serialize({
    metadata: new Headers(),
    error: new ConnectError("the Castor API is unreachable", Code.Unavailable),
  });
  return new Response(encodeEnvelope(endStreamFlag, end), {
    headers: {
      "content-type": contentType ?? contentTypeStreamProto,
      "cache-control": "no-store",
    },
  });
}
