"use client";

import { durationMs } from "@bufbuild/protobuf/wkt";
import * as stylex from "@stylexjs/stylex";
import {
  useEffect,
  useEffectEvent,
  useRef,
  useState,
  useTransition,
} from "react";
import { Button } from "@/components/button";
import { Row, Stack } from "@/components/layout";
import { Slider } from "@/components/slider";
import { Kbd } from "@/components/text";
import { toast } from "@/components/toast";
import { color, space, text } from "@/components/tokens.stylex";
import type { PlayheadValid } from "@/gen/castor/v1/cast_pb";
import { pauseAction, resumeAction, seekAction } from "./actions";
import { clock } from "./labels";
import { useLivePosition } from "./live-playhead";
import { type Seek, seekPosition, seekShown } from "./playhead-state";

const jumpMs = 10_000;

export function Controls({
  castId,
  reportedPaused,
  playhead,
}: {
  castId: string;
  reportedPaused: boolean;
  playhead?: PlayheadValid;
}) {
  // Without a playhead, 0 stands still and nothing shows or seeks from it.
  const position = playhead ? durationMs(playhead.position) : 0;
  const duration = playhead?.duration
    ? durationMs(playhead.duration)
    : undefined;
  const [, startTransition] = useTransition();

  // What was asked shows at once and holds until the device reports it.
  const [wantPaused, setWantPaused] = useState<boolean>();
  if (wantPaused !== undefined && wantPaused === reportedPaused) {
    setWantPaused(undefined);
  }
  const [seek, setSeek] = useState<Seek>();
  const seeks = useRef(0);
  const shownSeek = seekShown(seek, playhead && position);
  if (shownSeek !== seek) setSeek(shownSeek);
  const [drag, setDrag] = useState<number>();
  // The slider leaves with the playhead, so nothing else ends its drag.
  if (!playhead && drag !== undefined) setDrag(undefined);

  const paused = wantPaused ?? reportedPaused;
  const live = useLivePosition(
    position,
    paused || !!seek || !playhead,
    duration,
  );
  const shown = drag ?? seek?.to ?? live;

  const toggle = () => {
    const next = !paused;
    setWantPaused(next);
    startTransition(async () => {
      const error = await (next ? pauseAction : resumeAction)(castId);
      if (error) {
        setWantPaused(undefined);
        toast(`Couldn’t ${next ? "pause" : "resume"}: ${error}`, "danger");
      }
    });
  };
  const commit = (target: number) => {
    const to = seekPosition(target, duration);
    setDrag(undefined);
    seeks.current += 1;
    const request = seeks.current;
    setSeek({ request, to, from: position, answered: false });
    startTransition(async () => {
      const error = await seekAction(castId, to);
      if (error) {
        setSeek((s) => (s?.request === request ? undefined : s));
        toast(`Couldn’t seek: ${error}`, "danger");
        return;
      }
      setSeek((s) => (s?.request === request ? { ...s, answered: true } : s));
    });
  };
  const jump = (delta: number) => commit(shown + delta);

  const onKey = useEffectEvent((e: KeyboardEvent) => {
    if (e.repeat || e.metaKey || e.ctrlKey || e.altKey || e.defaultPrevented)
      return;
    // This page stays mounted under a sheet opened over it.
    if (document.querySelector("dialog[open]")) return;
    // A text field keeps every key, a focused button the Space that presses it.
    const target = e.target instanceof Element ? e.target : null;
    const takenByControl =
      target?.closest("input, textarea, select") ||
      (e.key === " " && target?.closest("button"));
    if (takenByControl) return;
    const action = {
      " ": toggle,
      k: toggle,
      ...(playhead && {
        ArrowLeft: () => jump(-jumpMs),
        j: () => jump(-jumpMs),
        ArrowRight: () => jump(jumpMs),
        l: () => jump(jumpMs),
      }),
    }[e.key];
    if (!action) return;
    e.preventDefault();
    action();
  });
  useEffect(() => {
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  return (
    <Stack gap="xl">
      {playhead && (
        <Stack gap="sm">
          <div sx={styles.clock}>
            <span sx={styles.now}>{clock(shown)}</span>
            {duration && (
              <span sx={styles.fine}>
                −{clock(Math.max(0, duration - shown))}
              </span>
            )}
          </div>
          {duration && (
            <Slider
              label="Position"
              value={shown}
              max={duration}
              step={1000}
              keyStep={jumpMs}
              pageStep={60_000}
              format={clock}
              onChange={setDrag}
              onCommit={commit}
              onCancel={() => setDrag(undefined)}
            />
          )}
        </Stack>
      )}
      <Row
        sx={styles.centered}
        onClick={(e) => {
          // A button pressed by pointer gives focus back, so Space plays or pauses instead of pressing it again.
          if (e.detail > 0 && e.target instanceof Element) {
            e.target.closest("button")?.blur();
          }
        }}
      >
        {playhead && (
          <Button icon="back" onClick={() => jump(-jumpMs)}>
            10s
          </Button>
        )}
        <Button
          variant="primary"
          icon={paused ? "play" : "pause"}
          onClick={toggle}
        >
          {paused ? "Resume" : "Pause"}
        </Button>
        {playhead && (
          <Button icon="forward" onClick={() => jump(jumpMs)}>
            10s
          </Button>
        )}
      </Row>
      <p sx={styles.keys}>
        <span sx={styles.key}>
          <Kbd>Space</Kbd> play or pause
        </span>
        {playhead && (
          <span sx={styles.key}>
            <Kbd>←</Kbd>
            <Kbd>→</Kbd> 10 seconds
          </span>
        )}
      </p>
    </Stack>
  );
}

const styles = stylex.create({
  fine: { fontSize: text.sm, color: color.inkMuted },
  clock: {
    display: "flex",
    alignItems: "baseline",
    justifyContent: "space-between",
    gap: space.sm,
    fontVariantNumeric: "tabular-nums",
  },
  now: {
    fontSize: text.xxl,
    fontWeight: 600,
    letterSpacing: "-0.02em",
    color: color.ink,
  },
  centered: { justifyContent: "center" },
  keys: {
    display: "flex",
    flexWrap: "wrap",
    justifyContent: "center",
    gap: space.lg,
    fontSize: text.xs,
    color: color.inkMuted,
  },
  key: { display: "inline-flex", alignItems: "center", gap: space.xs },
});
