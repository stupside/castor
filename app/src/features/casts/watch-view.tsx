"use client";

import * as stylex from "@stylexjs/stylex";
import { Badge } from "@/components/badge";
import { Button, ButtonLink } from "@/components/button";
import { Card } from "@/components/card";
import { CopyButton } from "@/components/copy-button";
import { Row, Stack } from "@/components/layout";
import { Notice } from "@/components/notice";
import { Page } from "@/components/page";
import { Steps, type StepState } from "@/components/steps";
import { Mono } from "@/components/text";
import { color, text } from "@/components/tokens.stylex";
import { FailureCode, type EndedValid } from "@/gen/castor/v1/cast_pb";
import { RecoveryAction } from "@/gen/castor/v1/revision_pb";
import { Controls } from "./controls";
import { journey, stateBadge } from "./labels";
import { StopButton } from "./stop-button";
import { useWatch } from "./use-watch";
import type { WatchState } from "./watch-state";

const recoveryActions: Record<RecoveryAction, string> = {
  [RecoveryAction.UNSPECIFIED]: "unspecified",
  [RecoveryAction.SWITCH_CANDIDATE]: "switched stream",
  [RecoveryAction.DECODE_AXIS]: "changed decoding",
  [RecoveryAction.RELAX_READ]: "relaxed reading",
  [RecoveryAction.SERVE_INSTEAD]: "relayed through castor",
  [RecoveryAction.STAY]: "stayed",
  [RecoveryAction.SOFTWARE_ENCODE]: "encoded in software",
};

const failures: Record<FailureCode, string> = {
  [FailureCode.UNSPECIFIED]: "Failed",
  [FailureCode.PLAYBACK_FAILED]: "Playback failed",
  [FailureCode.DEVICE_UNREACHABLE]: "Device unreachable",
  [FailureCode.EXTRACTION_FAILED]: "No video found",
  [FailureCode.SERVER_SHUTDOWN]: "Server shut down",
  [FailureCode.INTERNAL]: "Internal error",
};

type Result = EndedValid["result"]["case"];

const endings = {
  completed: { label: "Completed", tone: "success", live: false },
  stopped: { label: "Stopped", tone: "neutral", live: false },
  failed: { label: "Failed", tone: "danger", live: false },
} as const satisfies Record<NonNullable<Result>, ReturnType<typeof stateBadge>>;

const gone = { label: "Gone", tone: "neutral", live: false } as const;

const disconnected = {
  label: "Disconnected",
  tone: "danger",
  live: false,
} as const;

export function WatchView({
  castId,
  device,
  source,
}: {
  castId: string;
  device?: string;
  source?: string;
}) {
  const { watch, reconnect } = useWatch(castId);

  const ended = watch.phase === "ended" ? watch.ended.result : undefined;
  const lost = watch.phase === "lost";
  const watching = watch.phase === "watching";
  const state = watch.status?.state;
  const casting = state?.case === "casting" ? state.value : undefined;
  const progress =
    state?.case === "measuring" || state?.case === "casting"
      ? state.value
      : undefined;
  const at = Math.max(
    0,
    journey.findIndex((j) => j.state === state?.case),
  );
  const badge = watchBadge(watch);

  return (
    <Page
      title={
        <>
          {device ?? "Cast"}
          <Badge tone={badge.tone} live={badge.live}>
            {badge.label}
          </Badge>
        </>
      }
      description={
        source && (
          <>
            <Mono>{source}</Mono>
            <CopyButton value={source} label="Copy the source link" />
          </>
        )
      }
      actions={
        <ButtonLink href="/" variant="ghost" size="sm">
          All casts
        </ButtonLink>
      }
    >
      <Stack gap="xl">
        <Card title="Progress">
          <Stack>
            <Steps
              steps={journey.map((j, i) => ({
                label: j.label,
                state: stepState(i, at, ended?.case, watching),
              }))}
            />
            {progress && progress.streams > 0 && (
              <p sx={styles.fine}>
                {progress.streams} streams found
                {progress.castable !== undefined &&
                  `, ${progress.castable} playable`}
                {casting &&
                  casting.attempt > 1 &&
                  ` · attempt ${casting.attempt}`}
              </p>
            )}
            {casting?.revision && (
              <p sx={styles.fine}>
                Changed plan: {recoveryActions[casting.revision.action]},{" "}
                {casting.revision.why}
              </p>
            )}
          </Stack>
        </Card>

        {ended?.case === "failed" && (
          <Notice tone="danger">
            <strong>{failures[ended.value.code]}</strong>
            {ended.value.message}
          </Notice>
        )}
        {ended?.case === "completed" && (
          <Notice>
            Castor finished its work. The video may still be playing on the
            device.
          </Notice>
        )}
        {ended?.case === "stopped" && <Notice>Stopped.</Notice>}
        {watch.phase === "gone" && (
          <Notice>
            Castor no longer knows this cast. It forgets one a few minutes after
            it ends.
          </Notice>
        )}
        {watch.phase === "lost" && (
          <Notice tone="danger">
            <strong>Lost the status stream</strong>
            {watch.error}. Playback may still be running; reconnect to check.
          </Notice>
        )}

        {watching ? (
          <Card title="Playback" actions={<StopButton castId={castId} />}>
            {casting?.playhead ? (
              <Controls castId={castId} playhead={casting.playhead} />
            ) : (
              <p sx={styles.fine}>
                {casting
                  ? "Waiting for the device to say where it plays."
                  : "Controls appear once the device plays."}
              </p>
            )}
          </Card>
        ) : (
          <Row>
            {lost && (
              <Button variant="primary" icon="refresh" onClick={reconnect}>
                Reconnect
              </Button>
            )}
            <ButtonLink
              href="/casts/new"
              variant={lost ? "secondary" : "primary"}
            >
              Cast something else
            </ButtonLink>
          </Row>
        )}
      </Stack>
    </Page>
  );
}

function watchBadge(watch: WatchState) {
  switch (watch.phase) {
    case "watching":
      return stateBadge(watch.status);
    case "ended": {
      const result = watch.ended.result.case;
      return result ? endings[result] : stateBadge(watch.status);
    }
    case "gone":
      return gone;
    case "lost":
      return disconnected;
  }
}

function stepState(
  i: number,
  at: number,
  result: Result | undefined,
  live: boolean,
): StepState {
  if (i < at || result === "completed") return "done";
  if (i > at) return "todo";
  if (result === "failed") return "failed";
  return live ? "current" : "todo";
}

const styles = stylex.create({
  fine: { fontSize: text.sm, color: color.inkMuted },
});
