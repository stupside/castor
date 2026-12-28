import { Code, ConnectError } from "@connectrpc/connect";
import type { WatchResponseValid } from "@/gen/castor/v1/cast_pb";
import type { WatchEvent } from "./watch-state";

const retryMs = 3000;

// Reports a cast until it ends or the server no longer knows it; a dropped stream reconnects.
export async function followCast(
  watch: () => AsyncIterable<WatchResponseValid>,
  report: (event: WatchEvent) => void,
  signal: AbortSignal,
) {
  while (!signal.aborted) {
    try {
      for await (const { update } of watch()) {
        if (signal.aborted) return;
        if (update.case === "ended") {
          report({ type: "ended", ended: update.value });
          return;
        }
        if (update.case === "status") {
          report({ type: "status", status: update.value });
        }
      }
      // A successful transport close is not a completed cast: only Ended is.
      throw new ConnectError(
        "The status stream closed before the cast ended",
        Code.Unavailable,
      );
    } catch (error) {
      if (signal.aborted) return;
      // The server forgets a cast a while after it ends, so no reconnect finds it.
      if (ConnectError.from(error).code === Code.NotFound) {
        report({ type: "gone" });
        return;
      }
      report({ type: "lost", error });
    }
    await new Promise((r) => setTimeout(r, retryMs));
  }
}
