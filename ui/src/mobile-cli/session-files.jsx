import { parentLocation } from "./folder-navigation.mjs";
import {CompatibleVideo} from "./compatible-video";
import React, { useCallback, useState, useEffect, useRef, useId } from "react";
import { createPortal } from "react-dom";
import {
  Paperclip,
  FileText, FileImage, FileSpreadsheet, FileVideo, ChevronRight, ChevronDown, Pencil,
  FolderOpen,
  X,
  Download,
  Share2,
  Maximize,
  File,
  ArrowLeft,
  Copy,
  Move,
  Trash,
} from "lucide-react";
import { deviceCommand } from "./device-navigation.mjs";
import { previewAndroidPDF } from "./local-pdf.mjs";
import {
  fileRequest,
  streamURL,
  selectedFileAttachment,
  extOf,
  fileKind,
  decodeText,
  encodeText,
  uploadProjectFile,
} from "./session-files.mjs";
import { MessageBody, TranscriptContext } from "./transcript";
import "./session-files.css";

function DocumentIcon({name, directory = false, size = 18}) {
  const kind = fileKind(name || "");
  const Glyph = directory ? FolderOpen : kind === "image" ? FileImage : kind === "video" ? FileVideo
    : /\.(?:csv|xlsx?)$/i.test(name) ? FileSpreadsheet
    : ["office","pdf","text"].includes(kind) ? FileText : File;
  return <Glyph size={size} aria-hidden="true"/>;
}
function readableSize(bytes) {
  if (!Number.isFinite(bytes) || bytes < 0) return "";
  if (bytes < 1024) return bytes + " B";
  for (const [limit, unit] of [[1024**3, "GiB"], [1024**2, "MiB"], [1024,"KiB"]]) {
    if (bytes >= limit) return Number((bytes/limit).toFixed(bytes < 10*limit ? 1 : 0)) + " " + unit;
  }
}
function Panel({ title, onClose, children }) {
  const titleId = useId(),
    dlg = useRef(null);
  useEffect(() => {
    const el = dlg.current;
    el.showModal();
    return () => el.close();
  }, []);
  return createPortal(
    <dialog
      ref={dlg}
      className="phone-files-dialog"
      aria-labelledby={titleId}
      onCancel={(e) => {
        e.preventDefault();
        onClose();
      }}
    >
      <header>
        <span className="phone-file-title"><DocumentIcon name={title} directory={!extOf(title)}/><strong id={titleId}>{title}</strong></span>
        <button type="button" onClick={onClose} aria-label="关闭">
          <X />
        </button>
      </header>
      {children}
    </dialog>,
    document.body,
  );
}
function useFileStat(id, selection) {
  const [state, set] = useState(null);
  const ref = selection.reference || "",
    root = selection.root || "",
    path = selection.path || "";
  useEffect(() => {
    const c = new AbortController();
    set(null);
    fileRequest(
      id,
      { action: "stat", ...(ref ? { reference: ref } : { root, path }) },
      c.signal,
    ).then(
      (x) => {
        if (!c.signal.aborted) set(x);
      },
      (e) => {
        if (!c.signal.aborted) set({ error: e.message });
      },
    );
    return () => c.abort();
  }, [id, ref, root, path]);
  return state;
}
function AddToChatButton({ onClick, busy, adding }) {
  return <button type="button" className="file-primary" disabled={busy} onClick={onClick}>
    <Paperclip size={16}/>{adding ? "正在添加…" : "添加到当前会话"}
  </button>;
}
function FileActions({ url, name }) {
  function exportFile(action) {
    if (deviceCommand(action, { url, name })) return;
    const a = document.createElement("a");
    a.href = url;
    a.download = name;
    a.click();
  }
  return <>
      <button type="button" onClick={() => exportFile("saveFile")}>
        <Download size={16} />
        下载原文件
      </button>
      <button type="button" onClick={() => exportFile("shareFile")}>
        <Share2 size={16} />
        分享
      </button>
    </>;
}
function TextFile({ id, selection, info, url, onSaved }) {
  const [fmt, setFmt] = useState(null),
    [draft, setDraft] = useState(""),
    [editing, setEditing] = useState(false),
    [error, setError] = useState(""),
    [saving, setSaving] = useState(false);
  useEffect(() => {
    const c = new AbortController();
    setError("");
    setFmt(null);
    (async () => {
      // Avoid decoding a file larger than the mobile editor can render into a
      // single textarea. Reads/downloads outside this editor remain streaming.
      if (info.size > 8 * 1024 * 1024)
        throw Error("文件较大，请使用下载原文件。");
      const res = await fetch(url, { signal: c.signal });
      if (!res.ok) throw Error("文件已改变或不可读取。");
      const f = decodeText(new Uint8Array(await res.arrayBuffer()));
      if (!c.signal.aborted) {
        setFmt(f);
        setDraft(f.text);
      }
    })().catch((e) => {
      if (!c.signal.aborted) setError(e.message);
    });
    return () => c.abort();
  }, [url, info.size]);
  const md = ["md", "markdown"].includes(extOf(info.name));
  async function save() {
    if (!fmt || !info.edit || saving) return;
    setSaving(true);
    setError("");
    try {
      const out = await uploadProjectFile(id, encodeText(draft, fmt), {
        action: "save",
        ...info.edit,
        version: info.version,
      });
      setEditing(false);
      onSaved({ ...info, version: out.version, size: out.received });
    } catch (e) {
      setError(e.message);
    } finally {
      setSaving(false);
    }
  }
  return (
    <>
      {fmt && !editing && info.edit && (
        <button
          className="phone-file-btn"
          type="button"
          onClick={() => setEditing(true)}
          disabled={fmt.mixed}
        >
          <Pencil size={15}/>编辑原文件
        </button>
      )}
      {fmt?.mixed && <small>文件使用混合换行，保留原格式只能只读查看。</small>}
      {!info.edit && fmt && (
        <small>此文件只读。</small>
      )}
      {editing && (
        <div className="phone-file-actions">
          <button type="button" disabled={saving} onClick={save}>
            {saving ? "正在保存…" : "保存"}
          </button>
          <button
            type="button"
            disabled={saving}
            onClick={() => {
              setDraft(fmt.text);
              setEditing(false);
            }}
          >
            取消编辑
          </button>
        </div>
      )}
      {error && <p role="alert">{error}</p>}
      {fmt &&
        (editing ? (
          <textarea
            className="phone-file-editor"
            aria-label="编辑文件内容"
            value={draft}
            spellCheck={false}
            onChange={(e) => setDraft(e.target.value)}
          />
        ) : md ? (
          <TranscriptContext.Provider
            value={{ sessionID: id, openWeb: () => {} }}
          >
            <MessageBody text={fmt.text} />
          </TranscriptContext.Provider>
        ) : (
          <pre className="phone-text-view">{fmt.text}</pre>
        ))}
    </>
  );
}
function OfficeFile({ id, selection, version }) {
  const [part, setPart] = useState(0),
    [doc, setDoc] = useState(null),
    [error, setError] = useState("");
  const key = JSON.stringify(selection);
  useEffect(() => {
    const c = new AbortController();
    setError("");
    fileRequest(
      id,
      { action: "office", ...JSON.parse(key), version, part },
      c.signal,
    ).then(
      (d) => {
        if (!c.signal.aborted) setDoc(d);
      },
      (e) => {
        if (!c.signal.aborted) setError(e.message);
      },
    );
    return () => c.abort();
  }, [id, key, version, part]);
  return (
    <>
      {error && <p role="alert">{error}</p>}
      {doc && (
        <>
          {doc.parts.length > 1 && (
            <select
              aria-label="工作表或幻灯片" className="phone-office-select"
              value={part}
              onChange={(e) => setPart(Number(e.target.value))}
            >
              {doc.parts.map((x, i) => (
                <option value={i} key={i}>
                  {x}
                </option>
              ))}
            </select>
          )}
          <div className="phone-office">
            {doc.table ? (
              <table>
                <tbody>
                  {doc.rows.map((row, i) => (
                    <tr key={i}>
                      {row.map((value, j) => (
                        <td key={j}>{value}</td>
                      ))}
                    </tr>
                  ))}
                </tbody>
              </table>
            ) : (
              doc.rows.map((row, i) => <p key={i}>{row.join(" ")}</p>)
            )}
          </div>
          {doc.truncated && (
            <small>部分内容以预览方式显示，下载可取得完整文件。</small>
          )}
        </>
      )}
    </>
  );
}
function FileDialog({ id, selection, initial, onClose, onChange, onAttach, attaching, attachError }) {
  const [info, setInfo] = useState(initial);
  const [zoom, setZoom] = useState(false),
    [error, setError] = useState("");
  const url = streamURL(id, selection, info.version),
    inline = streamURL(id, selection, info.version, true),
    kind = fileKind(info.name);
  return (
    <Panel title={info.name} onClose={onClose}>
      <div className="phone-file-actions file-export-actions">
        {onAttach && <AddToChatButton onClick={() => onAttach(selection, info)} busy={attaching} adding={attaching}/>}
        <FileActions url={url} name={info.name}/>
      </div>
      {attachError && <p className="phone-file-state" role="alert">{attachError}</p>}
      <div className="phone-file-content">
        {kind === "image" && (
          <>
            <button
              className="phone-file-btn"
              type="button"
              onClick={() => setZoom(!zoom)}
            >
              {zoom ? "适应窗口" : "放大图片"}
            </button>
            <img
              className={zoom ? "phone-photo-large" : "phone-photo-fit"}
              src={inline}
              alt={info.name}
              onError={() => setError("图片无法预览")}
            />
          </>
        )}
        {kind === "video" && (
          <CompatibleVideo id={id} selection={selection} version={info.version}/>
        )}
        {kind === "pdf" && (
          <button
            type="button"
            className="phone-file-btn"
            onClick={() => {
              if (!deviceCommand("previewPDF", { url, name: info.name }))
                window.open(url, "_blank", "noopener");
            }}
          >
            阅读 PDF
          </button>
        )}
        {kind === "office" && (
          <OfficeFile id={id} selection={selection} version={info.version} />
        )}
        {kind === "text" && (
          <TextFile
            id={id}
            selection={selection}
            info={info}
            url={url}
            onSaved={(next) => {
              setInfo(next);
              onChange?.();
            }}
          />
        )}
        {error && <p role="alert">{error}</p>}
      </div>
    </Panel>
  );
}
export function ProjectFileReference({ sessionID, reference, label }) {
  const name = label || reference.split(/[\\/]/).pop(),
    kind = fileKind(reference),
    node = useRef(null);
  const [visible, setVisible] = useState(false),
    [open, setOpen] = useState(false);
  useEffect(() => {
    if (kind !== "image" && kind !== "video") return;
    const el = node.current;
    const observer = new IntersectionObserver((entries) => {
      if (entries.some((x) => x.isIntersecting)) setVisible(true);
    });
    observer.observe(el);
    return () => observer.disconnect();
  }, [kind, reference]);
  return (
    <span className="project-media" ref={node}>
      {visible || open ? (
        <ReferenceContent
          sessionID={sessionID}
          reference={reference}
          label={name}
          open={open}
          setOpen={setOpen}
        />
      ) : (
        <button
          type="button"
          className="media-trigger"
          onClick={() => setOpen(true)}
        >
          <File size={16} />
          {name} · 打开
        </button>
      )}
    </span>
  );
}
function ReferenceContent({ sessionID, reference, label, open, setOpen }) {
  const selection = { reference };
  const info = useFileStat(sessionID, selection);
  if (!info) return <small>{label} · 加载中…</small>;
  if (info.error)
    return (
      <small role="alert">
        {label} · {info.error}
      </small>
    );
  const kind = fileKind(info.name),
    inline = streamURL(sessionID, selection, info.version, true);
  function show() {
    if (
      kind === "pdf" &&
      deviceCommand("previewPDF", {
        url: streamURL(sessionID, selection, info.version),
        name: info.name,
      })
    ) {
      setOpen(false);
      return;
    }
    setOpen(true);
  }
  return (
    <>
      <button type="button" className="media-trigger" onClick={show}>
        <Maximize size={15} />
        {label}
      </button>
      {kind === "image" && (
        <button type="button" className="phone-image-thumb" onClick={show}>
          <img loading="lazy" src={inline} alt={label} />
        </button>
      )}
      {kind === "video" && (
        <CompatibleVideo id={sessionID} selection={selection} version={info.version}/>
      )}
      {open && (
        <FileDialog
          id={sessionID}
          selection={selection}
          initial={info}
          onClose={() => setOpen(false)}
        />
      )}
    </>
  );
}
function Directory({ sessionID, onClose, onAttach }) {
  const adding = useRef(null);
  useEffect(() => () => adding.current?.abort(), [sessionID]);
  const [roots, setRoots] = useState(null),
    [root, setRoot] = useState(""),
    [dir, setDir] = useState("."),
    [entries, setEntries] = useState(null),
    [token, setToken] = useState(0),
    [selected, setSelected] = useState(null),
    [clipboard, setClip] = useState(null),
    [view, setView] = useState(null),
    [confirm, setConfirm] = useState(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const current = roots?.find((x) => x.id === root);
  useEffect(() => {
    const c = new AbortController();
    fileRequest(sessionID, { action: "roots" }, c.signal).then(
      (r) => {
        if (!c.signal.aborted) {
          setRoots(r.roots);
          if (r.roots.length) setRoot(r.roots[0].id);
        }
      },
      (e) => {
        if (!c.signal.aborted) setError(e.message);
      },
    );
    return () => c.abort();
  }, [sessionID]);
  useEffect(() => {
    if (!root) return;
    const c = new AbortController();
    setSelected(null);
    setEntries(null);
    fileRequest(sessionID, { action: "list", root, path: dir }, c.signal).then(
      (r) => {
        if (!c.signal.aborted) setEntries(r.entries);
      },
      (e) => {
        if (!c.signal.aborted) setError(e.message);
      },
    );
    return () => c.abort();
  }, [sessionID, root, dir, token]);
  const join = (leaf) => (dir === "." ? leaf : dir + "/" + leaf);
  const where = (x) => ({ root, path: join(x.name), version: x.version });
  async function attach(selection, info) {
    if (!onAttach || adding.current || busy) return;
    const controller = new AbortController();
    adding.current = controller;
    setError("");
    setBusy(true);
    try {
      const problem = await onAttach([info],
        file => selectedFileAttachment(sessionID, selection, file, controller.signal), controller.signal);
      if (controller.signal.aborted) return;
      if (problem) setError(problem);
      else onClose();
    } catch (e) {
      if (!controller.signal.aborted) setError(e.message);
    } finally {
      adding.current = null;
      if (!controller.signal.aborted) setBusy(false);
    }
  }
  function closePreview() {
    if (adding.current) { adding.current.abort(); setBusy(false); }
    setView(null);
  }
  async function operate(action) {
    setBusy(true);
    setError("");
    try {
      if (action === "open") {
        const selection = { root, path: join(selected.name) },
          info = await fileRequest(sessionID, {
            action: "stat",
            ...selection,
            version: selected.version,
          });
        if (
          !onAttach && fileKind(info.name) === "pdf" &&
          deviceCommand("previewPDF", {
            url: streamURL(sessionID, selection, info.version),
            name: info.name,
          })
        )
          return;
        setView({ info, selection });
        return;
      }
      if (action === "paste") {
        await fileRequest(sessionID, {
          ...clipboard.from,
          action: clipboard.op,
          to_root: root,
          to_dir: dir,
        });
        setClip(null);
      } else if (action === "delete") {
        await fileRequest(sessionID, { ...where(selected), action: "delete" });
      }
      setToken((n) => n + 1);
      setConfirm(null);
    } catch (e) {
      setError(e.message);
    } finally {
      setBusy(false);
    }
  }
  return (
    <Panel title={sessionID === "workspace" ? "电脑文件" : "项目文件"} onClose={onClose}>
      <div className="phone-file-content">
        {roots && !roots.length && (
          <p>没有可用的电脑位置。</p>
        )}
        {!!roots?.length && (
          <div className="phone-file-directory-head">
            <div className="phone-file-location">
              <FolderOpen size={17} aria-hidden="true"/>
              <select
              aria-label="电脑上的位置"
              disabled={busy}
              value={root}
              onChange={(e) => {
                setRoot(e.target.value);
                setDir(".");
                setError("");
                setConfirm(null);
              }}
            >
              {roots.map((x) => (
                <option key={x.id} value={x.id}>
                  {x.name}
                </option>
              ))}
            </select>
              <ChevronDown size={15} aria-hidden="true"/>
            </div>
            <div className="phone-file-path">
              <button
                type="button"
                disabled={busy || (dir === "." && !current?.parent)}
                onClick={() => {
                  const parent = parentLocation(current, dir);
                  if (parent) {
                    setError("");
                    setConfirm(null);
                    setRoot(parent.root);
                    setDir(parent.path);
                  }
                }}
                aria-label="上一级"
              >
                <ArrowLeft size={18} />
              </button>{" "}
              <span>{dir === "." ? current?.name : dir}</span>
            </div>
          </div>
        )}
        {clipboard && (
          <div className="phone-file-actions">
            <button
              type="button"
              disabled={!current?.writable || busy}
              onClick={() => setConfirm("paste")}
            >
              将「{clipboard.name}」
              {clipboard.op === "move" ? "移到" : "复制到"}此处
            </button>
            <button type="button" onClick={() => setClip(null)}>
              取消
            </button>
          </div>
        )}
        {selected && (
          <div className="phone-file-actions phone-selection-actions">
            {onAttach && <AddToChatButton onClick={() => attach({root, path: join(selected.name)}, selected)}
              busy={busy} adding={!!adding.current}/>}
            <button
              type="button"
              className={onAttach ? undefined : "file-primary"}
              disabled={busy}
              onClick={() => operate("open")}
            >
              打开
            </button>
            <button
              type="button"
              onClick={() =>
                setClip({
                  op: "copy",
                  from: where(selected),
                  name: selected.name,
                })
              }
            >
              <Copy size={14} />
              复制
            </button>
            <button
              type="button"
              disabled={!current?.writable}
              onClick={() =>
                setClip({
                  op: "move",
                  from: where(selected),
                  name: selected.name,
                })
              }
            >
              <Move size={14} />
              移出
            </button>
            <button
              type="button"
              disabled={!current?.writable}
              className="file-destructive"
              onClick={() => setConfirm("delete")}
            >
              <Trash size={14} />
              删除
            </button>
            <FileActions
              url={streamURL(
                sessionID,
                { root, path: join(selected.name) },
                selected.version,
              )}
              name={selected.name}
            />
          </div>
        )}
        {confirm && (
          <div className="phone-file-confirm">
            <p>
              {confirm === "delete"
                ? "删除电脑原文件 " +
                  current?.name +
                  "/" +
                  join(selected?.name || "") +
                  "？"
                : (clipboard?.op === "move" ? "移动 " : "复制 ") +
                  (roots?.find((x) => x.id === clipboard?.from.root)?.name ||
                    "") +
                  "/" +
                  clipboard?.from.path +
                  " → " +
                  current?.name +
                  "/" +
                  join(clipboard?.name || "") +
                  "？"}
            </p>
            <button
              type="button"
              disabled={busy}
              onClick={() => operate(confirm)}
            >
              确认
            </button>
            <button type="button" onClick={() => setConfirm(null)}>
              取消
            </button>
          </div>
        )}
        {error && <p role="alert">{error}</p>}
        {!error && (!roots || (root && !entries)) && <p className="phone-file-state" role="status">正在读取文件…</p>}
        {!error && entries?.length === 0 && <p className="phone-file-state" role="status">文件夹为空</p>}
        <div className="phone-file-list">
          {entries?.map((e) => (
            <button
              type="button"
              key={e.name}
              disabled={busy || !!confirm}
              aria-pressed={selected?.name === e.name}
              onClick={() => {
                if (e.dir) setDir(join(e.name));
                else setSelected(e);
                setError("");
              }}
            >
              <i className="phone-file-symbol"><DocumentIcon name={e.name} directory={e.dir}/></i>
              <span>{e.name}</span>
              {e.dir ? <ChevronRight size={16} aria-hidden="true"/> : <small>{readableSize(e.size)}</small>}
            </button>
          ))}
        </div>
      </div>
      {view && (
        <FileDialog
          id={sessionID}
          selection={view.selection}
          initial={view.info}
          onClose={closePreview}
          onChange={() => setToken((n) => n + 1)}
          onAttach={onAttach && attach}
          attaching={busy}
          attachError={error}
        />
      )}
    </Panel>
  );
}
function LocalAttachmentPreview({ attachment, onClose }) {
  const { file, name, mime_type: mime } = attachment;
  const kind = fileKind(name);
  const nativePDF = Boolean((kind === "pdf" || mime === "application/pdf") && window.__cageDevices?.localPDFPreview && window.CageDevices?.addEventListener);
  const [url, setURL] = useState("");
  const [error, setError] = useState("");
  useEffect(() => {
    if (nativePDF) {
      const controller = new AbortController();
      previewAndroidPDF(file,controller.signal).then(() => {
        if (!controller.signal.aborted) onClose();
      }, e => {
        if (!controller.signal.aborted) setError(e.message);
      });
      return () => controller.abort();
    }
    const current = URL.createObjectURL(file);
    setURL(current);
    return () => URL.revokeObjectURL(current);
  }, [file, nativePDF, onClose]);
  return <Panel title={name} onClose={onClose}>
    {nativePDF && <p className="phone-file-content" role="status">{error || "正在打开 PDF…"}</p>}
    {url && <div className="phone-file-content">
      {kind === "image" || mime.startsWith("image/") ? <img className="phone-photo-fit" src={url} alt={name}/>
        : kind === "video" || mime.startsWith("video/") ? <video controls playsInline src={url}/>
        : kind === "pdf" || mime === "application/pdf" ? <object className="local-pdf-preview" data={url} type="application/pdf">
          <a href={url} download={name}>保存 PDF</a>
        </object>
        : <a href={url} download={name}>保存原文件</a>}
    </div>}
  </Panel>;
}

export function SessionAttachments({ attachments = [], onRemove }) {
  const [preview, setPreview] = useState(null);
  const close = useCallback(() => setPreview(null), []);
  if (!attachments?.length) return null;
  return (
    <div className="message-attachments">
      {attachments.map(attachment => <span className="attachment-chip" key={attachment.id}>
        {attachment.file
          ? <button type="button" aria-label={"预览 " + attachment.name} onClick={() => setPreview(attachment)}>
              <DocumentIcon size={16} name={attachment.name}/><span>{attachment.name}</span>
            </button>
          : <span className="attachment-name"><DocumentIcon size={16} name={attachment.name}/><span>{attachment.name}</span></span>}
        {onRemove && <button type="button" aria-label={"移除附件 " + attachment.name} onClick={() => onRemove(attachment.id)}><X size={14}/></button>}
      </span>)}
      {preview && <LocalAttachmentPreview attachment={preview} onClose={close}/>}
    </div>
  );
}

export function SessionFiles({ sessionID, onAttach, children }) {
  const pick = useRef(null);
  const [directory, setDirectory] = useState(false);
  const select = e => {
    onAttach(Array.from(e.target.files));
    e.target.value = "";
  };
  return <div className="phone-file-strip">
    <input ref={pick} type="file" multiple hidden onChange={select}/>
    <button type="button" onClick={() => pick.current?.click()}><Paperclip size={17}/>附件</button>
    {children}
    <button type="button" onClick={() => setDirectory(true)}><FolderOpen size={17}/>文件</button>
    {directory && <Directory sessionID={sessionID} onAttach={onAttach} onClose={() => setDirectory(false)}/>}
  </div>;
}

export function WorkspaceFilesButton({ className = "phone-file-btn" }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button type="button" className={className} onClick={() => setOpen(true)}>
        <FolderOpen size={18} />
        电脑文件
      </button>
      {open && (
        <Directory sessionID="workspace" onClose={() => setOpen(false)} />
      )}
    </>
  );
}
