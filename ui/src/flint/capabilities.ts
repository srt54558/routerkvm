import profile from "./profile.json";

// This manifest limits UI visibility. Go handlers enforce authorization separately.
export const supportedFlintRPCNames = new Set(profile.features.flatMap(f => f.methods));
export function flintAllowsSettings(section: string, offered: ReadonlySet<string> | null) {
  return profile.features.some(f => f.settings.includes(section) &&
    (f.id === "local_console" || offered?.has(f.id)));
}
