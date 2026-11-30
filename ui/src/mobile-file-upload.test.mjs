import assert from "node:assert/strict";
import test from "node:test";

globalThis.location = new URL("http://127.0.0.1/");
const { clipboardFiles, draftFile, submitMobileMessage } =
  await import("./mobile-cli/session-files.mjs");
const id = "0bb76940-81ad-485d-ace4-0a1d335bffaa";
const path = "/api/mobile/cli/sessions/" + id;

test("attachment retry recovers the paired link with a read before resending identical bytes", async (t) => {
  const file = new File(["First page\nSecond page"], "two-pages.pdf");
  const calls = [];
  let connected = false;
  t.mock.method(globalThis, "fetch", async (url, options) => {
    calls.push({ url, options });
    if (url === "/api/mobile/cli/projects") {
      connected = true;
      return Response.json({ projects: [] });
    }
    if (!connected) return new Response("link interrupted", { status: 502 });
    if (url === path + "/messages") return Response.json({ accepted: true });
    const body = JSON.parse(options.body);
    return Response.json({ received: file.size, metadata_policy: "transfermeta-v1", attachment_id: body.transfer });
  });
  const receipt = await submitMobileMessage(id, {
    request_id: "r",
    text: "",
    attachments: [await draftFile(file)],
  });
  assert.equal(receipt.accepted, true);
  assert.deepEqual(
    calls.map(({ url, options }) => [url, options.method]),
    [
      [path + "/attachments", "POST"],
      ["/api/mobile/cli/projects", "GET"],
      [path + "/attachments", "POST"],
      [path + "/messages", "POST"],
    ],
  );
  assert.equal(calls[0].options.body, calls[2].options.body);
});

test("a refused attachment keeps the host permission decision", async (t) => {
  const calls = [];
  t.mock.method(globalThis, "fetch", async (url) => {
    calls.push(url);
    return new Response("Permission required", { status: 403 });
  });
  await assert.rejects(
    submitMobileMessage(id, {
      request_id: "r",
      text: "",
      attachments: [await draftFile(new File(["sample"], "sample.txt"))],
    }),
    { status: 403 },
  );
  assert.deepEqual(calls, [path + "/attachments"]);
});

test("picking or pasting a PDF keeps its bytes on the client until sending", async (t) => {
  const content = "%PDF-1.7\n" + "PDF data".repeat(14000);
  const pdf = new File([content], "two pages.pdf", { type: "application/pdf" });
  const calls = [],
    messageCalls = [],
    received = [];
  t.mock.method(globalThis, "fetch", async (url, options) => {
    const body = JSON.parse(options.body);
    calls.push(url);
    if (url.endsWith("/attachments")) {
      assert.equal(url, "/api/mobile/cli/sessions/" + id + "/attachments");
      assert.equal(body.mime_type, "application/pdf");
      assert.equal(body.name, pdf.name);
      const chunk = Buffer.from(body.data, "base64");
      assert.equal(
        body.offset,
        received.reduce((sum, b) => sum + b.length, 0),
      );
      received.push(chunk);
      return Response.json({
        received: body.offset + chunk.length,
        metadata_policy: "transfermeta-v1", attachment_id: body.transfer,
      });
    }
    assert.equal(url, "/api/mobile/cli/sessions/" + id + "/messages");
    messageCalls.push(body);
    return Response.json({ accepted: true });
  });
  assert.deepEqual(clipboardFiles({ items: [{ kind: "string" }] }), []);
  assert.deepEqual(
    clipboardFiles({
      files: [pdf],
      items: [{ kind: "file", getAsFile: () => pdf }],
    }),
    [pdf],
  );
  const attachment = await draftFile(
    clipboardFiles({ items: [{ kind: "file", getAsFile: () => pdf }] })[0],
  );
  assert.notEqual(attachment.file, pdf);
  assert.equal(await attachment.file.text(), content);
  assert.deepEqual(calls, []);
  const text = "  /effort\n看看此页  ";
  const item = { request_id: "same-request", text, attachments: [attachment] };
  await submitMobileMessage(id, item);
  assert.equal(Buffer.concat(received).toString(), content);
  const first = {
    request_id: item.request_id,
    text,
    metadata_policy: "transfermeta-v1", attachments: [attachment.id],
  };
  assert.deepEqual(messageCalls, [first]);
  const chunks = received.length;
  await submitMobileMessage(id, item);
  assert.equal(received.length, chunks);
  assert.deepEqual(messageCalls, [first, first]);
  await submitMobileMessage(id, {
    request_id: "only-file",
    text: "",
    attachments: [attachment],
  });
  assert.deepEqual(messageCalls.at(-1), {
    request_id: "only-file",
    text: "",
    metadata_policy: "transfermeta-v1", attachments: [attachment.id],
  });
});

test("private admission refusal never sends chat text or writes into the project", async (t) => {
  const attachment = await draftFile(
    new File(["bytes"], "sample.pdf", { type: "application/pdf" }),
  );
  const calls = [];
  t.mock.method(globalThis, "fetch", async (url) => {
    calls.push(url);
    return new Response("unsupported format", { status: 415 });
  });
  await assert.rejects(
    submitMobileMessage(id, {
      request_id: "r",
      text: "",
      attachments: [attachment],
    }),
    { attachmentUpload: true, status: 415 },
  );
  assert.equal(await attachment.file.text(), "bytes");
  assert.deepEqual(calls, ["/api/mobile/cli/sessions/" + id + "/attachments"]);
});

test("a discarded host upload can be staged again from the original File", async t => {
  const item = {request_id:"retry",text:"",attachments:[await draftFile(new File(["hello"],"a.txt",{type:"text/plain"}))]};
  let chunks = 0;
  t.mock.method(globalThis, "fetch", async (url, options) => {
    if (url.endsWith("/attachments")) {
      chunks++;
      const chunk = JSON.parse(options.body);
      return Response.json({received:5,metadata_policy:"transfermeta-v1",attachment_id:chunk.transfer});
    }
    if (chunks === 1) return new Response("attachment expired",{status:403});
    return Response.json({accepted:true});
  });
  await assert.rejects(submitMobileMessage(id,item),{status:403});
  assert.deepEqual(await submitMobileMessage(id,item),{accepted:true});
  assert.equal(chunks,2);
});

test("the local draft outlives its temporary clipboard URI", async () => {
  let permitted=true;
  const original=new File(["unique clipboard bytes"],"clipboard.pdf",{type:"application/pdf"});
  const fromURI={
    name:original.name,size:original.size,type:original.type,lastModified:original.lastModified,
    async arrayBuffer() {if (!permitted) throw Error("URI revoked");return original.arrayBuffer();}
  };
  const snapshot=await draftFile(fromURI);
  permitted=false;
  await assert.rejects(fromURI.arrayBuffer(),/revoked/);
  assert.equal(await snapshot.file.text(),"unique clipboard bytes");
  assert.equal(snapshot.file.type,"application/pdf");
  let attempted=false;
  await assert.rejects(draftFile({...fromURI,size:65*1024*1024,arrayBuffer(){attempted=true;}}),/64 MiB/);
  assert.equal(attempted,false);
});

test("recovered attachment handles are only retried in their original session", async t => {
  const attachment = { id: crypto.randomUUID(), name:"original.pdf", size:10, recoveredFrom:id };
  const message = {request_id:crypto.randomUUID(), text:"original", attachments:[attachment]};
  const calls = [];
  t.mock.method(globalThis, "fetch", async (url, options) => {
    calls.push([url,JSON.parse(options.body)]);
    return Response.json({ok:true});
  });
  await assert.rejects(submitMobileMessage("other", message), /请重新选择此附件/);
  await submitMobileMessage(id,message);
  assert.deepEqual(calls,[[path+"/messages",{request_id:message.request_id,text:"original",metadata_policy:"transfermeta-v1",attachments:[attachment.id]}]]);
});


test("attachments never reach a model through a host without metadata cleanup", async t => {
  const calls = [];
  t.mock.method(globalThis, "fetch", async (url, options) => {
    calls.push(url);
    const body = JSON.parse(options.body);
    return Response.json({ received: body.size, attachment_id: body.transfer });
  });
  const file = await draftFile(new File(["private"], "sample.txt", {type:"text/plain"}));
  await assert.rejects(submitMobileMessage(id, {request_id:"r", text:"", attachments:[file]}), /元数据清理/);
  assert.deepEqual(calls, [path + "/attachments"]);
});
