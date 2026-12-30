import { redirect } from "react-router";
import api, { localLoginPath } from "@/api";
import { DEVICE_API } from "@/ui.config";
import type { DeviceStatus } from "@routes/welcome-local";
import type { LocalDevice } from "@routes/devices.$id";

export async function checkDeviceAuth() {
  const res = await api
    .GET(`${DEVICE_API}/device/status`)
    .then(res => res.json() as Promise<DeviceStatus>);

  if (!res.isSetup) throw redirect("/welcome");

  const deviceRes = await api.GET(`${DEVICE_API}/device`);
  if (deviceRes.status === 401) throw redirect(await localLoginPath(deviceRes));
  if (deviceRes.ok) {
    const device = (await deviceRes.json()) as LocalDevice;
    return { authMode: device.authMode };
  }

  throw new Error("Error fetching device");
}
