// @concord-file
// @concord-implements docs/feature/install-offline/architecture.md
// Pure request routing for the Service Worker; kept DOM-free so it can be unit tested.

export type RouteKind = "navigate" | "asset" | "shell" | "bypass";

export interface RouteRequest {
  url: string;
  method: string;
  mode?: string;
  hasRange: boolean;
}

const CACHE_PREFIX = "voices-shell-";

export function cacheName(version: string) {
  return `${CACHE_PREFIX}${version}`;
}

/** Caches this worker owns that belong to another build and can be deleted on activate. */
export function staleCaches(names: readonly string[], current: string) {
  return names.filter((name) => name.startsWith(CACHE_PREFIX) && name !== current);
}

/**
 * Decide how the Service Worker treats a request. `scope` is the registration scope (ends with
 * "/"); `precached` holds scope-relative paths of the precached shell files ("" is index.html).
 * Anything under `<scope>api/`, every non-GET, ranged or cross-origin request is left to the
 * network untouched, so no API response is ever cached.
 */
export function classifyRequest(
  request: RouteRequest,
  scope: string,
  precached: ReadonlySet<string>,
): RouteKind {
  if (request.method !== "GET" || request.hasRange) return "bypass";
  const url = new URL(request.url);
  const base = new URL(scope);
  if (url.origin !== base.origin || !url.pathname.startsWith(base.pathname)) return "bypass";
  const path = url.pathname.slice(base.pathname.length);
  if (path === "api" || path.startsWith("api/")) return "bypass";
  if (request.mode === "navigate") return "navigate";
  if (path.startsWith("assets/")) return "asset";
  if (precached.has(path)) return "shell";
  return "bypass";
}
