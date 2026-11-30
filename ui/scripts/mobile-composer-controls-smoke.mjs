import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { join } from "node:path";
import { smokeCaptureDirectory } from "./smoke-captures.mjs";

const { chromium } = createRequire(import.meta.url)(
  process.env.CAGE_PLAYWRIGHT_MODULE || "playwright",
);
const out = await smokeCaptureDirectory("composer-controls");
const base = process.env.CAGE_UI_URL || "http://127.0.0.1:5198";
const id = "3b9c8cf5-2b1b-4053-bdd7-a4984bb8bc29";
const workspace = "/work/test";
const browser = await chromium.launch({
  executablePath: process.env.CAGE_TEST_BROWSER_PATH,
});
try {
  for (const [width, height, colorScheme] of [
    [360, 800, "light"],
    [900, 900, "dark"],
  ]) {
    const page = await browser.newPage({
      viewport: { width, height },
      isMobile: true,
      hasTouch: true,
      colorScheme,
      userAgent: "CageMobile/1",
    });
    page.setDefaultTimeout(6000);
    const errors = [],
      submissions = [],
      changes = [];
    page.on("pageerror", (e) => errors.push(e.message));
    const documentSource = [
      "# 交付清单", "", "## 范围", "- 门店", "- 财务", "", "| 项目 | 状态 |", "|---|---|", "| 订单 | 完成 |",
      "", "```bash", "echo example", "```", "", "<script>window.testInjection = true</script>",
    ].join("\n");
    const session = {
      id,
      workspace,
      title: "发布记录",
      generation: id,
      revision: 1,
      terminal_available: true,
      extended_controls: true,
      settings_connection: "first-guest-channel",
      can_send: true,
      active: false,
      observed_controls: {
        model: "Opus",
        effort: "high",
        fast: false,
        permission: "manual",
      },
      turns: [
        { id, status: "completed", prompt: "检查发布记录", text: ["已核对。", "````markdown", documentSource, "````", "正文结尾。"].join("\n\n") },
      ],
    };
    await page.addInitScript(
      ({ id, workspace }) => {
        window.__cageDevices = {
          current: "qa",
          devices: [{ id: "qa", name: "测试电脑" }],
          hiddenTools: [],
        };
        history.replaceState(
          { cageCLI: { tool: "code", project: workspace, session: id } },
          "",
        );
      },
      { id, workspace },
    );
    await page.route("**/api/**", (route) => {
      const req = route.request(),
        p = new URL(req.url()).pathname;
      let data = {};
      if (p.endsWith("/projects"))
        data = {
          host: "测试电脑",
          ready: true,
          projects: [{ name: "发布记录", path: workspace }],
          shared_sessions: true,
        };
      if (p.endsWith("/sessions")) data = { sessions: [session] };
      if (p.endsWith("/" + id)) data = session;
      if (p.endsWith("/account"))
        data = { session, supported: false, candidates: [] };
      if (p.endsWith("/controls")) {
        const change = req.postDataJSON();
        changes.push(change);
        session.settings_connection = "reconnected-channel";
        session.revision++;
        session.preferred_controls = change.settings;
        session.observed_controls = { ...session.observed_controls, effort: change.settings.effort };
        delete session.observed_controls.permission;
        data = { reconnected: true, settings_connection: session.settings_connection };
      }
      if (p.endsWith("/messages")) submissions.push(req.postDataJSON());
      return route.fulfill({ json: data });
    });
    await page.goto(base + "/mobile.html");
    const composer = page.locator("form.compose"),
      controls = composer.getByRole("button", {
        name: "会话设置",
        exact: true,
      });
    const file = composer.getByRole("button", { name: "文件", exact: true });
    const field = composer.getByRole("textbox", { name: "消息", exact: true });
    await controls.waitFor();
    const documentCard = page.locator(".inline-md-document");
    const documentToggle = documentCard.getByRole("button", { name: /交付清单.*(展开|收起)/ });
    assert.equal(await documentToggle.getAttribute("aria-expanded"), "false");
    await documentToggle.click();
    await documentCard.getByRole("heading", { name: "范围" }).waitFor();
    assert.equal(await documentCard.getByRole("listitem").count(), 2);
    await documentCard.getByRole("cell", { name: "订单" }).waitFor();
    assert.equal(await documentCard.getByRole("button", { name: "在项目终端运行此代码块" }).count(), 0);
    assert.equal(await page.evaluate(() => window.testInjection), undefined);
    await documentCard.getByRole("button", { name: "源码" }).click();
    assert.equal((await documentCard.locator(".inline-md-content > pre").innerText()).trim(), documentSource);
    await documentCard.getByRole("button", { name: "预览" }).click();
    await documentCard.getByRole("button", { name: "收起文档" }).click();
    assert.equal(await documentToggle.getAttribute("aria-expanded"), "false");
    await page.getByText("正文结尾。", { exact: true }).waitFor();
    assert.equal(await page.locator(".setting-summary").count(), 1);
    assert.deepEqual(
      await composer
        .locator(".session-composer-tools")
        .getByRole("button")
        .evaluateAll((items) =>
          items.map((el) =>
            (el.getAttribute("aria-label") || el.textContent).trim(),
          ),
        ),
      ["附件", "粘贴文本", "文件", "会话设置"],
    );
    const [fb, cb, ib] = await Promise.all([
      file.boundingBox(),
      controls.boundingBox(),
      field.boundingBox(),
    ]);
    assert.ok(
      cb.x >= fb.x + fb.width &&
        cb.width >= 44 &&
        cb.height >= 44 &&
        cb.y < ib.y &&
        fb.y < cb.y + cb.height,
      "controls stay to the right and above input",
    );
    assert.ok(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
    );
    await field.fill("保留这份未发送草稿");
    await page.screenshot({ path: join(out, "composer-" + width + ".png") });
    await controls.click();
    const dialog = page.getByRole("dialog", { name: "会话设置", exact: true });
    await dialog.getByText(/当前.*Opus.*high.*标准速度.*手动审批/).waitFor();
    await dialog.getByRole("combobox", { name: "速度", exact: true }).click();
    await dialog.getByRole("option", { name: "Fast", exact: true }).click();
    await dialog.getByRole("button", { name: "关闭会话设置" }).click();
    assert.equal(await field.inputValue(), "保留这份未发送草稿");
    assert.equal(changes.length, 0);
    await field.fill("/effort high");
    await field.press("Control+Enter");
    const effort = dialog.getByRole("combobox", {
      name: "推理强度",
      exact: true,
    });
    await effort.waitFor();
    await page.waitForFunction(
      () => document.activeElement?.getAttribute("aria-label") === "推理强度",
    );
    await effort.click();
    await dialog.getByRole("option", { name: "xhigh", exact: true }).click();
    await dialog.getByRole("combobox", { name: "Ultracode" }).click();
    await dialog.getByRole("option", { name: "开启", exact: true }).click();
    await dialog.getByRole("combobox", { name: "权限模式" }).click();
    await dialog.getByRole("option", { name: /Bypass/ }).click();
    await page.screenshot({ path: join(out, "editor-" + width + ".png") });
    await dialog.getByRole("button", { name: "应用并重连会话" }).click();
    assert.equal(changes.length, 1);
    assert.equal(changes[0].settings.effort, "xhigh");
    assert.equal(changes[0].settings.ultracode, "on");
    assert.equal(changes[0].settings.permission, "bypassPermissions");
    assert.equal(changes[0].settings_connection, "first-guest-channel");
    await dialog.getByText("已重新连接到原会话。").waitFor();
    await dialog.getByText(/当前.*Opus.*xhigh/).waitFor();
    assert.equal(submissions.length, 0);
    session.active = true;
    session.revision++;
    session.turns[0].status = "running";
    await page.reload();
    await controls.click();
    await page.waitForFunction(
      () => document.querySelector("dialog[open] .primary")?.disabled === true,
    );
    assert.equal(changes.length, 1);
    assert.deepEqual(errors, []);
    await page.close();
  }
  console.log(
    "Narrow/folded tablet composer placement, slash focus, preferences, draft preservation and active-turn gate passed.",
  );
} finally {
  await browser.close();
}
