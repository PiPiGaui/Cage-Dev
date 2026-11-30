// Exercise the normal phone composer against an isolated paired-host fixture.
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { randomUUID } from "node:crypto";
const { chromium } = createRequire(import.meta.url)(
  process.env.CAGE_PLAYWRIGHT_MODULE || "playwright",
);
const browser = await chromium.launch({
  executablePath: process.env.CAGE_TEST_BROWSER_PATH,
});
const base = process.env.CAGE_UI_URL || "http://127.0.0.1:5399";
try {
  for (const scenario of [
    "stop",
    "occupied",
    "legacy",
    "failure",
    "service interruption",
    "paused",
  ]) {
    const conflict = scenario === "occupied",
      legacy = scenario === "legacy";
    const ignored = ["failure", "service interruption", "paused"].includes(
      scenario,
    );
    const status = legacy
      ? "stopped"
      : scenario === "failure"
        ? "failed"
        : scenario === "service interruption"
          ? "interrupted"
          : "running";
    const id = randomUUID(),
      turnID = randomUUID(),
      workspace = "/qa/interruption";
    const original = "  校验换行\n原始内容🙂  ",
      extra = "已有的另一份草稿";
    const session = {
      id,
      title: "中断测试",
      workspace,
      generation: randomUUID(),
      revision: 1,
      terminal_available: true,
      desktop_terminal_id: "host-test-terminal",
      can_send: true,
      active: status === "running",
      paused: scenario === "paused",
      turns: [
        {
          id: turnID,
          prompt: original,
          text: "已生成的部分",
          status,
          tools: [],
          attachments: legacy
            ? [
                {
                  id: randomUUID(),
                  name: "original.pdf",
                  mime_type: "application/pdf",
                  size: 30,
                },
              ]
            : [],
        },
      ],
    };
    let claimed = false,
      stops = 0,
      sends = 0,
      checks = 0;
    async function open() {
      // A fresh context mimics reconnecting with a new native loopback origin.
      const page = await browser.newPage({
        viewport: { width: 390, height: 844 },
        userAgent: "CageMobile/1",
        isMobile: true,
      });
      page.setDefaultTimeout(6000);
      await page.addInitScript(
        ({ id, workspace }) =>
          history.replaceState(
            { cageCLI: { tool: "code", project: workspace, session: id } },
            "",
          ),
        { id, workspace },
      );
      await page.route("**/api/**", (r) => {
        const path = new URL(r.request().url()).pathname;
        let json = {};
        if (path.endsWith("/projects"))
          json = {
            host: "QA",
            ready: true,
            projects: [{ name: "QA", path: workspace }],
          };
        if (path.endsWith("/sessions")) json = { sessions: [session] };
        if (path.endsWith("/" + id)) json = session;
        if (path.endsWith("/account"))
          json = { session, supported: false, candidates: [] };
        if (path.endsWith("/stop")) {
          assert.equal(r.request().postDataJSON().request_id, turnID);
          stops++;
          session.revision++;
          session.active = false;
          session.turns[0].status = "stopped";
          json = session;
        }
        if (path.endsWith("/interrupt-draft")) {
          const body = r.request().postDataJSON();
          assert.equal(body.turn_id, turnID);
          assert.equal(body.generation, session.generation);
          if (body.action === "ack") claimed = true;
          else checks++;
          json = { available: !claimed };
        }
        if (path.endsWith("/messages")) sends++;
        return r.fulfill({ json });
      });
      await page.goto(base + "/mobile.html");
      return page;
    }
    const page = await open(),
      field = page.getByRole("textbox", { name: "消息", exact: true });
    if (ignored) {
      await page
        .getByText(original.trim().split("\n")[0], { exact: false })
        .first()
        .waitFor();
      assert.equal(await field.inputValue(), "");
      assert.equal(checks, 0);
      assert.equal(stops, 0);
      assert.equal(sends, 0);
      await page.close();
      continue;
    }
    if (conflict) {
      await field.fill("队列中");
      await page.getByRole("button", { name: "加入待发队列" }).click();
      await field.fill(extra);
    }
    if (!legacy)
      await page.getByRole("button", { name: "停止运行", exact: true }).click();
    if (conflict) {
      const button = page.getByRole("button", {
        name: "取回中断消息并保留草稿",
      });
      await button.waitFor();
      assert.equal(await field.inputValue(), extra);
      assert.equal(claimed, false);
      await button.click();
      await page.getByRole("button", { name: "继续发送" }).waitFor();
    }
    const want = conflict ? original + "\n\n" + extra : original;
    await page.waitForFunction(
      (want) =>
        document.querySelector('textarea[aria-label="消息"]')?.value === want,
      want,
    );
    await page
      .waitForResponse(
        (r) =>
          r.url().endsWith("/interrupt-draft") &&
          r.request().postDataJSON()?.action === "ack",
        { timeout: 500 },
      )
      .catch(() => {});
    assert.equal(claimed, true);
    assert.equal(stops, legacy ? 0 : 1);
    assert.equal(sends, 0);
    if (legacy)
      await page
        .locator("form.compose")
        .getByText("original.pdf", { exact: true })
        .waitFor();
    assert.equal(await page.getByText("已停止", { exact: true }).count(), 1);
    await field.fill("");
    await page.close();
    const reopened = await open();
    await reopened
      .waitForResponse((r) => r.url().endsWith("/interrupt-draft"), {
        timeout: 500,
      })
      .catch(() => {});
    assert.equal(
      await reopened
        .getByRole("textbox", { name: "消息", exact: true })
        .inputValue(),
      "",
    );
    assert(checks >= 2);
    assert.equal(sends, 0);
    await reopened.close();
  }
  console.log(
    "Stopped input restored once with whitespace intact. Conflicting draft and queue preserved; no messages sent on recovery or reopening.",
  );
} finally {
  await browser.close();
}
