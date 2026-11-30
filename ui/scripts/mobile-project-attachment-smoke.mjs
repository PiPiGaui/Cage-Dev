import assert from "node:assert/strict";
import { createRequire } from "node:module";
const { chromium } = createRequire(import.meta.url)(
  process.env.CAGE_PLAYWRIGHT_MODULE || "playwright",
);
const base = process.env.CAGE_UI_URL || "http://127.0.0.1:5399";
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
  page.setDefaultTimeout(7000);
  const id = "11db1cdf-bc61-43c4-8892-4eb32174105c",
    workspace = "/work/qa";
  const bytes = {
    "note.txt": Buffer.from("A computer file, not a path prompt."),
    "pages.pdf": Buffer.from("%PDF-1.4\nFixture PDF"),
    "stale.txt": Buffer.from("stale"),
  };
  function entry(name) {
    return { name, size: bytes[name].length, dir: false, version: "v1" };
  }
  const session = {
    id,
    workspace,
    generation: id,
    revision: 1,
    title: "QA",
    active: false,
    can_send: true,
    terminal_available: true,
    desktop_terminal_id: "test",
    turns: [],
  };
  const reads = [],
    uploads = [],
    sends = [],
    writes = [];
  const errors = [];
  page.on("pageerror", (error) => errors.push(error.message));
  await page.addInitScript(
    ({ id, workspace }) => {
      history.replaceState(
        { cageCLI: { tool: "code", project: workspace, session: id } },
        "",
      );
      window.__cageDevices = {
        current: "qa",
        devices: [{ id: "qa", name: "My Mac" }],
      };
      window.testCommands = [];
      window.CageDevices = {
        postMessage: (msg) => window.testCommands.push(JSON.parse(msg)),
      };
    },
    { id, workspace },
  );
  let pendingNote;
  const allowNote = new Promise((resolve) => {
    pendingNote = resolve;
  });
  await page.route("**/link-file?**", async (route) => {
    const q = new URL(route.request().url()).searchParams,
      name = q.get("path");
    reads.push(name);
    assert.equal(q.get("session"), id);
    assert.equal(q.get("root"), "project");
    assert.equal(q.get("version"), "v1");
    if (name === "note.txt") await allowNote;
    if (name === "stale.txt")
      return route.fulfill({ status: 409, body: "File changed" });
    return route.fulfill({
      body: bytes[name],
      headers: {
        ETag: '"v1"',
        "Content-Length": String(bytes[name].length),
        "Content-Type": "application/octet-stream",
      },
    });
  });
  await page.route("**/api/**", async (route) => {
    const r = route.request(),
      p = new URL(r.url()).pathname,
      data = r.postDataJSON() || {};
    let v = {};
    if (p.endsWith("/projects"))
      v = {
        host: "QA",
        ready: true,
        projects: [{ name: "Project", path: workspace }],
        shared_sessions: true,
      };
    else if (p.endsWith("/sessions")) v = { sessions: [session] };
    else if (p.endsWith("/" + id)) v = session;
    else if (p.endsWith("/account"))
      v = { session, supported: false, candidates: [] };
    else if (p.endsWith("/files") || p.endsWith("/file-browser")) {
      if (data.action === "roots")
        v = { roots: [{ id: "project", name: "Project", writable: true }] };
      else if (data.action === "list")
        v = { entries: Object.keys(bytes).map(entry) };
      else if (data.action === "stat") v = entry(data.path);
      else writes.push(data);
    } else if (p.endsWith("/attachments")) {
      uploads.push(data);
      v = {
        received: data.offset + Buffer.from(data.data, "base64").length,
        attachment_id: data.transfer,
        metadata_policy: "transfermeta-v1",
      };
    } else if (p.endsWith("/messages")) {
      sends.push(data);
      session.acknowledged_request_id = data.request_id;
      session.revision++;
      session.turns.push({
        id: data.request_id,
        prompt: data.text,
        status: "completed",
        text: "done",
        attachments: uploads.map((a) => ({
          id: a.transfer,
          name: a.name,
          size: a.size,
          mime_type: a.mime_type,
        })),
      });
      v = session;
    }
    await route.fulfill({ json: v });
  });
  await page.goto(base + "/mobile.html");
  const composer = page.locator("form.compose"),
    input = composer.getByRole("textbox", { name: "消息" }),
    original = "  正文\n保持原样  ";
  const files = composer.getByRole("button", { name: "文件", exact: true }),
    directory = page.getByRole("dialog", { name: "项目文件" });
  await input.fill(original);
  await files.click();
  await directory.getByRole("button", { name: /stale\.txt/ }).click();
  await directory.getByRole("button", { name: "添加到当前会话" }).click();
  await directory.getByText(/已移走或改变/).waitFor();
  assert.equal(await composer.locator(".attachment-chip").count(), 0);
  await directory.getByRole("button", { name: /note\.txt/ }).click();
  await directory
    .getByRole("button", { name: "添加到当前会话" })
    .evaluate((el) => {
      el.click();
      el.click();
    });
  await directory.getByRole("button", { name: "正在添加…" }).waitFor();
  pendingNote();
  await composer.getByRole("button", { name: "预览 note.txt" }).waitFor();
  assert.equal(reads.filter((k) => k === "note.txt").length, 1);
  await files.click();
  await directory.getByRole("button", { name: /pages\.pdf/ }).click();
  await directory.getByRole("button", { name: "打开", exact: true }).click();
  const detail = page.getByRole("dialog", { name: "pages.pdf" });
  await detail.getByRole("button", { name: "阅读 PDF" }).click();
  assert(
    await page.evaluate(() =>
      window.testCommands.some((x) => x.action === "previewPDF"),
    ),
  );
  await detail.getByRole("button", { name: "添加到当前会话" }).click();
  await composer.getByRole("button", { name: "预览 pages.pdf" }).waitFor();
  assert.equal(await input.inputValue(), original);
  assert.deepEqual(sends, []);
  assert.deepEqual(uploads, []);
  assert.deepEqual(writes, []);
  await page.getByRole("button", { name: "展开侧栏", exact: true }).click();
  await page.getByRole("button", { name: "电脑文件", exact: true }).click();
  const global = page.getByRole("dialog", { name: "电脑文件" });
  await global.getByRole("button", { name: /note\.txt/ }).click();
  assert.equal(
    await global.getByRole("button", { name: "添加到当前会话" }).count(),
    0,
  );
  await global.getByRole("button", { name: "关闭", exact: true }).click();
  await page.keyboard.press("Escape");
  await composer.getByRole("button", { name: "发送", exact: true }).click();
  await page
    .getByRole("article", { name: "你的消息" })
    .getByText("pages.pdf", { exact: true })
    .waitFor();
  assert.equal(sends.length, 1);
  assert.equal(sends[0].text, original);
  assert.deepEqual(
    uploads.map((x) => x.name),
    ["note.txt", "pages.pdf"],
  );
  for (const file of uploads)
    assert.deepEqual(Buffer.from(file.data, "base64"), bytes[file.name]);
  assert.deepEqual(writes, []);
  assert.deepEqual(errors, []);
  console.log(
    "Session selection, PDF detail, native preview, original bytes, version rejection, double click and workspace-only view passed.",
  );
} finally {
  await browser.close();
}
