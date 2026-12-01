// @concord-file
// @concord-implements docs/feature/updates/use-case/check-updates.md
import { captureException } from "@sentry/cloudflare";
import { monitor, stage, telemetryDsn, type TelemetryEnv } from "./telemetry.ts";
import { degraded } from "./quality.ts";
import { recordUpdateRequest } from "./analytics.ts";
import content from "../content/announcements.json";
import {
  buildManifest,
  validateAnnouncements,
  type Release,
  type Manifest,
  version,
  compare,
} from "./manifest.ts";

export interface Env extends TelemetryEnv {
  GITHUB_REPO: string;
  UPDATE_REQUESTS?: AnalyticsEngineDataset;
  GITHUB_TOKEN?: string;
}
const announcements = validateAnnouncements(content);
const cors = { "Access-Control-Allow-Origin": "*", "Access-Control-Allow-Methods": "GET, OPTIONS" };
const json = (body: unknown, status = 200, cache = "no-store") =>
  new Response(JSON.stringify(body), {
    status,
    headers: { ...cors, "Content-Type": "application/json; charset=utf-8", "Cache-Control": cache },
  });

class GitHubReleaseError extends Error {
  constructor(response: Response) {
    const { status, headers } = response;
    const backoff = headers.has("Retry-After");
    const rateLimited =
      status === 429 ||
      (status === 403 && (backoff || headers.get("X-RateLimit-Remaining") === "0"));
    super(`GitHub releases HTTP ${status}${rateLimited ? " (rate limited)" : ""}`);
    this.retryable = !backoff && [500, 502, 503, 504].includes(status);
  }

  readonly retryable: boolean;
}

async function fetchReleasePage(
  url: string,
  headers: Record<string, string>,
  signal: AbortSignal,
  cache?: "no-store",
) {
  const response = await fetch(url, {
    headers,
    signal,
    redirect: "manual",
    ...(cache
      ? { cache }
      : { cf: { cacheEverything: true, cacheTtlByStatus: { "200": 300, "300-599": -1 } } }),
  });
  if (response.ok) return response;
  const error = new GitHubReleaseError(response);
  void response.body?.cancel().catch(() => {});
  throw error;
}

async function fetchReleasePageWithRetry(
  url: string,
  headers: Record<string, string>,
  deadline: AbortSignal,
  useRetry: () => void,
) {
  const primary = new AbortController();
  const retry = new AbortController();
  const request = async (controller: AbortController, cache?: "no-store") => ({
    controller,
    response: await fetchReleasePage(
      url,
      headers,
      AbortSignal.any([deadline, controller.signal]),
      cache,
    ),
  });
  const canRetry = (error: unknown) =>
    !deadline.aborted && (!(error instanceof GitHubReleaseError) || error.retryable);
  const initial = request(primary).catch((error: unknown) => ({ error }));
  let timer: ReturnType<typeof setTimeout> | undefined;
  const slow = new Promise<"no-store">((resolve) => {
    timer = setTimeout(() => resolve("no-store"), 2_000);
  });
  const retryMode = Promise.race([
    initial.then((result) => ("error" in result && canRetry(result.error) ? "cached" : "skip")),
    slow,
  ]);

  let winner: AbortController | undefined;
  try {
    const result = await Promise.any([
      initial.then((result) => {
        if ("error" in result && canRetry(result.error)) throw result.error;
        return result;
      }),
      retryMode.then((mode) => {
        if (mode === "skip") return initial;
        deadline.throwIfAborted();
        useRetry();
        return request(retry, mode === "no-store" ? mode : undefined);
      }),
    ]).catch((failure: AggregateError) => {
      deadline.throwIfAborted();
      throw failure.errors[1];
    });
    if ("error" in result) throw result.error;
    winner = result.controller;
    return result.response;
  } finally {
    if (timer !== undefined) clearTimeout(timer);
    if (winner !== primary) primary.abort();
    if (winner !== retry) retry.abort();
  }
}

async function releases(env: Env): Promise<Release[]> {
  if (!/^[\w.-]+\/[\w.-]+$/.test(env.GITHUB_REPO)) throw new Error("invalid repository");
  const headers: Record<string, string> = {
    Accept: "application/vnd.github+json",
    "User-Agent": "voices-update-worker",
    "X-GitHub-Api-Version": "2022-11-28",
  };
  if (env.GITHUB_TOKEN) headers.Authorization = `Bearer ${env.GITHUB_TOKEN}`;
  let latest: Release | undefined;
  let retryAvailable = true;
  // Leave time to return the fallback before the client's five-second deadline.
  const signal = AbortSignal.timeout(4_000);
  for (let page = 1; page <= 10; page++) {
    const url = `https://api.github.com/repos/${env.GITHUB_REPO}/releases?per_page=100&page=${page}`;
    const response = retryAvailable
      ? await fetchReleasePageWithRetry(url, headers, signal, () => {
          retryAvailable = false;
        })
      : await fetchReleasePage(url, headers, signal);
    const value: unknown = await response.json();
    if (
      !Array.isArray(value) ||
      value.some(
        (r) =>
          !r ||
          typeof r.tag_name !== "string" ||
          typeof r.draft !== "boolean" ||
          typeof r.prerelease !== "boolean",
      )
    )
      throw new Error("invalid releases");
    for (const item of value as Release[]) {
      const candidate = version(item.tag_name);
      if (
        !item.draft &&
        !item.prerelease &&
        candidate &&
        (!latest || compare(candidate, version(latest.tag_name)!) > 0)
      )
        latest = item;
    }
    if (!response.headers.get("Link")?.includes('rel="next"')) return latest ? [latest] : [];
  }
  throw new Error("incomplete release history");
}

export default monitor({
  async fetch(request: Request, env: Env, ctx: ExecutionContext): Promise<Response> {
    const url = new URL(request.url);
    if (url.pathname !== "/") return json({ error: "not_found" }, 404);
    if (request.method === "OPTIONS") return new Response(null, { status: 204, headers: cors });
    if (request.method !== "GET") return json({ error: "method_not_allowed" }, 405);
    ctx.waitUntil(
      Promise.resolve().then(() =>
        recordUpdateRequest(env.UPDATE_REQUESTS, url.searchParams, request),
      ),
    );
    // Cache only the release snapshot; announcements are filtered at request time.
    const key = new Request(`${url.origin}/__release_cache/${encodeURIComponent(env.GITHUB_REPO)}`);
    let releaseManifest: Manifest | undefined;
    const cache = typeof caches === "undefined" ? undefined : caches.default;
    try {
      if (cache)
        releaseManifest = await stage("update.cache.read", async (span) => {
          const hit = await cache.match(key);
          span.setAttribute("outcome", hit ? "hit" : "miss");
          return hit ? hit.json<Manifest>() : undefined;
        });
    } catch {
      /* cache is optional */
    }
    if (!releaseManifest) {
      try {
        releaseManifest = buildManifest(
          await stage("update.upstream.fetch", () => releases(env)),
          [],
        );
        if (releaseManifest.latestVersion && cache)
          ctx.waitUntil(
            cache.put(key, json(releaseManifest, 200, "public, max-age=300")).catch(() => {}),
          );
      } catch (error) {
        if (telemetryDsn(env)) {
          // Upstream failures keep the successful announcement response available.
          captureException(error, {
            captureContext: {
              tags: { operation: "update.upstream.fetch", "http.status_code": 200 },
            },
          });
          degraded("update.upstream.fetch", error);
        }
        // Never log request URLs, identities, credentials, or upstream bodies.
        const failure =
          error instanceof GitHubReleaseError
            ? error.message
            : error instanceof Error
              ? error.name
              : "unknown";
        console.warn("Release lookup unavailable", failure);
        /* Keep announcements available when releases are unknown. */
      }
    }
    return stage("update.response", () => {
      const noticeManifest = buildManifest([], announcements);
      const result = {
        ...noticeManifest,
        ...(releaseManifest ?? {}),
        announcements: noticeManifest.announcements,
      };
      if (new TextEncoder().encode(JSON.stringify(result)).length > 262144)
        return json(noticeManifest);
      // Browsers must not cache time-bounded announcements past their expiry.
      return json(result);
    });
  },
});
