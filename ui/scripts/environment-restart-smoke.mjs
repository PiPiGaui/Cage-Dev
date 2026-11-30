import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { createWorkbench } from "./workbench-fixture.mjs";

const url = process.env.CAGE_UI_URL || "http://127.0.0.1:5198";
const { chromium } = createRequire(import.meta.url)(
  process.env.CAGE_PLAYWRIGHT_MODULE || "playwright",
);

function recoveryFixture() {
  let job = null,
    open = false,
    finish = false,
    submissions = 0;
  const route = async (r) => {
    if (r.request().method() === "POST") {
      submissions++;
      const { request_id } = r.request().postDataJSON();
      assert.match(request_id, /^[a-f0-9-]{36}$/);
      job = {
        id: "fixture-restart",
        request_id,
        kind: "environment-restart",
        running: true,
        message: "正在重新启动环境…",
      };
    }
    if (finish && job) job = { ...job, running: false, message: "已完成" };
    await r.fulfill({
      json: {
        ready: !job?.running,
        vm_running: true,
        network_open: open,
        network_paused: false,
        busy: !!job?.running,
        job,
      },
    });
  };
  return {
    route,
    complete(online) {
      open = online;
      finish = true;
    },
    posts: () => submissions,
  };
}

async function exercise(page, button, fixture, online) {
  await button.click();
  const dialog = page.getByRole("dialog", { name: "重启 Cage 环境" });
  await dialog.getByRole("button", { name: "确认重启" }).waitFor();
  assert.equal(fixture.posts(), 0);
  await dialog.getByRole("button", { name: "取消" }).click();
  assert.equal(fixture.posts(), 0);
  await button.click();
  await dialog.getByRole("button", { name: "确认重启" }).click();
  await dialog.getByText("正在重新启动环境…").waitFor();
  await dialog.getByRole("button", { name: "关闭", exact: true }).click();
  await button.click();
  await dialog.getByText("正在重新启动环境…").waitFor();
  fixture.complete(online);
  await dialog
    .getByText(
      online ? "环境已就绪，外网已放行。" : "环境已启动，外网尚未通过检查。",
    )
    .waitFor();
  assert.equal(fixture.posts(), 1);
  await dialog.getByRole("button", { name: "关闭", exact: true }).click();
}

const desktop = recoveryFixture();
const {
  browser: desktopBrowser,
  page: desktopPage,
  errors,
} = await createWorkbench({
  url,
  waitForReady: false,
  beforeNavigate: async (page, state) => {
    state.status.ready = state.status.vm_running = true;
    await page.route("**/api/mobile-pair", (r) =>
      r.fulfill({
        json: {
          paired: true,
          devices: [{ id: "qa", device: { model: "QA" } }],
        },
      }),
    );
    await page.route("**/api/environment/restart", desktop.route);
  },
});
try {
  desktopPage.setDefaultTimeout(8000);
  await exercise(
    desktopPage,
    desktopPage
      .locator(".status-bar")
      .getByRole("button", { name: "重启环境" }),
    desktop,
    true,
  );
  assert.deepEqual(errors, []);
} finally {
  await desktopBrowser.close();
}

const browser = await chromium.launch({
  executablePath: process.env.CAGE_TEST_BROWSER_PATH,
});
try {
  const page = await browser.newPage({
    viewport: { width: 390, height: 844 },
    isMobile: true,
    hasTouch: true,
    userAgent: "CageMobile/1",
  });
  page.setDefaultTimeout(8000);
  const phone = recoveryFixture();
  await page.route("**/api/**", (r) => {
    const path = new URL(r.request().url()).pathname;
    if (path === "/api/mobile/cli/environment/restart") return phone.route(r);
    if (path.endsWith("/projects"))
      return r.fulfill({
        json: {
          ready: true,
          vm_running: true,
          network_open: false,
          network_paused: false,
          projects: [],
        },
      });
    if (path.endsWith("/sessions"))
      return r.fulfill({ json: { sessions: [] } });
    return r.fulfill({ json: {} });
  });
  await page.goto(url + "/mobile.html");
  await page
    .getByRole("dialog", { name: "工作区侧栏" })
    .getByRole("button", { name: "重启环境" })
    .waitFor();
  await page.keyboard.press("Escape");
  const banner = page.locator(".mobile-network-recovery");
  await banner.getByText("客机外网已关闭").waitFor();
  await exercise(
    page,
    banner.getByRole("button", { name: "重启环境" }),
    phone,
    false,
  );
  console.log(
    "Desktop and paired phone restart flows pass, including offline outcome and no duplicate submission.",
  );
} finally {
  await browser.close();
}
