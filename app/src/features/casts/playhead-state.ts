// The device's last report and the time played since it, on the browser's clock.
export type Elapsed = { from: number; ms: number };

// elapsedAfter adds delta of play to what was played since position was reported; a new report starts over.
export function elapsedAfter(
  elapsed: Elapsed,
  position: number,
  delta: number,
): Elapsed {
  return {
    from: position,
    ms: (elapsed.from === position ? elapsed.ms : 0) + delta,
  };
}

// livePosition is where the device plays now, in whole milliseconds as a seek takes it: its last report and the time played since.
export function livePosition(elapsed: Elapsed, position: number): number {
  return elapsed.from === position
    ? position + Math.round(elapsed.ms)
    : position;
}

// The duration is the exclusive end of the media. Seeks use whole milliseconds.
export function seekPosition(to: number, duration?: number): number {
  return Math.max(
    0,
    Math.min(to, duration === undefined ? Infinity : duration - 1),
  );
}

// A seek asked of the device: which request, where to, its last report before, and whether that request was answered.
export type Seek = {
  request: number;
  to: number;
  from: number;
  answered: boolean;
};

// seekShown is the seek still shown at the last report, none without one; only the first new report after the answer is the stream it moved to.
export function seekShown(
  seek: Seek | undefined,
  position: number | undefined,
): Seek | undefined {
  if (position === undefined) return undefined;
  if (!seek || seek.from === position) return seek;
  return seek.answered ? undefined : { ...seek, from: position };
}
