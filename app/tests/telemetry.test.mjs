import assert from "node:assert/strict";
import test from "node:test";
import { context, trace } from "@opentelemetry/api";
import { register } from "../instrumentation.ts";
import { browser, endpoint, serve } from "./watch-fixture.mjs";

test("initialization exports traces and propagates the active trace through Watch", async (t) => {
  const exports = [];
  let parent;
  const collector = await serve(t, async (req, res) => {
    const chunks = [];
    for await (const chunk of req) chunks.push(chunk);
    if (req.url === "/otel/v1/traces")
      exports.push(JSON.parse(Buffer.concat(chunks).toString()));
    res.setHeader("Content-Type", "application/json");
    res.end("{}");
  });
  const url = await endpoint(t, async function* (request, ctx) {
    parent = ctx.requestHeader.get("traceparent");
    yield request;
  });
  process.env.OTEL_EXPORTER_OTLP_ENDPOINT = `${collector}/otel`;
  process.env.OTEL_EXPORTER_OTLP_PROTOCOL = "http/json";
  register();
  const span = trace.getTracer("castor-test").startSpan("watch-test");
  await context.with(trace.setSpan(context.active(), span), async () => {
    await Array.fromAsync(browser(url).watch({}));
  });
  span.end();
  await trace.getTracerProvider().getDelegate().forceFlush();
  assert.equal(
    parent,
    `00-${span.spanContext().traceId}-${span.spanContext().spanId}-01`,
  );
  assert.equal(exports.length, 1);
  assert.equal(
    exports[0].resourceSpans[0].scopeSpans[0].spans[0].name,
    "watch-test",
  );
});
