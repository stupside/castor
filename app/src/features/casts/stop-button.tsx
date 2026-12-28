"use client";

import { createClient } from "@connectrpc/connect";
import { useState } from "react";
import { Button } from "@/components/button";
import { toast } from "@/components/toast";
import { CastService } from "@/gen/castor/v1/cast_pb";
import { browserTransport } from "@/lib/browser";
import { describe } from "@/lib/errors";

const client = createClient(CastService, browserTransport);

export function StopButton({ castId, size }: { castId: string; size?: "sm" }) {
  const [stopping, setStopping] = useState(false);

  // Server actions run one at a time: a Stop sent as one would wait behind a slow seek.
  const stop = async () => {
    setStopping(true);
    try {
      await client.stop({ castId });
      toast("Stop sent. The cast ends in a moment.", "success");
    } catch (e) {
      setStopping(false);
      toast(`Couldn’t stop: ${describe(e)}`, "danger");
    }
  };

  return (
    <Button
      variant="danger"
      size={size}
      icon="stop"
      loading={stopping}
      onClick={stop}
    >
      {stopping ? "Stopping" : "Stop"}
    </Button>
  );
}
