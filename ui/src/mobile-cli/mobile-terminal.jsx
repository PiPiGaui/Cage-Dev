import React, {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useRef,
  useState,
} from "react";
import {
  Plus,
  Terminal as TerminalIcon,
  X,
  ChevronDown,
  Play,
  TextSelect,
} from "lucide-react";
import { Terminal } from "../../.generated/xterm.mjs";
import { FitAddon } from "@xterm/addon-fit";
import "@xterm/xterm/css/xterm.css";
import "./mobile-terminal.css";
import { request } from "./transport.mjs";
import { InlineSelect } from "./inline-select";

const ShellContext = createContext(null);
export const RunnableBody = createContext(false);
const unsafeSnippet =
  /[\u0000-\u0008\u000b-\u001f\u007f-\u009f\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]/u;
const setPreferred = (workspace, id) => {
  try {
    sessionStorage.setItem("cage-guest-pty:" + workspace, id);
  } catch {
    /* Device storage may be full. */
  }
};
const preferred = (workspace) => {
  try {
    return sessionStorage.getItem("cage-guest-pty:" + workspace);
  } catch {
    return "";
  }
};
function call(workspace, action, other = {}, signal) {
  return request("/shell", { body: { workspace, action, ...other }, signal });
}

// Keep command input separate from xterm device-status replies. Replaying
// old terminal output after reopening must never write back to the shell.
function ShellSession({ workspace, enabled, children }) {
  const [opened, show] = useState(false);
  const [entries, setEntries] = useState([]);
  const [selected, select] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [needsSync, setNeedsSync] = useState(false);
  const operation = useRef(false);
  const active = useRef(null);
  const alive = useRef(true);
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);
  const apply = (entry) => {
    if (!alive.current) return;
    active.current = entry;
    select(entry?.id || "");
    setPreferred(workspace, entry?.id || "");
  };
  const operate = async (task) => {
    if (!enabled || operation.current || !alive.current) return false;
    operation.current = true;
    setBusy(true);
    setError("");
    try {
      await task();
      return true;
    } catch (err) {
      if (alive.current) setError(err.message || "终端暂时无法连接");
      return false;
    } finally {
      operation.current = false;
      if (alive.current) setBusy(false);
    }
  };
  const list = async (id) => {
    const { shells } = await call(workspace, "list");
    if (!alive.current) return null;
    setEntries(shells);
    setNeedsSync(false);
    const entry = shells.find((x) => x.id === id) || shells.at(-1) || null;
    apply(entry);
    return entry;
  };
  const create = async () => {
    const id = crypto.randomUUID();
    const entry = await call(workspace, "create", { id });
    if (!alive.current) return null;
    apply(entry);
    setEntries((old) => [...old.filter((x) => x.id !== entry.id), entry]);
    return entry;
  };
  const submit = async (entry, data) => {
    if (!alive.current || !entry || entry.ended || !data) return false;
    if (new TextEncoder().encode(data).byteLength > 16 * 1024)
      throw new Error("本次终端输入超过 16 KiB，请分段输入。");
    const body = { id: entry.id, seq: entry.seq + 1, data };
    try {
      const next = await call(workspace, "input", body);
      if (!alive.current) return false;
      apply(next);
      setEntries((old) => old.map((x) => (x.id === next.id ? next : x)));
      return true;
    } catch (err) {
      if (alive.current) setNeedsSync(true);
      throw new Error(
        err.status === 403
          ? err.message
          : "输入送达状态待确认。请先查看输出并重新连接，再决定是否再次发送。",
      );
    }
  };
  const open = () => {
    if (opened) {
      show(false);
      return;
    }
    show(true);
    void operate(() => list(preferred(workspace)));
  };
  const run = (source) => {
    show(true);
    void operate(async () => {
      let entry = await list(preferred(workspace));
      if (!alive.current) return;
      if (!entry || entry.ended) entry = await create();
      await submit(
        entry,
        source.replace(/\r\n?/g, "\n").replace(/\n+$/, "") + "\r",
      );
    });
  };
  const send = (data) =>
    operate(async () => {
      if (needsSync || !active.current) throw new Error("请先重新连接终端");
      await submit(active.current, data);
    });
  const close = () =>
    operate(async () => {
      const id = active.current?.id;
      if (!id) return;
      await call(workspace, "close", { id });
      await list("");
    });
  const onEnded = useCallback((id) => {
    if (active.current?.id === id)
      active.current = { ...active.current, ended: true };
    setEntries((old) =>
      old.map((x) => (x.id === id && !x.ended ? { ...x, ended: true } : x)),
    );
  }, []);
  return (
    <ShellContext.Provider
      value={{
        onEnded,
        enabled,
        opened,
        hide: () => show(false),
        open,
        run,
        entries,
        selected,
        busy,
        error,
        needsSync,
        select: (id) => operate(() => list(id)),
        resync: () => operate(() => list(preferred(workspace))),
        create: () => operate(create),
        close,
        send,
        workspace,
      }}
    >
      {children}
    </ShellContext.Provider>
  );
}

export function MobileTerminalProvider({ workspace, enabled, children }) {
  return (
    <ShellSession
      key={workspace || ""}
      workspace={workspace}
      enabled={enabled && !!workspace}
    >
      {children}
    </ShellSession>
  );
}
export function MobileTerminalButton() {
  const t = useContext(ShellContext);
  if (!t?.enabled) return null;
  return (
    <button
      className="icon-button mobile-shell-trigger"
      aria-label="客机终端"
      aria-expanded={t.opened}
      title="客机终端"
      onClick={t.open}
    >
      <TerminalIcon size={19} />
    </button>
  );
}
export function RunSnippetButton({ language, source }) {
  const terminal = useContext(ShellContext);
  const runnable = useContext(RunnableBody);
  if (
    !terminal?.enabled ||
    !runnable ||
    !/^(bash|sh|zsh|shell)(\s|$)/i.test(language || "") ||
    !source.trim() ||
    unsafeSnippet.test(source.replace(/\r\n/g, "\n"))
  )
    return null;
  return (
    <button
      type="button"
      className="code-run"
      disabled={terminal.busy || terminal.needsSync}
      aria-label="在项目终端运行此代码块"
      onClick={() => terminal.run(source)}
    >
      <Play size={13} />
      运行
    </button>
  );
}
function bufferText(term) {
  const buf = term.buffer.active;
  const parts = [];
  for (let i = 0; i < buf.length; i++) {
    const line = buf.getLine(i);
    if (!line) continue;
    if (parts.length && !line.isWrapped) parts.push("\n");
    parts.push(line.translateToString(true));
  }
  return parts.join("").trimEnd();
}
function shellTheme(element) {
  const css = getComputedStyle(element);
  const color = token => css.getPropertyValue(token).trim();
  return {
    background: color("--paper"), foreground: color("--ink"),
    cursor: color("--ink"), cursorAccent: color("--paper"),
    selectionBackground: color("--selected"), green: color("--green"),
  };
}
function TerminalScreen({
  workspace,
  id,
  selectionMode,
  onFrameError,
  onEnded,
}) {
  const view = useRef(null);
  const xterm = useRef(null);
  const [plain, setPlain] = useState("");
  const showPlain = useRef(selectionMode);
  showPlain.current = selectionMode;
  useEffect(() => {
    if (selectionMode && xterm.current) setPlain(bufferText(xterm.current));
  }, [selectionMode]);
  useEffect(() => {
    const t = new Terminal({
      disableStdin: true,
      fontFamily: "ui-monospace, Menlo, monospace",
      fontSize: 13,
      scrollback: 2500,
      theme: shellTheme(view.current),
      minimumContrastRatio: 4.5,
      cursorBlink: false,
    });
    const fit = new FitAddon();
    t.loadAddon(fit);
    t.open(view.current);
    xterm.current = t;
    const appearance = matchMedia("(prefers-color-scheme: dark)");
    const applyTheme = () => { if (view.current) t.options.theme = shellTheme(view.current); };
    appearance.addEventListener("change", applyTheme);
    const documentTheme = new MutationObserver(applyTheme);
    documentTheme.observe(document.documentElement, {attributes:true, attributeFilter:["style","class","data-theme"]});
    let timer,
      resizeTimer,
      after = 0,
      lastSize = "",
      delay = 260;
    const controller = new AbortController();
    const fitView = () => {
      clearTimeout(resizeTimer);
      resizeTimer = setTimeout(() => {
        if (controller.signal.aborted || !view.current?.clientWidth) return;
        fit.fit();
        if (t.cols <= 1 || t.rows <= 1 || t.cols >= 600 || t.rows >= 400)
          return;
        const size = t.cols + "x" + t.rows;
        if (size === lastSize) return;
        lastSize = size;
        call(
          workspace,
          "resize",
          { id, cols: t.cols, rows: t.rows },
          controller.signal,
        ).catch(() => {
          lastSize = "";
        });
      }, 100);
    };
    const observer = new ResizeObserver(fitView);
    observer.observe(view.current);
    fitView();
    const poll = async () => {
      try {
        if (document.hidden) {
          timer = setTimeout(poll, 1000);
          return;
        }
        const frame = await call(
          workspace,
          "read",
          { id, offset: after },
          controller.signal,
        );
        if (controller.signal.aborted) return;
        if (frame.start !== after) {
          t.reset();
          t.writeln("[仅保留最近的终端输出]");
        }
        if (frame.data) {
          const chunk = Uint8Array.from(atob(frame.data), (c) =>
            c.charCodeAt(0),
          );
          await new Promise((resolve) => t.write(chunk, resolve));
        }
        if (controller.signal.aborted) return;
        after = frame.next;
        if (showPlain.current && frame.data && window.getSelection()?.isCollapsed !== false)
          setPlain(bufferText(t));
        onFrameError("");
        if (frame.ended && after >= frame.end) {
          onEnded(id);
          return;
        }
        delay =
          after < frame.end ? 0 : frame.data ? 160 : Math.min(950, delay + 100);
      } catch (err) {
        if (controller.signal.aborted) return;
        onFrameError(err.message || "终端读取失败");
        if ([401, 403, 404, 410, 423].includes(err.status)) return;
        delay = 1500;
      }
      timer = setTimeout(poll, delay);
    };
    void poll();
    return () => {
      controller.abort();
      clearTimeout(timer);
      clearTimeout(resizeTimer);
      observer.disconnect();
      appearance.removeEventListener("change", applyTheme);
      documentTheme.disconnect();
      xterm.current = null;
      t.dispose();
    };
  }, [workspace, id, onFrameError, onEnded]);
  return (
    <div className="phone-shell-screen">
      <div
        ref={view}
        className="phone-shell-grid"
        aria-label="终端输出"
        aria-hidden={selectionMode}
      />
      {selectionMode && (
        <pre
          className="phone-shell-selection"
          tabIndex="0"
          aria-label="可选中复制的终端输出"
        >
          {plain}
        </pre>
      )}
    </div>
  );
}
export function MobileTerminalPanel() {
  const t = useContext(ShellContext);
  if (!t?.enabled || !t.opened) return null;
  return <ShellPanel terminal={t} />;
}
function ShellPanel({ terminal: t }) {
  const [copyMode, setCopyMode] = useState(false),
    [confirmEnd, setConfirmEnd] = useState(false);
  const [input, setInput] = useState(""),
    [frameError, setFrameError] = useState("");
  const entry = t.entries.find((x) => x.id === t.selected);
  const [screenKey, reopen] = useState(0);
  const [wide, setWide] = useState(false);
  useEffect(() => {
    // screen dimensions remain stable while the IME shortens the web view;
    // the current viewport width also excludes narrow split-screen windows.
    const measure = () =>
      setWide(
        window.innerWidth >= 640 &&
          Math.min(screen.width, screen.height) >= 600,
      );
    measure();
    window.addEventListener("resize", measure);
    return () => window.removeEventListener("resize", measure);
  }, []);
  useEffect(() => {
    setInput("");
    setCopyMode(false);
    setConfirmEnd(false);
    setFrameError("");
  }, [t.selected]);
  const send = async (e) => {
    e.preventDefault();
    const ok = await t.send(input.replace(/\r\n?/g, "\n") + "\r");
    if (ok) setInput("");
  };
  const unavailable = t.busy || !entry || entry.ended || t.needsSync;
  return (
    <aside
      className="phone-shell-panel"
      data-wide={wide}
      role="dialog"
      aria-label="客机终端"
    >
      <div className="phone-shell-heading">
        <TerminalIcon size={18} />
        <strong>终端</strong><span className="shell-workspace-name" title={t.workspace}>{t.workspace.split(/[\\/]/).filter(Boolean).at(-1)}</span>
        <button
          type="button"
          className="icon-button"
          aria-label="新建终端"
          disabled={t.busy}
          onClick={t.create}
        >
          <Plus size={19} />
        </button>
        <button
          type="button"
          className="icon-button"
          aria-label="收起终端面板"
          onClick={t.hide}
        >
          <ChevronDown size={20} />
        </button>
      </div>
      <div className="phone-shell-tools">
        <InlineSelect label="选择终端" value={t.selected}
          disabled={!entry || t.busy}
          options={t.entries.map(shell => ({value:shell.id,label:shell.title + (shell.ended ? " · 已结束" : "")}))}
          onChange={t.select} />
        <button
          type="button"
          aria-pressed={copyMode}
          disabled={!entry}
          onClick={() => setCopyMode(!copyMode)}
        >
          <TextSelect size={15} />
          选取输出
        </button>
        <button
          type="button"
          aria-label="关闭并结束当前终端"
          disabled={!entry || t.busy}
          onClick={() => setConfirmEnd(true)}
        >
          <X size={14} />
          结束
        </button>
      </div>
      {(t.error || frameError) && (
        <div className="phone-shell-notice" role="alert">
          {t.error || frameError}
          <button
            type="button"
            disabled={t.busy}
            onClick={async () => {
              if (await t.resync()) reopen((n) => n + 1);
            }}
          >
            重新连接
          </button>
        </div>
      )}
      {confirmEnd && (
        <div className="phone-shell-end" role="alert">
          结束「{entry?.title}」及其中的程序？
          <button type="button" onClick={() => setConfirmEnd(false)}>
            取消
          </button>
          <button
            type="button"
            disabled={t.busy}
            onClick={async () => {
              if (await t.close()) setConfirmEnd(false);
            }}
          >
            结束终端
          </button>
        </div>
      )}
      {entry ? (
        <TerminalScreen
          key={entry.id + ":" + screenKey}
          workspace={t.workspace}
          id={entry.id}
          selectionMode={copyMode}
          onFrameError={setFrameError}
          onEnded={t.onEnded}
        />
      ) : (
        <div className="phone-shell-empty">
          <button
            className="action"
            type="button"
            disabled={t.busy}
            onClick={t.create}
          >
            <Plus size={16} />
            新建终端
          </button>
        </div>
      )}
      {entry && (
        <>
          <div className="phone-shell-keys">
            {[
              ["Ctrl+C", "\x03"],
              ["Tab", "\t"],
              ["Esc", "\x1b"],
              ["↑", "\x1b[A"],
              ["↓", "\x1b[B"],
              ["←", "\x1b[D"],
              ["→", "\x1b[C"],
            ].map(([label, value]) => (
              <button
                key={label}
                type="button"
                disabled={unavailable}
                onClick={() => t.send(value)}
              >
                {label}
              </button>
            ))}
          </div>
          <form className="phone-shell-input" onSubmit={send}>
            <textarea
              rows="1"
              aria-label="终端输入"
              placeholder="输入或粘贴命令"
              value={input}
              disabled={unavailable}
              onChange={(e) => setInput(e.target.value)}
              onKeyDown={(e) => {
                if (
                  e.key === "Enter" &&
                  !e.shiftKey &&
                  !e.nativeEvent.isComposing
                ) {
                  e.preventDefault();
                  void send(e);
                }
              }}
            />
            <button type="submit" disabled={unavailable}>
              回车
            </button>
          </form>
        </>
      )}
    </aside>
  );
}
