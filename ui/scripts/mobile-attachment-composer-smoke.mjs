// Start the UI dev server, then set CAGE_UI_URL and CAGE_PLAYWRIGHT_MODULE as in other mobile smoke tests.
import assert from "node:assert/strict";
import { createRequire } from "node:module";
const require = createRequire(import.meta.url);
const { chromium } = require(
  process.env.CAGE_PLAYWRIGHT_MODULE || "playwright",
);
const browser = await chromium.launch({
  executablePath: process.env.CAGE_TEST_BROWSER_PATH,
});
try {
  const doc = await browser.newPage();
  await doc.setContent(
    '<p>First page</p><p style="break-before:page">Second page</p>',
  );
  const pdf = await doc.pdf();
  await doc.close();
  for (const running of [false, true]) {
    const page = await browser.newPage({
      viewport: { width: 390, height: 844 },
      userAgent: "CageMobile/1",
      isMobile: true,
      hasTouch: true,
    });
    const id = "ab35ae1d-1656-4dcf-8f76-4234e6be3885",
      workspace = "/work/test";
    const session = {
      id,
      workspace,
      title: "QA",
      generation: id,
      revision: 1,
      terminal_available: true,
      desktop_terminal_id: "test-terminal",
      can_send: true,
      active: running,
      turns: running ? [{ id: "qa-turn", status: "running", tools: [] }] : [],
    };
    await page.addInitScript(() => {
      window.__cageDevices = {
        current: "qa",
        devices: [{ id: "qa", name: "QA" }],
        hiddenTools: [],
        localPDFPreview: true,
      };
      const b = new EventTarget();
      window.__testPDFBytes = [];
      b.postMessage = (json) => {
        const m = JSON.parse(json);
        if (m.action !== "previewLocalPDF" || m.cancel) return;
        window.__testPDFBytes.push(
          ...Array.from(atob(m.data), (c) => c.charCodeAt(0)),
        );
        queueMicrotask(() =>
          b.dispatchEvent(
            new MessageEvent("message", {
              data: JSON.stringify({ action: m.action, id: m.id, ok: true }),
            }),
          ),
        );
      };
      window.CageDevices = b;
    });
    const uploads = [],
      messages = [],
      projectWrites = [],
      errors = [];
    const fileNames = new Map();
    let rejectUpload = false;
    page.on("pageerror", (e) => errors.push(e.message));
    page.setDefaultTimeout(6500);
    await page.addInitScript(
      ({ id, workspace }) =>
        history.replaceState(
          { cageCLI: { tool: "code", project: workspace, session: id } },
          "",
        ),
      { id, workspace },
    );
    await page.route("**/api/**", (r) => {
      const req = r.request(),
        path = new URL(req.url()).pathname;
      if (path.endsWith("/projects"))
        return r.fulfill({
          json: {
            host: "test",
            ready: true,
            projects: [{ path: workspace, name: "QA" }],
            shared_sessions: true,
          },
        });
      if (path.endsWith("/sessions"))
        return r.fulfill({ json: { sessions: [session] } });
      if (path.endsWith("/" + id)) return r.fulfill({ json: session });
      if (path.endsWith("/account"))
        return r.fulfill({
          json: { session, supported: false, candidates: [] },
        });
      if (path.endsWith("/files") && req.method() === "POST")
        projectWrites.push(req.postDataJSON());
      if (path.endsWith("/attachments")) {
        const data = req.postDataJSON();
        uploads.push(data);
        if (rejectUpload)
          return r.fulfill({ status: 415, body: "暂不接受这个文件" });
        fileNames.set(data.transfer, {
          id: data.transfer,
          name: data.name,
          size: data.size,
          mime_type: data.mime_type,
        });
        return r.fulfill({
          json: {
            received: data.offset + Buffer.from(data.data, "base64").length,
            attachment_id: data.transfer,
            metadata_policy: "transfermeta-v1",
          },
        });
      }
      if (path.endsWith("/messages")) {
        const body = req.postDataJSON();
        messages.push(body);
        session.acknowledged_request_id = body.request_id;
        session.revision++;
        session.turns.push({
          id: body.request_id,
          prompt: body.text,
          attachments: (body.attachments || []).map((x) => fileNames.get(x)),
          status: "completed",
          tools: [],
        });
        return r.fulfill({ json: session });
      }
      return r.fulfill({ json: {} });
    });
    await page.goto(
      (process.env.CAGE_UI_URL || "http://127.0.0.1:5399") + "/mobile.html",
    );
    const composer = page.locator("form.compose"),
      input = composer.getByRole("textbox", { name: "消息", exact: true });
    const paste = async () => {
      assert.equal(
        await input.evaluate((el, bytes) => {
          const dt = new DataTransfer();
          dt.items.add(
            new File([Uint8Array.from(bytes)], "two-pages.pdf", {
              type: "application/pdf",
            }),
          );
          return el.dispatchEvent(
            new ClipboardEvent("paste", {
              bubbles: true,
              cancelable: true,
              clipboardData: dt,
            }),
          );
        }, Array.from(pdf)),
        false,
      );
    };
    const text = running ? "" : "  /effort\n原样   ";
    await input.fill(text);
    await composer
      .locator("input[type=file]:not([accept])")
      .setInputFiles({
        name: "small.png",
        mimeType: "image/png",
        buffer: Buffer.from(
          "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAusB9WlJL6MAAAAASUVORK5CYII=",
          "base64",
        ),
      });
    await composer.getByRole("button", { name: "预览 small.png" }).click();
    await page.getByRole("img", { name: "small.png" }).waitFor();
    await page
      .getByRole("dialog")
      .getByRole("button", { name: "关闭", exact: true })
      .click();
    await composer.getByRole("button", { name: "移除附件 small.png" }).click();
    await paste();
    await composer
      .getByRole("button", { name: "预览 two-pages.pdf" })
      .waitFor();
    assert.equal(await composer.getByRole("button", { name: "粘贴文件" }).count(), 0);
    const pasteText = composer.getByRole("button", { name: "粘贴文本" });
    const snippet = "  你好🙂\n<example>  ";
    await page.evaluate((sample) => {
      Object.defineProperty(navigator, "clipboard", {
        configurable: true,
        value: { readText: async () => sample },
      });
    }, snippet);
    await input.fill("left OLD right");
    await input.evaluate(el => el.setSelectionRange(5, 8));
    await pasteText.click();
    assert.equal(await input.inputValue(), "left " + snippet + " right");
    assert.equal(await input.evaluate(el => el.selectionStart), 5 + snippet.length);
    await composer.getByRole("button", { name: "预览 two-pages.pdf" }).waitFor();
    await page.evaluate(() => { navigator.clipboard.readText = async () => ""; });
    await pasteText.click();
    await composer.getByText("剪贴板中没有文字。", {exact:true}).waitFor();
    assert.equal(await input.inputValue(), "left " + snippet + " right");
    await page.evaluate(() => { navigator.clipboard.readText = async () => { throw new DOMException("denied", "NotAllowedError"); }; });
    await pasteText.click();
    await composer.getByText(/未能读取剪贴板/).waitFor();
    await page.evaluate(() => { navigator.clipboard.readText = () => new Promise(resolve => { window.finishPaste = resolve; }); });
    await pasteText.click();
    await input.fill("newer draft");
    await page.evaluate(() => window.finishPaste("late"));
    await composer.getByText(/光标或草稿已变化/).waitFor();
    assert.equal(await input.inputValue(), "newer draft");
    assert.deepEqual(messages, []);
    assert.deepEqual(uploads, []);
    await input.fill(text);
    await composer.getByRole("button", { name: "预览 two-pages.pdf" }).click();
    await page.waitForFunction(() => window.__testPDFBytes.length > 0);
    assert.deepEqual(
      Buffer.from(await page.evaluate(() => window.__testPDFBytes)),
      pdf,
    );
    assert.equal(await input.inputValue(), text);
    assert.deepEqual(uploads, []);
    assert.deepEqual(projectWrites, []);
    assert.deepEqual(messages, []);
    if (!running) {
      rejectUpload = true;
      await composer.getByRole("button", { name: "发送", exact: true }).click();
      await composer
        .getByRole("button", { name: "预览 two-pages.pdf" })
        .waitFor();
      assert.equal(await input.inputValue(), text);
      assert.deepEqual(messages, []);
      rejectUpload = false;
    } else {
      await composer.getByRole("button", { name: "加入待发队列" }).click();
      const queued = page.getByRole("article", { name: "排队待发消息" });
      await queued
        .getByRole("button", { name: "预览 two-pages.pdf" })
        .waitFor();
      assert.deepEqual(uploads, []);
      assert.deepEqual(messages, []);
    }
    const action = running
      ? page.getByRole("button", { name: "立即发送" })
      : composer.getByRole("button", { name: "发送", exact: true });
    await Promise.all([
      page.waitForRequest((r) => r.url().endsWith("/messages")),
      action.click(),
    ]);
    await page
      .getByRole("article", { name: "你的消息" })
      .getByText("two-pages.pdf", { exact: true })
      .waitFor();
    assert.equal(await composer.locator(".attachment-chip").count(), 0);
    assert.equal(messages.length, 1);
    assert.equal(messages[0].text, text);
    assert.equal(messages[0].attachments[0], uploads.at(-1).transfer);
    assert.equal(messages[0].send_now, running ? true : undefined);
    assert.deepEqual(Buffer.from(uploads.at(-1).data, "base64"), pdf);
    assert.deepEqual(projectWrites, []);
    assert.deepEqual(errors, []);
    console.log(
      running
        ? "file-only PDF queued locally and sent now without changing text"
        : "picker and PDF clipboard preserved original whitespace, preview/removal worked, failure restored bytes and retry sent only the requested text and file",
    );
    await page.close();
  }
} finally {
  await browser.close();
}
