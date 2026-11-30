import React, { useEffect, useRef, useState } from "react";
import { ChevronDown, Settings2 } from "lucide-react";
import { DeviceDialog } from "../device-dialog";
import { InlineSelect } from "./inline-select";
import "./session-controls.css";
import { request, sessionPath } from "./transport.mjs";

import {
  models,
  efforts,
  permissions,
  speeds,
  ultracodeModes,
} from "./session-control-commands.mjs";

function prefs(session) {
  const p = session?.preferred_controls || {};
  return {
    ultracode: p.ultracode || "inherit",
    model: p.model || "",
    effort: p.effort || "",
    permission: p.permission || "",
    fast: p.fast == null ? "" : String(p.fast),
  };
}
function row(label, value, options, set, focusRef) {
  return (
    <div className="session-setting" ref={focusRef}>
      <span className="session-setting-name">{label}</span>
      <InlineSelect
        label={label}
        value={value}
        options={options.map(([id, name]) => ({ value: id, label: name }))}
        onChange={set}
      />
    </div>
  );
}
function observedLabels(state) {
  const permission =
    state.permission === "default"
      ? "手动审批"
      : permissions.find(([id]) => id === state.permission)?.[1] ||
        state.permission;
  return [
    state.model,
    state.effort,
    state.fast == null ? "" : state.fast ? "Fast" : "标准速度",
    permission,
    state.ultracode === "on" ? "Ultracode 开启" : state.ultracode === "off" ? "Ultracode 关闭" : "",
  ].filter(Boolean);
}
export function SessionControls({
  session,
  ready,
  busy,
  onChanged,
  editor,
  setEditor,
}) {
  const focusField = useRef(null);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState("");
  const [applied, setApplied] = useState(null);
  const [values, setValues] = useState(() => prefs(session));
  useEffect(() => {
    if (!editor) setValues(prefs(session));
  }, [
    session?.id,
    session?.preferred_controls?.ultracode,
    session?.preferred_controls?.model,
    session?.preferred_controls?.effort,
    session?.preferred_controls?.fast,
    session?.preferred_controls?.permission,
    editor,
  ]);
  useEffect(() => {
    setError("");
    setApplied(null);
    if (!editor?.field) return;
    if (editor.value !== undefined)
      setValues((current) => ({ ...current, [editor.field]: editor.value }));
    const frame = requestAnimationFrame(() =>
      focusField.current?.querySelector('[role="combobox"]')?.focus(),
    );
    return () => cancelAnimationFrame(frame);
  }, [editor]);
  const runtime = session?.observed_controls || {};
  const observed = observedLabels(runtime);
  const savedOnly = observedLabels(Object.fromEntries(
    Object.entries(session?.preferred_controls || {}).filter(([key]) => runtime[key] == null),
  ));
  const extended = session?.extended_controls === true;
  const requiresUpdate = !extended && (values.permission === "bypassPermissions" || values.ultracode !== "inherit");
  const unavailable =
    requiresUpdate ||
    !ready ||
    !session?.terminal_available ||
    !(session.settings_connection || session.desktop_terminal_id) ||
    !session.can_send ||
    session.active ||
    session.paused ||
    busy ||
    submitting;
  const setter = (name) => (value) => {
    setError("");
    setApplied(null);
    setValues((current) => ({ ...current, [name]: value }));
  };
  async function apply() {
    if (unavailable) return;
    setSubmitting(true);
    setError("");
    try {
      const reply = await request(sessionPath(session.id) + "/controls", {
        body: {
          terminal_id: session.desktop_terminal_id,
          settings_connection: session.settings_connection,
          settings: {
            ...(extended ? { ultracode: values.ultracode } : {}),
            model: values.model,
            effort: values.effort,
            permission: values.permission,
            fast: values.fast === "" ? null : values.fast === "true",
          },
        },
      });
      setApplied(reply.settings_connection || "");
      onChanged();
    } catch (e) {
      setError(e.message);
      onChanged();
    } finally {
      setSubmitting(false);
    }
  }
  if (!session) return null;
  return (
    <div className="session-controls">
      <button
        type="button"
        className="setting-summary"
        aria-label="会话设置"
        title={
          observed.length ? "会话设置 · " + observed.join(" · ") : "会话设置"
        }
        aria-haspopup="dialog"
        aria-expanded={Boolean(editor)}
        onClick={() => setEditor(editor ? null : {})}
      >
        <Settings2 size={16} aria-hidden="true" />
        <span className="setting-trigger-label">会话设置</span>
        <span className="setting-trigger-current">
          {observed.join(" · ") || "会话设置"}
        </span>
        <ChevronDown
          className="setting-trigger-caret"
          size={15}
          aria-hidden="true"
        />
      </button>
      {editor && (
        <DeviceDialog
          title="会话设置"
          icon={Settings2}
          closeLabel="关闭会话设置"
          onClose={() => setEditor(null)}
          footer={
            <button
              type="button"
              className="action primary"
              disabled={unavailable}
              onClick={apply}
            >
              {submitting ? "正在重连…" : "应用并重连会话"}
            </button>
          }
        >
          <div className="session-settings-editor">
            <p className="session-observed-controls">
              {observed.length
                ? "当前 · " + observed.join(" · ")
                : "等待 Claude Code 上报运行设置。"}
              {savedOnly.length > 0 && <><br />已保存，CLI 尚未上报 · {savedOnly.join(" · ")}</>}
            </p>
            {row(
              "模型",
              values.model,
              models,
              setter("model"),
              editor.field === "model" ? focusField : null,
            )}
            {row(
              "推理强度",
              values.effort,
              efforts,
              setter("effort"),
              editor.field === "effort" ? focusField : null,
            )}
            {row(
              "速度",
              values.fast,
              speeds,
              setter("fast"),
              editor.field === "fast" ? focusField : null,
            )}
            {row(
              "权限模式",
              values.permission,
              extended ? permissions : permissions.filter(([mode]) => mode !== "bypassPermissions"),
              setter("permission"),
              editor.field === "permission" ? focusField : null,
            )}
            {extended && row(
              "Ultracode",
              values.ultracode,
              ultracodeModes,
              setter("ultracode"),
              editor.field === "ultracode" ? focusField : null,
            )}
            {!extended && <small>更新电脑端 Cage 后可选择 Bypass 和 Ultracode。</small>}
            {values.permission === "bypassPermissions" && <small>当前会话的大部分工具调用会直接执行。</small>}
            {values.fast === "true" && (
              <small>Fast 需要账号与模型支持，可能产生额外使用费用。</small>
            )}
            <small className="session-setting-note">
              {session.active
                ? "等待本轮结束和审批完成后可更改。"
                : "应用时会重开当前 CLI，保留对话记录；电脑终端中未发送的输入不会随进程恢复。"}
            </small>
            {applied !== null && <small role="status">
              {applied && session.settings_connection === applied && session.can_send
                ? "已重新连接到原会话。" : "启动设置已保存，正在同步会话状态。"}
            </small>}
            {error && <span role="alert">{error}</span>}
          </div>
        </DeviceDialog>
      )}
    </div>
  );
}
