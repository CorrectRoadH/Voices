import { randomUUID } from "node:crypto";
import type { Browser } from "@e2e-dev/web";
import type { Agent } from "e2e";
import { expect } from "e2e";

export function fixture(name: string) {
  const value = process.env[name];
  if (!value) throw new Error(`缺少测试 fixture：${name}`);
  return value;
}

// 使用当前浏览器会话访问真实接口，供并发修改和服务器结果校验使用。
export async function api(browser: Browser, path: string, method = "GET", data?: unknown) {
  const cookies = await browser.cookies();
  const headers: Record<string, string> = {
    Cookie: cookies.map(({ name, value }) => `${name}=${value}`).join("; "),
    Origin: fixture("VOICES_TEST_URL"),
    "X-CSRF-Token": cookies.find(({ name }) => name === "voices_csrf")?.value || "",
  };
  if (method === "POST") headers["Idempotency-Key"] = randomUUID();
  if (data !== undefined && !(data instanceof FormData))
    headers["Content-Type"] = "application/json";
  return fetch(fixture("VOICES_TEST_URL") + "/api/v1" + path, {
    method,
    headers,
    body: data === undefined ? undefined : data instanceof FormData ? data : JSON.stringify(data),
    signal: AbortSignal.timeout(10000),
  });
}

export async function login(agent: Agent, user: string, password: string) {
  await agent.act("使用账号 {user}、密码 {password} 登录。", { params: { user, password } });
}

export async function logout(agent: Agent) {
  await agent.act("退出当前账号，停在登录或注册页面。");
}

export async function register(
  agent: Agent,
  email: string,
  username: string,
  password: string,
  first = false,
) {
  await agent.act("注册账号：邮箱 {email}、用户名 {username}、密码 {password}。", {
    params: { email, username, password },
  });
  if (first) await agent.act("选择暂不启用 LLM，完成初始化并进入录音库。");
}

export async function noOverflow(browser: Browser) {
  expect(
    await browser.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
    "窄屏不应横向溢出",
  ).toBe(true);
}

// 手机验收：窄屏或触屏下可见文本输入控件字号不小于 16px（iOS 聚焦不放大），整页无横向溢出。
export async function mobileReady(browser: Browser, label: string) {
  const report = await browser.evaluate(() => {
    const excluded = new Set([
      "button",
      "checkbox",
      "color",
      "file",
      "hidden",
      "image",
      "radio",
      "range",
      "reset",
      "submit",
    ]);
    const small: string[] = [];
    for (const element of document.querySelectorAll<HTMLElement>(
      "input, textarea, select, [contenteditable]:not([contenteditable='false'])",
    )) {
      if (element instanceof HTMLInputElement && excluded.has(element.type)) continue;
      const box = element.getBoundingClientRect();
      const style = getComputedStyle(element);
      if (!box.width || !box.height || style.visibility === "hidden" || style.opacity === "0")
        continue;
      const size = parseFloat(style.fontSize);
      if (size < 16)
        small.push(
          `${element.tagName.toLowerCase()}#${element.id || element.getAttribute("aria-label") || element.getAttribute("name") || "?"}=${size}px`,
        );
    }
    const root = document.documentElement;
    return {
      small,
      overflow: root.scrollWidth > innerWidth ? `${root.scrollWidth}>${innerWidth}` : "",
    };
  });
  expect(report.small, `${label}：输入控件字号应不小于 16px`).toEqual([]);
  expect(report.overflow, `${label}：不应整页横向溢出`).toBe("");
}
