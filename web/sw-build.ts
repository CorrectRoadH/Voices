// Bundles src/sw/worker.ts to `<base>/sw.js` and injects the build version and the app-shell
// precache list (index, public shell files and the index.html entry JS/CSS).
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import type { Plugin } from "vite-plus";

const PLACEHOLDER = /(["'`])__VOICES_SW_BUILD__\1/;
const PUBLIC_SHELL = [
  "theme.js",
  "manifest.webmanifest",
  "favicon.svg",
  "favicon.ico",
  "apple-touch-icon.png",
  "icons/icon-192.png",
  "icons/icon-512.png",
  "icons/icon-maskable-512.png",
];

export function serviceWorker(): Plugin {
  let publicDir = "";
  return {
    name: "voices:service-worker",
    apply: "build",
    config: () => ({
      build: {
        rolldownOptions: {
          input: { index: "index.html", sw: "src/sw/worker.ts" },
          output: {
            entryFileNames: (chunk) => (chunk.name === "sw" ? "sw.js" : "assets/[name]-[hash].js"),
          },
        },
      },
    }),
    configResolved(config) {
      publicDir = config.publicDir;
    },
    generateBundle(_options, bundle) {
      const sw = bundle["sw.js"];
      if (sw?.type !== "chunk") throw new Error("sw.js was not emitted");
      if (sw.imports.length || sw.dynamicImports.length)
        throw new Error("sw.js must be a single classic script without imports");
      const entry = Object.values(bundle).find(
        (item) =>
          item.type === "chunk" && item.isEntry && item.facadeModuleId?.endsWith("index.html"),
      );
      if (entry?.type !== "chunk") throw new Error("index.html entry chunk not found");
      const files = new Set<string>();
      const visit = (name: string) => {
        const chunk = bundle[name];
        if (chunk?.type !== "chunk" || files.has(name)) return;
        files.add(name);
        for (const css of chunk.viteMetadata?.importedCss ?? []) files.add(css);
        chunk.imports.forEach(visit);
      };
      visit(entry.fileName);
      const precache = ["./", ...PUBLIC_SHELL, ...[...files].sort()];
      const hash = createHash("sha256");
      for (const name of Object.keys(bundle).sort()) if (name !== "sw.js") hash.update(name);
      for (const file of PUBLIC_SHELL) hash.update(readFileSync(`${publicDir}/${file}`));
      hash.update(readFileSync("index.html"));
      const value = JSON.stringify({ version: hash.digest("hex").slice(0, 16), precache });
      if (!PLACEHOLDER.test(sw.code)) throw new Error("sw.js build placeholder not found");
      sw.code = sw.code.replace(PLACEHOLDER, () => JSON.stringify(value));
    },
  };
}
