import { CastService } from "@/gen/castor/v1/cast_pb";
import { unaryRoute } from "@/lib/api";
import { casts } from "@/lib/server";

export const POST = unaryRoute(CastService.method.stop, casts.stop);
