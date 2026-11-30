import { request, sessionPath } from "./transport.mjs";
import { retryableSessionError, sessionRetryDelay, sessionRetryLimit, waitForSessionRetry } from "./session-recovery.mjs";
export function clipboardFiles(clipboard) {
  const files = Array.from(clipboard?.files || []);
  if (files.length) return files;
  return Array.from(clipboard?.items || [])
    .filter(item => item.kind === "file")
    .map(item => item.getAsFile())
    .filter(Boolean);
}
// The host admits at most 64 MiB of original file bytes per message.
export const messageAttachmentLimit = 64 * 1024 * 1024;

function fileAttachment(file) {
  return { id: crypto.randomUUID(), name: file.name, mime_type: file.type || "application/octet-stream", size: file.size, file };
}

export async function draftFile(source) {
  if (!source.size || source.size > messageAttachmentLimit) throw Error("附件须有内容，且单条消息的附件总量不能超过 64 MiB。");
  // Android may revoke a temporary content URI as soon as the clipboard
  // changes. Snapshot the bytes while the picker or paste grant is current.
  const bytes = await source.arrayBuffer();
  if (bytes.byteLength !== source.size) throw Error("读取的附件不完整，请重新选择。");
  const file = new File([bytes],source.name,{type:source.type,lastModified:source.lastModified});
  return fileAttachment(file);
}

// A retry after a lost message receipt must use the same private attachment
// IDs. The host also recognizes repeated chunks by transfer ID and offset.
const admittedFiles = new WeakMap();
const attachmentMetadataPolicy = "transfermeta-v1";
const updateAttachmentHost = "电脑端 Cage 尚未支持聊天附件元数据清理，请更新后再发送。";
async function stageMessageFile(sessionID, attachment, signal, progress) {
  // A reopened mobile view may only have the previous turn's metadata.
  // Reuse that session's private admission; the host still checks ownership,
  // completeness and expiry and rejects unavailable bytes.
  if (admittedFiles.get(attachment) === sessionID || (!attachment.file && attachment.recoveredFrom === sessionID)) return attachment.id;
  const { file, id, name, size, mime_type } = attachment;
  if (!file) throw Object.assign(Error("请重新选择此附件。"), { status: 400 });
  const step = 48 * 1024;
  let offset = 0;
  do {
    const bytes = new Uint8Array(await file.slice(offset, offset + step).arrayBuffer());
    let binary = "";
    for (let i = 0; i < bytes.length; i += 8192) binary += String.fromCharCode(...bytes.subarray(i, i + 8192));
    const body = { transfer: id, name, mime_type, size, offset, data: btoa(binary) };
    const result = await sendFileChunk(() => request(sessionPath(sessionID) + "/attachments", { body, signal }), signal);
    if (result.metadata_policy !== attachmentMetadataPolicy) {
      throw Object.assign(Error(updateAttachmentHost), { status: 422 });
    }
    if (!Number.isSafeInteger(result.received) || result.received < offset + bytes.length || result.received > size ||
        (result.received === size && result.attachment_id !== id)) {
      throw Object.assign(Error("电脑未确认收到完整附件，请重试。"), { status: 422 });
    }
    offset = result.received;
    progress?.(name, size ? offset / size : 1);
  } while (offset < size);
  admittedFiles.set(attachment, sessionID);
  return id;
}

export async function submitMobileMessage(sessionID, message, signal = new AbortController().signal, progress) {
  const { attachments, ...body } = message;
  if (attachments?.length) {
    // Strict request decoding on older hosts also protects cached or restored
    // attachments that do not need to upload another chunk.
    body.metadata_policy = attachmentMetadataPolicy;
    body.attachments = [];
    try {
      for (const attachment of attachments) {
        body.attachments.push(await stageMessageFile(sessionID, attachment, signal, progress));
      }
    } catch (error) {
      // No chat request was made. A network failure here can safely return
      // the original local Files to the draft for another try.
      error.attachmentUpload = true;
      throw error;
    }
  }
  try {
    return await request(sessionPath(sessionID) + "/messages", { body, signal });
  } catch (error) {
    // Reconnecting can invalidate the previous private upload. Keep the
    // original Files, so a later retry can publish their bytes again.
    if (error.status >= 400 && error.status < 500) {
      for (const attachment of attachments || []) admittedFiles.delete(attachment);
    }
    if (attachments?.length && error.status === 400 && error.message.includes("metadata_policy")) {
      throw Object.assign(Error(updateAttachmentHost), { status: 422 });
    }
    throw error;
  }
}
export function fileRequest(id, body, signal) {
  return request(
    id === "workspace" ? "/file-browser" : sessionPath(id) + "/files",
    { body, signal },
  );
}
export function streamURL(id, selection, version, inline = false) {
  const q = new URLSearchParams({ session: id, ...selection, version });
  if (inline) q.set("inline", "1");
  return location.origin + "/link-file?" + q;
}
const chatFileTypes = new Map(Object.entries({
  png: "image/png", jpg: "image/jpeg", jpeg: "image/jpeg", gif: "image/gif", webp: "image/webp",
  pdf: "application/pdf", docx: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
  xlsx: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
  pptx: "application/vnd.openxmlformats-officedocument.presentationml.presentation",
  csv: "text/csv", json: "application/json", md: "text/markdown", markdown: "text/markdown",
}));
// The download response is deliberately octet-stream for most document types.
// Send the selected document format; the host verifies the bytes and applies its transfer policy.
export async function selectedFileAttachment(sessionID, selection, info, signal) {
  const kind = fileKind(info.name);
  let type = chatFileTypes.get(extOf(info.name)) || (kind === "text" ? "text/plain" : "");
  const unsupported = "当前会话暂不支持这种附件格式。可添加图片、PDF、Office 文档或文本文件。";
  if (kind === "video") throw Error(unsupported);
  if (!info.version || !Number.isSafeInteger(info.size) || info.size < 1 || info.size > messageAttachmentLimit)
    throw Error("附件须有内容，且单条消息的附件总量不能超过 64 MiB。");
  // Every host chunk is bound to the selected version by the paired loopback reader.
  const response = await fetch(streamURL(sessionID, selection, info.version), {
    credentials: "same-origin", cache: "no-store", redirect: "error", signal,
  });
  if (response.status === 403) throw Error("电脑没有允许读取此文件。");
  if (response.status === 404 || response.status === 409) throw Error("文件已移走或改变，请重新选择。");
  if (response.status !== 200) throw Error("无法读取所选文件，请检查连接后重试。");
  if (response.headers.get("ETag") !== '"' + info.version + '"' || Number(response.headers.get("Content-Length")) !== info.size) {
    await response.body?.cancel();
    throw Error("文件已改变，请重新选择。");
  }
  const content = await response.arrayBuffer();
  if (content.byteLength !== info.size) throw Error("读取的文件不完整，请重试。");
  if (!type) {
    // Mac files such as README, Makefile or a custom config may have no MIME
    // or known extension. Accept decodable text; the host revalidates on send.
    try {
      const { text } = decodeText(new Uint8Array(content));
      if (/[\u0000-\u0008\u000b\u000e-\u001a\u001c-\u001f]/.test(text)) throw Error(unsupported);
    } catch { throw Error(unsupported); }
    type = "text/plain";
  }
  return fileAttachment(new File([content], info.name, { type }));
}
export function extOf(path) {
  const leaf = path.split(/[\\/]/).pop() || "";
  return leaf.includes(".") ? leaf.split(".").at(-1).toLowerCase() : "";
}
export function fileKind(path) {
  const ext = extOf(path);
  if (["png", "jpg", "jpeg", "webp", "gif"].includes(ext)) return "image";
  if (
    [
      "mp4",
      "m4v",
      "mov",
      "webm",
      "mkv",
      "ogv",
      "ogg",
      "avi",
      "wmv",
      "flv",
      "mpeg",
      "mpg",
    ].includes(ext)
  )
    return "video";
  if (ext === "pdf") return "pdf";
  if (["docx", "xlsx", "pptx"].includes(ext)) return "office";
  if (
    [
      "md",
      "markdown",
      "txt",
      "cfg",
      "ini",
      "json",
      "jsonl",
      "csv",
      "log",
      "toml",
      "yaml",
      "yml",
      "js",
      "jsx",
      "ts",
      "tsx",
      "sh",
      "py",
      "go",
      "css",
      "xml",
      "html",
      "c",
      "cpp",
      "h",
      "rs",
      "java",
      "swift",
      "kt",
      "properties",
      "conf",
    ].includes(ext)
  )
    return "text";
  return "file";
}
async function sendFileChunk(send, signal) {
  for (let attempt = 0; ; attempt++) {
    try {
      if (attempt > 0) {
        await waitForSessionRetry(sessionRetryDelay(attempt), signal);
        // A read restores a paired link after the native picker backgrounds
        // the app. Mutations can then resend the same transfer ID and offset.
        await request("/projects", { signal });
      }
      return await send();
    } catch (e) {
      if (signal.aborted || !retryableSessionError(e) || attempt >= sessionRetryLimit) throw e;
    }
  }
}

export async function uploadProjectFile(id, file, params, progress, signal = new AbortController().signal) {
  const transfer = crypto.randomUUID();
  const name = file.name;
  const size = file.size;
  const step = 48 * 1024;
  let offset = 0,
    result;
  try {
    do {
      if (signal?.aborted) throw new DOMException("已取消", "AbortError");
      const bytes = new Uint8Array(
        await file.slice(offset, offset + step).arrayBuffer(),
      );
      let binary = "";
      for (let i = 0; i < bytes.length; i += 8192)
        binary += String.fromCharCode(...bytes.subarray(i, i + 8192));
      const body = { ...params, transfer, size, offset, data: btoa(binary) };
      if (params.action === "upload") body.name = name;
      result = await sendFileChunk(() => fileRequest(id, body, signal), signal);
      if (
        !Number.isSafeInteger(result.received) ||
        result.received < offset + bytes.length ||
        result.received > size
      )
        throw Error("电脑没有确认附件字节。");
      offset = result.received;
      progress?.(size ? offset / size : 1);
    } while (offset < size);
    if (!result.path || !result.sha256) throw Error("电脑没有确认完整文件。");
    return result;
  } catch (e) {
    if (signal?.aborted)
      void fileRequest(id, { action: "cancel", transfer }).catch(() => {});
    throw e;
  }
}
export function decodeText(bytes) {
  let encoding = "utf-8",
    skip = 0;
  if (bytes[0] === 255 && bytes[1] === 254) {
    encoding = "utf-16le";
    skip = 2;
  } else if (bytes[0] === 254 && bytes[1] === 255) {
    encoding = "utf-16be";
    skip = 2;
  } else if (bytes[0] === 239 && bytes[1] === 187 && bytes[2] === 191) skip = 3;
  const text = new TextDecoder(encoding, { fatal: true }).decode(
    bytes.subarray(skip),
  );
  if (text.includes("\0")) throw Error("此文件不是支持的文本编码。");
  const crlf = text.includes("\r\n"),
    noCRLF = text.replaceAll("\r\n", "");
  const mixed =
    (crlf && /[\r\n]/.test(noCRLF)) ||
    (noCRLF.includes("\r") && noCRLF.includes("\n"));
  return {
    text: text.replace(/\r\n|\r/g, "\n"),
    encoding,
    bom: bytes.slice(0, skip),
    newline: crlf ? "\r\n" : text.includes("\r") ? "\r" : "\n",
    mixed,
  };
}
export function encodeText(draft, format) {
  const s = draft.replaceAll("\n", format.newline);
  let out;
  if (format.encoding === "utf-8") out = new TextEncoder().encode(s);
  else {
    out = new Uint8Array(s.length * 2);
    const data = new DataView(out.buffer);
    for (let i = 0; i < s.length; i++)
      data.setUint16(i * 2, s.charCodeAt(i), format.encoding === "utf-16le");
  }
  return new Blob([format.bom, out]);
}
