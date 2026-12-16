import type { E2EConfig } from "e2e";
import process from "node:process";
import { web } from "@e2e-dev/web";
import { localBrowser } from "./tests/support/local-browser";

// Deterministic phone-size checks of every page; no model or paid service is configured.
export default {
  tests: "tests/mobile.browser.ts",
  targets: [
    {
      name: "chromium",
      engine: web({
        browser: process.env.E2E_CHROMIUM_EXECUTABLE_PATH
          ? localBrowser(process.env.E2E_CHROMIUM_EXECUTABLE_PATH)
          : "chromium",
        viewport: { width: 390, height: 844 },
        timezoneId: "Asia/Taipei",
      }),
      app: { url: process.env.VOICES_TEST_URL },
    },
  ],
  workers: 1,
  retries: 0,
  timeout: 240000,
  assertionTimeout: 15000,
  trace: "retain-on-failure",
  reporters: ["list", "markdown"],
  output: process.env.VOICES_E2E_OUTPUT || ".e2e/mobile",
} satisfies E2EConfig;
