import { test } from "@e2e-dev/web";
import { expect } from "e2e";
import { fixture, mobileReady } from "./support/session";

const viewports = [
  { name: "390x844", width: 390, height: 844 },
  { name: "375x812", width: 375, height: 812 },
  { name: "横屏844x390", width: 844, height: 390 },
];

// @feature docs/feature/interface-interactions/ui.md
test("手机竖屏与横屏下各页面输入不触发聚焦放大且无横向溢出", async ({ app, browser, screen }) => {
  const base = fixture("VOICES_TEST_URL");
  const pages = [
    "/recordings",
    fixture("VOICES_MOBILE_RECORDING_PATH"),
    fixture("VOICES_MOBILE_TRANSCRIPT_PATH"),
    fixture("VOICES_MOBILE_REFERENCE_PATH"),
    "/people",
    "/jobs",
    "/settings",
    "/account",
    "/admin/overview",
    "/admin/stt/calls",
    "/admin/stt/prices",
    "/admin/calls",
    "/admin/logs",
    "/admin/server",
    "/admin/accounts",
  ];

  await app.open();
  await expect(screen.getByRole("button", { name: "进入工作台" })).toBeVisible();
  for (const viewport of viewports) {
    await browser.setViewport(viewport);
    await mobileReady(browser, `登录 ${viewport.name}`);
  }
  await app.screenshot("mobile-login");
  await browser.setViewport(viewports[0]);
  await screen.getByLabel("用户名或邮箱").fill("tester@example.test");
  await screen.getByLabel("密码", { exact: true }).fill("acceptance-password");
  await screen.getByRole("button", { name: "进入工作台" }).click();
  await expect(screen.getByRole("button", { name: "导入录音" }).first()).toBeVisible();

  for (const viewport of viewports) {
    await browser.setViewport(viewport);
    for (const path of pages) {
      await browser.goto(base + path);
      await expect(browser.locator(".main-content h1").first()).toBeVisible();
      await expect(browser.locator('.main-content [data-slot="skeleton"]')).toHaveCount(0);
      await mobileReady(browser, `${path} ${viewport.name}`);
      await app.screenshot(`${viewport.name}${path.replaceAll("/", "-")}`);
    }
  }

  // Overlays: the mobile navigation sheet and an import dialog with inputs.
  await browser.setViewport(viewports[0]);
  await browser.goto(base + "/recordings");
  await screen.getByRole("button", { name: "切换导航", exact: true }).click();
  await expect(screen.getByRole("dialog")).toBeVisible();
  await mobileReady(browser, "导航抽屉 390x844");
  await app.screenshot("390x844-navigation-sheet");
  await browser.keyboard.press("Escape");
  await expect(screen.getByRole("dialog")).toHaveCount(0);
  await screen.getByRole("button", { name: "导入录音" }).first().click();
  await expect(screen.getByRole("dialog")).toBeVisible();
  await mobileReady(browser, "导入录音对话框 390x844");
  expect(
    await browser.evaluate(() => {
      const box = document.querySelector('[role="dialog"]')!.getBoundingClientRect();
      return box.left >= 0 && box.right <= innerWidth && box.top >= 0 && box.bottom <= innerHeight;
    }),
    "对话框应完整位于可视区域内",
  ).toBe(true);
  await app.screenshot("390x844-import-dialog");
});
