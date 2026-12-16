import { describe, expect, it } from "vite-plus/test";
import { cacheName, classifyRequest, staleCaches, type RouteRequest } from "./routes";

const precached = new Set(["", "theme.js", "manifest.webmanifest", "icons/icon-192.png"]);
const get = (url: string, extra: Partial<RouteRequest> = {}): RouteRequest => ({
  url,
  method: "GET",
  mode: "cors",
  hasRange: false,
  ...extra,
});

// @feature docs/feature/install-offline/architecture.md
describe("classifyRequest", () => {
  for (const scope of ["https://voices.example/", "https://voices.example/voices/"]) {
    const at = (path: string) => new URL(path, scope).href;
    describe(`scope ${scope}`, () => {
      it("falls back to the app shell only for app route navigations", () => {
        expect(classifyRequest(get(at("./"), { mode: "navigate" }), scope, precached)).toBe(
          "navigate",
        );
        expect(
          classifyRequest(get(at("recordings/42"), { mode: "navigate" }), scope, precached),
        ).toBe("navigate");
        expect(
          classifyRequest(
            get(at("api/v1/transcriptions/1/export"), { mode: "navigate" }),
            scope,
            precached,
          ),
        ).toBe("bypass");
      });

      it("serves hashed assets cache-first and shell files network-first", () => {
        expect(classifyRequest(get(at("assets/index-abc.js")), scope, precached)).toBe("asset");
        expect(classifyRequest(get(at("theme.js")), scope, precached)).toBe("shell");
        expect(classifyRequest(get(at("icons/icon-192.png")), scope, precached)).toBe("shell");
        expect(classifyRequest(get(at("unknown.txt")), scope, precached)).toBe("bypass");
      });

      it("never intercepts API, non-GET, ranged or out-of-scope requests", () => {
        expect(classifyRequest(get(at("api/v1/session")), scope, precached)).toBe("bypass");
        expect(classifyRequest(get(at("api/v1/recordings/1/audio")), scope, precached)).toBe(
          "bypass",
        );
        expect(classifyRequest(get(at("api/v1/events")), scope, precached)).toBe("bypass");
        expect(classifyRequest(get(at("assets/a.js"), { method: "POST" }), scope, precached)).toBe(
          "bypass",
        );
        expect(
          classifyRequest(get(at("api/v1/recordings"), { method: "POST" }), scope, precached),
        ).toBe("bypass");
        expect(classifyRequest(get(at("assets/a.mp3"), { hasRange: true }), scope, precached)).toBe(
          "bypass",
        );
        expect(
          classifyRequest(
            get("https://cdn.example/assets/a.js", { mode: "navigate" }),
            scope,
            precached,
          ),
        ).toBe("bypass");
      });
    });
  }

  it("leaves paths outside a sub-path scope alone", () => {
    const scope = "https://voices.example/voices/";
    expect(
      classifyRequest(get("https://voices.example/other/", { mode: "navigate" }), scope, precached),
    ).toBe("bypass");
    expect(classifyRequest(get("https://voices.example/assets/a.js"), scope, precached)).toBe(
      "bypass",
    );
  });
});

// @feature docs/feature/install-offline/architecture.md
describe("staleCaches", () => {
  it("removes only older Voices shell caches", () => {
    const current = cacheName("b");
    expect(staleCaches([cacheName("a"), current, "other-cache"], current)).toEqual([
      cacheName("a"),
    ]);
  });
});
