import React, { useState } from "react";
import { ArrowUp, ChevronRight, Folder, FolderPlus } from "lucide-react";
import { DeviceDialog } from "../device-dialog";
import { parentLocation } from "./folder-navigation.mjs";

export function ProjectFolderPicker({ request, onProject }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button
        type="button"
        className="tool-link"
        aria-haspopup="dialog"
        onClick={() => setOpen(true)}
      >
        <FolderPlus size={18} />
        新建或添加项目
      </button>
      {open && (
        <ProjectFolderDialog
          request={request}
          onProject={onProject}
          close={() => setOpen(false)}
        />
      )}
    </>
  );
}
function ProjectFolderDialog({ request, onProject, close }) {
  const [roots, setRoots] = useState([]),
    [place, setPlace] = useState(null),
    [dir, setDir] = useState(".");
  const [directories, setDirectories] = useState([]),
    [creating, setCreating] = useState(false),
    [name, setName] = useState("");
  const [busy, setBusy] = useState(true),
    [error, setError] = useState("");
  const send = (body) => request("/project-folders", { body });
  React.useEffect(() => {
    const c = new AbortController();
    async function load() {
      const response = await request("/project-folders", {
        body: { action: "roots" },
        signal: c.signal,
      });
      if (c.signal.aborted) return;
      setRoots(response.roots);
      if (!response.roots.length) return;
      const root = response.roots[0];
      const list = await request("/project-folders", {
        body: { action: "list", root: root.id, directory: "." },
        signal: c.signal,
      });
      if (!c.signal.aborted) {
        setDirectories(list.directories);
        setPlace(root);
      }
    }
    load()
      .catch((e) => {
        if (!c.signal.aborted) setError(e.message);
      })
      .finally(() => {
        if (!c.signal.aborted) setBusy(false);
      });
    return () => c.abort();
  }, [request]);
  async function run(fn) {
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      await fn();
    } catch (e) {
      setError(e.message);
    } finally {
      setBusy(false);
    }
  }
  async function browse(root, path = ".") {
    const list = await send({ action: "list", root: root.id, directory: path });
    setDirectories(list.directories);
    setPlace(root);
    setDir(path);
    setCreating(false);
    setName("");
  }
  const parent = parentLocation(place, dir);
  const share = () =>
    run(async () => {
      const result = await send({
        action: creating ? "create" : "share",
        root: place.id,
        directory: dir,
        name: creating ? name.trim() : "",
      });
      close();
      onProject(result.workspace);
    });
  const footer = (
    <>
      <button className="action secondary" onClick={close}>
        取消
      </button>
      <button
        className="action primary"
        disabled={busy || !place || (creating && !name.trim())}
        onClick={share}
      >
        {creating ? "新建文件夹并共享" : "共享当前目录并打开项目"}
      </button>
    </>
  );
  return (
    <DeviceDialog
      title="选择电脑文件夹"
      icon={Folder}
      onClose={close}
      footer={footer}
    >
      <div className="folder-browse">
        {!!roots.length && (
          <div className="folder-location">
            <button
              className="icon-button"
              type="button"
              aria-label="上一级"
              title="上一级"
              disabled={busy || !parent}
              onClick={() =>
                run(() =>
                  browse(
                    roots.find((r) => r.id === parent.root),
                    parent.path,
                  ),
                )
              }
            >
              <ArrowUp size={17} />
            </button>
            <select
              aria-label="电脑上的位置"
              disabled={busy}
              value={place?.id || ""}
              onChange={(e) =>
                run(() => browse(roots.find((r) => r.id === e.target.value)))
              }
            >
              {!place && <option value="">选择位置</option>}
              {roots.map((r) => (
                <option key={r.id} value={r.id}>
                  {r.name}
                </option>
              ))}
            </select>
            {place?.writable && (
              <button
                className="icon-button"
                type="button"
                aria-label="新建文件夹"
                title="新建文件夹"
                aria-expanded={creating}
                disabled={busy}
                onClick={() => setCreating(!creating)}
              >
                <FolderPlus size={18} />
              </button>
            )}
          </div>
        )}
        {place && dir !== "." && (
          <p className="folder-path">
            {place.name} / {dir}
          </p>
        )}
        {creating && (
          <label className="folder-name">
            新文件夹名称
            <input
              autoFocus
              value={name}
              placeholder="新文件夹名称"
              onChange={(e) => setName(e.target.value)}
              onKeyDown={(e) => {
                if (
                  e.key === "Enter" &&
                  !e.nativeEvent.isComposing &&
                  name.trim()
                )
                  share();
              }}
            />
          </label>
        )}
        <div className="folder-entries" aria-busy={busy}>
          {directories.map((n) => (
            <button
              type="button"
              key={n}
              disabled={busy}
              onClick={() =>
                run(() => browse(place, dir === "." ? n : dir + "/" + n))
              }
            >
              <Folder size={17} />
              <span>{n}</span>
              <ChevronRight size={15} />
            </button>
          ))}
        </div>
        {!directories.length && !error && (
          <p className="feature-note" role="status">
            {busy
              ? "正在读取目录…"
              : place
                ? "此目录没有子文件夹。"
                : "没有可用的电脑位置。"}
          </p>
        )}
        {error && (
          <p className="feature-error" role="alert">
            {error}
          </p>
        )}
      </div>
    </DeviceDialog>
  );
}
