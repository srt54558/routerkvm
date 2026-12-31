export type Binding = {
  controller?: string;
  path: string;
  interface: string;
  vidpid: string;
  serial?: string;
};
export type Candidate = Binding & { kind: string };
export type Monitor = { id: string; name: string; capture: Binding };
export type Target = {
  id: string;
  name: string;
  wakeMac?: string;
  hid?: Binding;
  monitors: Monitor[];
  temporary?: boolean;
  replaces?: string;
  singleScreenPointer?: boolean;
};
export type Registry = { version: number; revision: number; profiles: Target[] };
export type Address = { slot: string; hostname: string; mac: string };
export const endpoint = "/routerkvm/targets";
export const key = (b?: Binding) =>
  b ? JSON.stringify([b.controller, b.path, b.interface, b.vidpid, b.serial]) : "";
export const description = (b: Binding) =>
  `Port ${b.path} · ${b.vidpid}${b.serial ? " · " + b.serial : ""}`;
export const viewUrl = (slot: string, monitor: string) =>
  "/?" + new URLSearchParams({ slot, monitor });
export const available = (r: Registry) =>
  r.profiles.filter(p => !r.profiles.some(other => other.replaces === p.id));

export async function read<T>(url: string, signal?: AbortSignal): Promise<T> {
  const reply = await fetch(url, { signal, cache: "no-store" });
  if (!reply.ok)
    throw new Error("Could not load target settings. Check your connection and try again.");
  return reply.json();
}
