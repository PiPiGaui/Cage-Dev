import React, { useEffect, useState } from "react";
import { Blocks, ChevronRight, ShieldCheck } from "lucide-react";
import { DeviceDialog } from "../device-dialog";
export function HostPluginPanel({ request }) {
  const [open, setOpen] = useState(false),
    [data, setData] = useState(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function run(body) {
    setBusy(true);
    setError("");
    try {
      await request("/host-plugins", { body }).then(async (result) => {
        setData(
          body.action === "clearRules"
            ? await request("/host-plugins", { body: { action: "list" } })
            : result,
        );
      });
    } catch (e) {
      setError(e.message);
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <button
        className="tool-link"
        type="button"
        aria-haspopup="dialog"
        onClick={() => {
          setOpen(true);
          run({ action: "list" });
        }}
      >
        <Blocks size={18} />
        Cage MCP 插件
      </button>
      {open && (
        <DeviceDialog
          title="Cage MCP 插件"
          icon={Blocks}
          onClose={() => setOpen(false)}
        >
          {data && !data.enabled && (
            <p className="feature-note">电脑端插件总开关已关闭</p>
          )}
          {!data && !error && (
            <p className="feature-note" role="status">
              正在读取插件…
            </p>
          )}
          {data && !data.plugins.length && (
            <p className="feature-note">暂无已安装的插件。</p>
          )}
          <div className="phone-plugin-list">
            {data?.plugins.map((p) => (
              <div className="phone-plugin-row" key={p.name}>
                <details>
                  <summary>
                    <ChevronRight size={15} />
                    <span>
                      <strong>{p.label || p.name}</strong>
                      <small
                        className={
                          p.loaded ? "plugin-state live" : "plugin-state"
                        }
                      >
                        {p.loaded ? "运行中" : p.enabled ? "已启用" : "停用"}
                      </small>
                    </span>
                  </summary>
                  <ul>
                    {p.tools.map((tool) => (
                      <li key={tool}>
                        <code>{tool}</code>
                      </li>
                    ))}
                  </ul>
                  {!p.tools.length && (
                    <p className="feature-note">没有已加载的工具</p>
                  )}
                </details>
                <button
                  type="button"
                  className="feature-toggle"
                  role="switch"
                  aria-checked={p.enabled}
                  aria-label={
                    (p.enabled ? "停用 " : "启用 ") + (p.label || p.name)
                  }
                  disabled={!data.manage || busy}
                  onClick={() =>
                    run({
                      action: "toggle",
                      plugin: p.name,
                      enabled: !p.enabled,
                    })
                  }
                />
              </div>
            ))}
          </div>
          {data?.approve && (
            <button
              type="button"
              className="action secondary plugin-clear"
              disabled={busy}
              onClick={() => run({ action: "clearRules" })}
            >
              撤销此手机记住的会话和项目审批
            </button>
          )}
          {error && (
            <p className="feature-error" role="alert">
              {error}
            </p>
          )}
        </DeviceDialog>
      )}
    </>
  );
}
export function HostApprovalCard({ request, visible }) {
  const [dismissed, setDismissed] = useState(null);
  const [pending, setPending] = useState(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    if (!visible) return;
    const c = new AbortController();
    let timer;
    async function poll() {
      try {
        const d = await request("/host-approval", {
          body: { action: "list" },
          signal: c.signal,
        });
        if (!c.signal.aborted) setPending(d.pending?.[0] || null);
      } catch {
        if (!c.signal.aborted) setPending(null);
      } finally {
        if (!c.signal.aborted) timer = setTimeout(poll, 2000);
      }
    }
    poll();
    return () => {
      clearTimeout(timer);
      c.abort();
    };
  }, [request, visible]);
  async function decide(scope) {
    setBusy(true);
    setError("");
    try {
      await request("/host-approval", {
        body: { action: "reply", id: pending.id, scope },
      });
      setPending(null);
    } catch (e) {
      setError(e.message);
    } finally {
      setBusy(false);
    }
  }
  if (!pending || !visible) return null;
  const p = pending.prompt;
  if (dismissed === pending.id) return (
    <button type="button" className="pending-host-request" onClick={() => setDismissed(null)}>
      <ShieldCheck size={17}/><span>待审批 · {p.plugin || "commands"}</span><ChevronRight size={15}/>
    </button>
  );
  const footer = (
    <div className="host-approval-actions">
      <button
        className="action secondary"
        disabled={busy}
        onClick={() => decide("deny")}
      >
        拒绝
      </button>
      <button
        className="action primary"
        disabled={busy}
        onClick={() => decide("once")}
      >
        允许一次
      </button>
      {p.kind === "command" && p.project && (
        <button
          className="action secondary"
          disabled={busy}
          onClick={() => decide("project")}
        >
          此项目始终允许命令
        </button>
      )}
    </div>
  );
  return (
    <DeviceDialog
      title="主机 MCP 授权"
      icon={ShieldCheck}
      role="alertdialog"
      onClose={() => setDismissed(pending.id)}
      footer={footer}
    >
      <div className="host-approval-body">
        <strong>
          {p.plugin || "commands"} / {p.tool || "run_command"}
        </strong>
        <p className="feature-note">
          {p.project || "此工具未提供可信项目归属"}
        </p>
        {p.dir && <p className="feature-note">{p.dir}</p>}
        <pre>{p.command || p.arguments}</pre>
        {error && (
          <p className="feature-error" role="alert">
            {error}
          </p>
        )}
      </div>
    </DeviceDialog>
  );
}
