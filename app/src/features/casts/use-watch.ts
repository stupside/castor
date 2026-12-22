import { ConnectError, createClient } from "@connectrpc/connect";
import { useEffect, useReducer, useState } from "react";
import { CastService, WatchResponseSchema } from "@/gen/castor/v1/cast_pb";
import { browserTransport } from "@/lib/browser";
import { describe } from "@/lib/errors";
import { valid } from "@/lib/valid";
import { watchState } from "./watch-state";
import { watchUpdates } from "./watch-updates";

const client = createClient(CastService, browserTransport);

// Follows one cast; a lost stream waits for reconnect.
export function useWatch(castId: string) {
  const [watch, dispatch] = useReducer(watchState, { phase: "watching" });
  const [run, setRun] = useState(0);

  useEffect(() => {
    const abort = new AbortController();
    (async () => {
      try {
        const updates = client.watch({ castId }, { signal: abort.signal });
        for await (const message of watchUpdates(updates, abort.signal)) {
          const { update } = valid(WatchResponseSchema, message);
          if (update.case === "status") {
            dispatch({ type: "status", status: update.value });
          } else if (update.case === "ended") {
            dispatch({ type: "ended", ended: update.value });
          }
        }
      } catch (e) {
        if (!abort.signal.aborted) {
          dispatch({
            type: "lost",
            code: ConnectError.from(e).code,
            error: describe(e),
          });
        }
      }
    })();
    return () => abort.abort();
  }, [castId, run]);

  const reconnect = () => {
    dispatch({ type: "restart" });
    setRun((n) => n + 1);
  };
  return { watch, reconnect };
}
