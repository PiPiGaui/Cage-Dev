import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { join } from "node:path";
import { createWorkbench } from "./workbench-fixture.mjs";
import { smokeCaptureDirectory } from "./smoke-captures.mjs";

const out = await smokeCaptureDirectory("connection-controls");
const base = process.env.CAGE_UI_URL || "http://127.0.0.1:5198";
const { chromium } = createRequire(import.meta.url)(
  process.env.CAGE_PLAYWRIGHT_MODULE || "playwright",
);
const device = { id: "adb-test", kind: "adb", label: "Galaxy Z Fold · USB" };
const errors = [];
async function mobile() {
  const browser = await chromium.launch({
    executablePath: process.env.CAGE_TEST_BROWSER_PATH,
  });
  try {
    for (const [width, height, theme] of [
      [360, 780, "light"],
      [816, 872, "dark"],
    ]) {
      const page = await browser.newPage({
        viewport: { width, height },
        isMobile: true,
        hasTouch: true,
        userAgent: "CageMobile/1",
        colorScheme: theme,
      });
      page.setDefaultTimeout(6000);
      page.on("pageerror", (e) => errors.push(e.message));
      await page.addInitScript((androidUpdates) => {
        window.__cageDevices = {
          current: "test",
          devices: [{ id: "test", name: "MacBook Pro" }],
          hiddenTools: [],
          connectionSettings: true,
          checkAppUpdate: androidUpdates,
        };
        window.bridgeActions = [];
        window.CageDevices = {
          postMessage(v) {
            window.bridgeActions.push(JSON.parse(v).action);
          },
        };
      }, width === 360);
      await page.route("**/api/**", (route) => {
        const path = new URL(route.request().url()).pathname,
          body = route.request().postDataJSON() || {};
        let j = {};
        if (path.endsWith("/projects"))
          j = {
            host: "MacBook Pro",
            ready: true,
            projects: [{ name: "Studio", path: "/work/studio" }],
            shared_sessions: true,
          };
        if (path.endsWith("/sessions")) j = { sessions: [] };
        if (path.endsWith("/host-approval")) j = { pending: [] };
        if (path.endsWith("/host-plugins"))
          j = {
            enabled: true,
            approve: true,
            manage: true,
            plugins: [
              {
                name: "commands",
                label: "命令",
                enabled: true,
                loaded: true,
                tools: ["run_command"],
              },
              {
                name: "use-cage",
                label: "控制 Cage",
                enabled: true,
                loaded: true,
                tools: ["workspace_get_status"],
              },
            ],
          };
        if (path.endsWith("/project-folders"))
          j =
            body.action === "roots"
              ? {
                  roots: [
                    { id: "home", name: "个人目录", writable: true },
                    { id: "computer", name: "电脑", writable: true },
                  ],
                }
              : { directories: ["Documents", "Downloads", "Projects"] };
        if (path.endsWith("/usb-devices")) j = { devices: [device] };
        return route.fulfill({ json: j });
      });
      await page.goto(base + "/mobile.html");
      async function sidebar() {
        const settings = page.getByRole("button", {
          name: "设置",
          exact: true,
        });
        if (!(await settings.isVisible()))
          await page
            .getByRole("button", { name: "展开侧栏", exact: true })
            .click();
      }
      await sidebar();
      await page.getByRole("button", { name: "新建或添加项目" }).click();
      const folder = page.getByRole("dialog", { name: "选择电脑文件夹" });
      await folder.getByRole("button", { name: "Documents" }).waitFor();
      assert(
        await folder.evaluate((el) => el.scrollWidth <= el.clientWidth + 1),
      );
      await page.screenshot({ path: join(out, "folders-" + width + ".png") });
      await folder.getByRole("button", { name: "取消" }).click();
      await page
        .getByRole("button", { name: "Cage MCP 插件", exact: true })
        .click();
      const plugins = page.getByRole("dialog", { name: "Cage MCP 插件" });
      await plugins.getByRole("switch", { name: "停用 命令" }).waitFor();
      await page.screenshot({ path: join(out, "plugins-" + width + ".png") });
      await plugins.getByRole("button", { name: "关闭", exact: true }).click();
      await page.getByRole("button", { name: "设置", exact: true }).click();
      const update = page.getByRole("button", { name: "检查更新", exact: true });
      if (width === 360) {
        await update.click();
        assert(await page.evaluate(() => window.bridgeActions.includes("checkAppUpdate")));
      } else {
        assert.equal(await update.count(), 0);
      }
      await page.getByRole("button", { name: /连接设置/ }).click();
      assert(
        await page.evaluate(() =>
          window.bridgeActions.includes("connectionSettings"),
        ),
      );
      await page.screenshot({ path: join(out, "settings-" + width + ".png") });
      assert(
        await page.evaluate(
          () => document.documentElement.scrollWidth <= window.innerWidth + 1,
        ),
      );
      await page.close();
    }
  } finally {
    await browser.close();
  }
}
async function desktop() {
  const {
    browser,
    page,
    errors: err,
  } = await createWorkbench({
    url: base,
    waitForReady: false,
    beforeNavigate: async (p) => {
      await p.route("**/api/mobile-pair", (r) =>
        r.fulfill({
          json: {
            paired: true,
            devices: [
              {
                id: "qa",
                device: { model: "Galaxy Z Fold", platform: "android" },
              },
            ],
          },
        }),
      );
      await p.route("**/api/usb-devices", (r) =>
        r.fulfill({ json: { devices: [device] } }),
      );
    },
  });
  try {
    page.setDefaultTimeout(7000);
    const open = page.getByRole("button", { name: "USB 设备", exact: true });
    await open.click();
    const modal = page.getByRole("dialog", { name: "USB 设备" });
    const choice = modal.getByRole("button", { name: /Galaxy Z Fold/ });
    await choice.click();
    await modal.getByRole("button", { name: "授权并连接" }).waitFor();
    await page.screenshot({ path: join(out, "desktop-usb.png") });
    await modal.getByRole("button", { name: "关闭 USB 面板" }).click();
    assert.deepEqual(err, []);
  } finally {
    await browser.close();
  }
}
await mobile();
await desktop();
assert.deepEqual(errors, []);
console.log(
  "Mobile narrow, unfolded dark, desktop dialogs, navigation and connection bridge passed",
);
