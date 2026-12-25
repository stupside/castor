import "server-only";
import { createClient } from "@connectrpc/connect";
import { CastService } from "@/gen/castor/v1/cast_pb";
import { DeviceService } from "@/gen/castor/v1/device_pb";
import { apiTransport } from "./api";
import { authorize } from "./authorize";
import { env } from "./env";

const api = apiTransport(env.api, authorize);

export const casts = createClient(CastService, api);
export const devices = createClient(DeviceService, api);
