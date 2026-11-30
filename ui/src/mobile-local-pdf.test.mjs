import test from "node:test";
import assert from "node:assert/strict";
import { previewAndroidPDF } from "./mobile-cli/local-pdf.mjs";

test("local PDF preview transfers the original bytes with per-chunk native acknowledgement", async (t) => {
  const bytes = "%PDF-1.7\n" + "body".repeat(28000);
  const file = new File([bytes], "本机预览.pdf", { type: "application/pdf" });
  const parts = [];
  const bridge = new EventTarget();
  let expectedID;
  bridge.postMessage = (json) => {
    const message = JSON.parse(json);
    assert.equal(message.action, "previewLocalPDF");
    assert.equal(message.size, file.size);
    expectedID ??= message.id;
    assert.equal(message.id, expectedID);
    assert.equal(message.offset, Buffer.concat(parts).length);
    parts.push(Buffer.from(message.data, "base64"));
    queueMicrotask(() =>
      bridge.dispatchEvent(
        new MessageEvent("message", {
          data: JSON.stringify({
            id: message.id,
            action: "previewLocalPDF",
            ok: true,
          }),
        }),
      ),
    );
  };
  const prior = globalThis.window;
  globalThis.window = { CageDevices: bridge };
  t.after(() => {
    globalThis.window = prior;
  });
  t.mock.method(globalThis, "fetch", () =>
    assert.fail("native draft preview must not contact the host"),
  );
  await previewAndroidPDF(file, new AbortController().signal);
  assert.equal(Buffer.concat(parts).toString("utf8"), bytes);
  assert(parts.length > 1);
});

test("cancelling the preview discards a partial native file", async (t) => {
  const bridge = new EventTarget(),
    controller = new AbortController(),
    commands = [];
  bridge.postMessage = (json) => {
    commands.push(JSON.parse(json));
    if (commands.length === 1) queueMicrotask(() => controller.abort());
  };
  const prior = globalThis.window;
  globalThis.window = { CageDevices: bridge };
  t.after(() => {
    globalThis.window = prior;
  });
  await assert.rejects(
    previewAndroidPDF(new File(["%PDF-fixture"], "a.pdf"), controller.signal),
    { name: "AbortError" },
  );
  assert.equal(commands.length, 2);
  assert.equal(commands[0].id, commands[1].id);
  assert.equal(commands[1].cancel, true);
});
