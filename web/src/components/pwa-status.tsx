// @concord-file
// @concord-implements docs/feature/install-offline/README.md
// @concord-implements docs/feature/install-offline/use-case/update-app.md
// @concord-implements docs/feature/install-offline/use-case/use-offline.md
import { useEffect } from "react";
import { toast } from "@/components/ui/toast";
import { tr } from "@/lib/i18n";

const UPDATE_TOAST = "pwa:update";
const OFFLINE_TOAST = "pwa:offline";
const UPDATE_CHECK_INTERVAL = 60 * 60 * 1000;

/** Registers the production Service Worker and shows the update and offline notices. */
export function PwaStatus() {
  useEffect(() => watchConnectivity(), []);
  useEffect(() => {
    if (!import.meta.env.PROD || !("serviceWorker" in navigator)) return;
    return registerServiceWorker();
  }, []);
  return null;
}

function watchConnectivity() {
  const sync = () => {
    if (navigator.onLine) {
      toast.close(OFFLINE_TOAST);
      return;
    }
    toast.add({
      id: OFFLINE_TOAST,
      type: "warning",
      title: tr("已离线"),
      description: tr("显示的内容可能不是最新，需联网后操作。"),
      priority: "high",
      timeout: 0,
    });
  };
  // The parent ToastProvider subscribes after child effects on cold start.
  const initialSync = window.setTimeout(sync, 0);
  window.addEventListener("online", sync);
  window.addEventListener("offline", sync);
  return () => {
    window.clearTimeout(initialSync);
    window.removeEventListener("online", sync);
    window.removeEventListener("offline", sync);
    toast.close(OFFLINE_TOAST);
  };
}

function registerServiceWorker() {
  const container = navigator.serviceWorker;
  const base = import.meta.env.BASE_URL;
  let disposed = false;
  let accepted = false;
  let registration: ServiceWorkerRegistration | undefined;

  // Reload only after this tab's user accepted the update; never interrupt playback or editing.
  const onControllerChange = () => {
    if (accepted && !disposed) window.location.reload();
  };
  const offer = (worker: ServiceWorker) => {
    // The first install has no controller yet: there is no older version to replace.
    if (disposed || !container.controller) return;
    toast.add({
      id: UPDATE_TOAST,
      type: "info",
      title: tr("新版本可用"),
      priority: "low",
      timeout: 0,
      actionProps: {
        children: tr("刷新"),
        onClick: () => {
          accepted = true;
          if (worker.state === "activated") window.location.reload();
          else worker.postMessage({ type: "SKIP_WAITING" });
        },
      },
    });
  };
  const track = (worker: ServiceWorker | null) => {
    if (!worker) return;
    if (worker.state === "installed") {
      offer(worker);
      return;
    }
    worker.addEventListener("statechange", () => {
      if (worker.state === "installed") offer(worker);
    });
  };
  const check = () => {
    void registration?.update().catch(() => {
      /* Offline or server unavailable: try again on the next check. */
    });
  };
  const onVisible = () => {
    if (document.visibilityState === "visible") check();
  };

  container.addEventListener("controllerchange", onControllerChange);
  document.addEventListener("visibilitychange", onVisible);
  const timer = window.setInterval(check, UPDATE_CHECK_INTERVAL);
  container
    .register(`${base}sw.js`, { scope: base, updateViaCache: "none" })
    .then((next) => {
      if (disposed) return;
      registration = next;
      track(next.waiting);
      track(next.installing);
      next.addEventListener("updatefound", () => track(next.installing));
    })
    .catch(() => {
      /* The app keeps working online without a Service Worker. */
    });

  return () => {
    disposed = true;
    container.removeEventListener("controllerchange", onControllerChange);
    document.removeEventListener("visibilitychange", onVisible);
    window.clearInterval(timer);
  };
}
