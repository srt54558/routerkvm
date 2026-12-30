import "./index.css";
import { reloadOnPreloadError } from "@/preloadErrorReload";
import * as messages from "@localizations/messages.js";

reloadOnPreloadError();

const { ready } = messages as { ready?: Promise<void> };

void Promise.resolve(ready).then(async () => {
  if (import.meta.env.VITE_FLINT_VIEW_ONLY === "1") await import("./flint-entry");
  else await import("./main");
});
