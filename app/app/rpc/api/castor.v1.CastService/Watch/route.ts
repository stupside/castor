import { CastService } from "@/gen/castor/v1/cast_pb";
import { watchRoute } from "@/lib/api";
import { casts } from "@/lib/server";

export const POST = watchRoute(CastService.method.watch, casts.watch);
