import { DeviceType, type Device } from "@/gen/castor/v1/device_pb";

export const deviceTypes: Record<DeviceType, string> = {
  [DeviceType.UNSPECIFIED]: "Device",
  [DeviceType.DLNA]: "DLNA",
  [DeviceType.CHROMECAST]: "Chromecast",
  [DeviceType.ROKU]: "Roku",
};

// deviceName is what a device is called, its address where it has no name.
export const deviceName = (d: Device) => d.name || d.address;
