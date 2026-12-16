// @concord-file
// @concord-implements docs/feature/install-offline/architecture.md
// Service Worker entry, bundled to `<base>/sw.js` by sw-build.ts. Only uses DOM-lib types; the
// worker-specific globals are declared locally to keep the app tsconfig on the DOM lib.
import { cacheName, classifyRequest, staleCaches } from "./routes";

interface ExtendableEvent extends Event {
  waitUntil(promise: Promise<unknown>): void;
}
interface FetchEvent extends ExtendableEvent {
  readonly request: Request;
  respondWith(response: Promise<Response>): void;
}
interface WorkerScope {
  readonly registration: { readonly scope: string };
  readonly clients: { claim(): Promise<void> };
  skipWaiting(): Promise<void>;
  addEventListener(type: "install" | "activate", listener: (event: ExtendableEvent) => void): void;
  addEventListener(type: "fetch", listener: (event: FetchEvent) => void): void;
  addEventListener(type: "message", listener: (event: MessageEvent) => void): void;
}

// Replaced at build time with the build version and the scope-relative shell file list.
const build = JSON.parse("__VOICES_SW_BUILD__") as { version: string; precache: string[] };
const worker = self as unknown as WorkerScope;
const scope = worker.registration.scope;
const cache = cacheName(build.version);
const precached = new Set(build.precache.map((path) => (path === "./" ? "" : path)));
const shellURL = new URL("./", scope).href;

worker.addEventListener("install", (event) => {
  event.waitUntil(
    caches
      .open(cache)
      .then((store) =>
        store.addAll(
          build.precache.map((path) => new Request(new URL(path, scope), { cache: "reload" })),
        ),
      ),
  );
});

worker.addEventListener("activate", (event) => {
  event.waitUntil(
    caches
      .keys()
      .then((names) => Promise.all(staleCaches(names, cache).map((name) => caches.delete(name))))
      .then(() => worker.clients.claim()),
  );
});

// Updates wait until the user explicitly accepts them in the page.
worker.addEventListener("message", (event) => {
  if ((event.data as { type?: string } | null)?.type === "SKIP_WAITING") void worker.skipWaiting();
});

worker.addEventListener("fetch", (event) => {
  const { request } = event;
  const kind = classifyRequest(
    {
      url: request.url,
      method: request.method,
      mode: request.mode,
      hasRange: request.headers.has("range"),
    },
    scope,
    precached,
  );
  if (kind === "navigate") event.respondWith(navigate(request));
  else if (kind === "asset") event.respondWith(cacheFirst(request));
  else if (kind === "shell") event.respondWith(networkFirst(request));
});

async function navigate(request: Request) {
  try {
    return await fetch(request);
  } catch (error) {
    const shell = await caches.match(shellURL, { cacheName: cache });
    if (shell) return shell;
    throw error;
  }
}

async function cacheFirst(request: Request) {
  // Precache requests can lack the Origin sent by crossorigin module and CSS loads.
  // Only build-listed, fingerprinted assets have identical bytes across origins.
  const hit = await caches.match(request, {
    cacheName: cache,
    ignoreVary: precached.has(new URL(request.url).pathname.slice(new URL(scope).pathname.length)),
  });
  if (hit) return hit;
  const response = await fetch(request);
  if (response.ok && response.type === "basic") {
    const copy = response.clone();
    void caches.open(cache).then((store) => store.put(request, copy));
  }
  return response;
}

async function networkFirst(request: Request) {
  try {
    return await fetch(request);
  } catch (error) {
    const hit = await caches.match(request, { cacheName: cache, ignoreSearch: true });
    if (hit) return hit;
    throw error;
  }
}
