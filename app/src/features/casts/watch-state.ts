import { Code } from "@connectrpc/connect";
import type { CastStatusValid, EndedValid } from "@/gen/castor/v1/cast_pb";

export type WatchState =
  | { phase: "watching"; status?: CastStatusValid }
  | { phase: "ended"; status?: CastStatusValid; ended: EndedValid }
  | { phase: "lost"; status?: CastStatusValid; error: string }
  | { phase: "gone"; status?: CastStatusValid };

type WatchEvent =
  | { type: "restart" }
  | { type: "status"; status: CastStatusValid }
  | { type: "ended"; ended: EndedValid }
  | { type: "lost"; code: Code; error: string };

// Only a restart leaves an outcome; a later failure never overrides Ended.
export function watchState(state: WatchState, event: WatchEvent): WatchState {
  if (event.type === "restart") return { phase: "watching" };
  if (state.phase !== "watching") return state;
  switch (event.type) {
    case "status":
      return { phase: "watching", status: event.status };
    case "ended":
      return { phase: "ended", status: state.status, ended: event.ended };
    case "lost":
      // The server forgets a cast a while after it ends, so no reconnect finds it.
      if (event.code === Code.NotFound)
        return { phase: "gone", status: state.status };
      return { phase: "lost", status: state.status, error: event.error };
  }
}
