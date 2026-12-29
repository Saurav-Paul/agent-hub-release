import { registerSW } from "virtual:pwa-register";
import { toast } from "sonner";

// The app is cached for offline use, so a new build only arrives through the
// service worker. Check when the window comes back into view, and offer a
// reload rather than forcing one, so an unsaved draft is never thrown away.
export function watchForUpdates() {
  const update = registerSW({
    onNeedRefresh() {
      toast("agent-hub was updated", {
        description: "Reload to get the new version.",
        duration: Infinity,
        action: { label: "Reload", onClick: () => void update(true) },
      });
    },
    onRegisteredSW(_url, reg) {
      if (!reg) return;
      let timer: ReturnType<typeof setInterval>;
      const check = () => {
        clearInterval(timer);
        if (document.visibilityState !== "visible") return;
        void reg.update();
        timer = setInterval(() => void reg.update(), 30 * 60_000);
      };
      check();
      document.addEventListener("visibilitychange", check);
    },
  });
}
