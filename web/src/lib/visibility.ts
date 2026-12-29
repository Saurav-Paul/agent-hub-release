import { useSyncExternalStore } from "react";

function subscribe(onChange: () => void) {
  document.addEventListener("visibilitychange", onChange);
  return () => document.removeEventListener("visibilitychange", onChange);
}

const visible = () => document.visibilityState === "visible";

/** WebKit also hides the document when its desktop window is minimised. */
export function useVisible() {
  return useSyncExternalStore(subscribe, visible);
}
