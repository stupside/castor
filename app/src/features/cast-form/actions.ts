"use server";

import { redirect } from "next/navigation";
import { CastRequestSchema, CastResponseSchema } from "@/gen/castor/v1/cast_pb";
import { describe } from "@/lib/errors";
import { fromForm } from "@/lib/form";
import { casts } from "@/lib/server";
import { valid } from "@/lib/valid";

// It answers why the cast was refused; a cast that starts opens its page.
export async function submitAction(
  _: string | undefined,
  f: FormData,
): Promise<string | undefined> {
  let castId: string;
  try {
    ({ castId } = valid(
      CastResponseSchema,
      await casts.cast(fromForm(CastRequestSchema, f)),
    ));
  } catch (e) {
    return describe(e);
  }
  redirect(`/casts/${encodeURIComponent(castId)}`);
}
