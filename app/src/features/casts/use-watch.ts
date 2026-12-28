import { createClient } from "@connectrpc/connect";
import { useEffect, useReducer } from "react";
import { CastService, WatchResponseSchema } from "@/gen/castor/v1/cast_pb";
import { browserTransport } from "@/lib/browser";
import { valid } from "@/lib/valid";
import { followCast } from "./follow-cast";
import { watchState } from "./watch-state";

const client = createClient(CastService, browserTransport);

async function* validUpdates(castId: string, signal: AbortSignal) {
  for await (const message of client.watch({ castId }, { signal })) {
    yield valid(WatchResponseSchema, message);
  }
}

export function useWatch(castId: string) {
  const [watch, dispatch] = useReducer(watchState, { phase: "watching" });
  useEffect(() => {
    const abort = new AbortController();
    void followCast(
      () => validUpdates(castId, abort.signal),
      dispatch,
      abort.signal,
    );
    return () => abort.abort();
  }, [castId]);
  return watch;
}
