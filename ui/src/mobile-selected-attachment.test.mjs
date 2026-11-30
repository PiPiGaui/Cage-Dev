import test from "node:test";
import assert from "node:assert/strict";

globalThis.location = new URL("http://127.0.0.1/");
const { selectedFileAttachment, messageAttachmentLimit } =
  await import("./mobile-cli/session-files.mjs");
const id = "11db1cdf-bc61-43c4-8892-4eb32174105c",
  selection = { root: "project", path: "two pages.pdf" };
const info = { name: "two pages.pdf", size: 3, version: "v1" };
function reply(data, version = info.version, size = info.size) {
  return new Response(data, {
    headers: {
      "Content-Type": "application/octet-stream",
      "Content-Length": String(size),
      ETag: '"' + version + '"',
    },
  });
}

test("computer file snapshots honor the displayed version, size, and document MIME", async (t) => {
  const contents = new Uint8Array([1, 2, 3]);
  const stub = t.mock.method(globalThis, "fetch", async (url, options) => {
    const q = new URL(url);
    assert.equal(q.origin, location.origin);
    assert.equal(q.searchParams.get("session"), id);
    assert.equal(q.searchParams.get("version"), "v1");
    assert.equal(q.searchParams.get("path"), selection.path);
    assert.equal(options.credentials, "same-origin");
    return reply(contents);
  });
  const doc = await selectedFileAttachment(id, selection, info);
  assert.equal(doc.mime_type, "application/pdf");
  assert.equal(doc.name, info.name);
  assert.deepEqual(new Uint8Array(await doc.file.arrayBuffer()), contents);
  for (const [name, type] of [
    ["settings.cfg", "text/plain"],
    ["text.txt", "text/plain"],
    [
      "sheet.xlsx",
      "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
    ],
    ["photo.jpg", "image/jpeg"],
  ]) {
    stub.mock.mockImplementation(async () => reply(contents));
    const result = await selectedFileAttachment(
      id,
      { root: "project", path: name },
      { ...info, name },
    );
    assert.equal(result.mime_type, type);
  }
  for (const bad of [
    () => reply(contents, "v2"),
    () => reply(contents, "v1", 10),
    () => reply(new Uint8Array(2)),
  ]) {
    stub.mock.mockImplementation(async () => bad());
    await assert.rejects(
      selectedFileAttachment(id, selection, info),
      /改变|不完整/,
    );
  }
  const calls = stub.mock.callCount();
  await assert.rejects(
    selectedFileAttachment(id, selection, {
      ...info,
      size: messageAttachmentLimit + 1,
    }),
    /64 MiB/,
  );
  await assert.rejects(
    selectedFileAttachment(id, selection, { ...info, name: "movie.mp4" }),
    /不支持/,
  );
  assert.equal(stub.mock.callCount(), calls);
});

test("computer file picker accepts plain documents without known extensions and refuses binary snapshots", async t => {
  const input=new TextEncoder().encode("location = 23.4\r\noffset = +08:00\n中文");
  const stub=t.mock.method(globalThis,"fetch",async()=>reply(input,"v1",input.length));
  for(const name of ["Makefile","LICENSE",".env",".gitignore","app.notes","source.ts","config.yaml"]) {
    const file=await selectedFileAttachment(id,{root:"project",path:name},{name,size:input.length,version:"v1"});
    assert.equal(file.mime_type,"text/plain");assert.deepEqual(new Uint8Array(await file.file.arrayBuffer()),input);
  }
  const bad=new Uint8Array(600);bad.fill(65);bad[599]=0;
  stub.mock.mockImplementation(async()=>reply(bad,"v1",bad.length));
  await assert.rejects(selectedFileAttachment(id,selection,{name:"opaque.bin",size:bad.length,version:"v1"}),/不支持/);
});
