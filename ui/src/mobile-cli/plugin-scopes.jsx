import React, { useEffect, useRef, useState } from "react";
import { request, sessionPath } from "./transport.mjs";

// Authority is evaluated on the host against the current approval, account,
// manifest and phone identity. No persistent permission is cached by the UI.
export function PluginScopes({ sessionID, turnID, approval, busy, onAllow }) {
  const [info, setInfo] = useState(null),
    [error, setError] = useState(""),
    [saving, setSaving] = useState(false);
  const allow = useRef(onAllow);
  allow.current = onAllow;
  const endpoint = sessionPath(sessionID) + "/mcp-rule";
  const tool = approval.tool || "",
    id = approval.id;
  useEffect(() => {
    setInfo(null);
    setError("");
    if (!tool.startsWith("mcp__computer__") || approval.preview) return;
    const c = new AbortController();
    request(endpoint, {
      body: { action: "check", turn: turnID, approval: id },
      signal: c.signal,
    })
      .then((v) => {
        if (c.signal.aborted) return;
        setInfo(v);
        if (v.allowed) allow.current();
      })
      .catch(() => {});
    return () => c.abort();
  }, [endpoint, turnID, id, tool, approval.preview]);
  async function grant(scope) {
    setSaving(true);
    try {
      const v = await request(endpoint, {
        body: { action: "grant", scope, turn: turnID, approval: id },
      });
      if (!v.allowed) throw new Error("审批已变化，请重新读取");
      allow.current();
    } catch (e) {
      setError(e.message);
    } finally {
      setSaving(false);
    }
  }
  if (!info?.eligible) return null;
  return (
    <div className="plugin-scopes">
      <small>
        {info.plugin} · {info.project} · {info.session}
      </small>
      <div className="host-approval-actions">
        <button
          type="button" className="action secondary"
          disabled={saving || busy}
          onClick={() => grant("session")}
        >
          本会话允许此插件
        </button>
        <button
          type="button" className="action secondary"
          disabled={saving || busy}
          onClick={() => grant("project")}
        >
          本项目允许此插件
        </button>
      </div>
      {error && <p role="alert">{error}</p>}
    </div>
  );
}
