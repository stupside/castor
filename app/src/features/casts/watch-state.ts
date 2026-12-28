import type { CastStatusValid, EndedValid } from "@/gen/castor/v1/cast_pb";

export type WatchState =
  | { phase: "watching"; status?: CastStatusValid }
  | { phase: "ended"; status?: CastStatusValid; ended: EndedValid }
  | { phase: "lost"; status?: CastStatusValid; error: unknown }
  | { phase: "gone"; status?: CastStatusValid };

export type WatchEvent =
  | { type: "status"; status: CastStatusValid }
  | { type: "ended"; ended: EndedValid }
  | { type: "lost"; error: unknown }
  | { type: "gone" };

// Ended and gone are final; a lost stream is back with its next update.
export function watchState(state: WatchState, event: WatchEvent): WatchState {
  if (state.phase === "ended" || state.phase === "gone") return state;
  switch (event.type) {
    case "status":
      return { phase: "watching", status: event.status };
    case "ended":
      return { phase: "ended", status: state.status, ended: event.ended };
    case "lost":
      return { phase: "lost", status: state.status, error: event.error };
    case "gone":
      return { phase: "gone", status: state.status };
  }
}
