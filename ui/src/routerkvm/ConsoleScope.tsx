import { createContext, useContext } from "react";

export type ConsoleMetadata = {
  directoryMode?: boolean;
  onboarding?: boolean;
  dedicatedTarget?: string;
  dedicatedMonitor?: string;
  deviceId?: string;
  name?: string;
  managerURL?: string;
  appVersion?: string;
  capabilities?: string[];
  principal?: {
    role: "owner" | "view" | "control";
    slot: string;
    sessionId: string;
    accessId?: string;
  };
};

// Populated only by the authenticated, same-origin platform response. The
// server enforces the same boundary for every settings handler.
export const ConsoleScope = createContext<ConsoleMetadata | null>(null);
export const useConsoleScope = () => useContext(ConsoleScope);
export function managerAddress(profile: ConsoleMetadata | null) {
  try {
    const url = new URL(profile?.managerURL ?? "");
    if (url.protocol === "https:" && !url.username && !url.password) return url.origin;
  } catch {
    /* Missing manager address is not a reason to guess one. */
  }
  return null;
}
