import { DeviceService } from "@/gen/castor/v1/device_pb";
import { watchRoute } from "@/lib/api";
import { devices } from "@/lib/server";

export const POST = watchRoute(
  DeviceService.method.watchDevices,
  devices.watchDevices,
);
