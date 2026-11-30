import React from "react";
import { Archive, ChevronRight, Download, Monitor } from "lucide-react";
import { workspaceTools } from "./workspace-drawer";
import { deviceCommand } from "./device-navigation.mjs";

export function WorkspacePreferences({
  nativePhone,
  checkAppUpdate,
  host,
  hiddenTools,
  toggle,
  onArchives,
}) {
  return (
    <div className="workspace-preferences">
      <h1>设置</h1>
      {nativePhone && (
        <section aria-labelledby="pref-host">
          <h2 id="pref-host">电脑连接</h2>
          <button
            className="pref-navigation"
            type="button"
            onClick={() => deviceCommand("connectionSettings")}
          >
            <Monitor size={18} />
            <span>连接设置{host && <small>{host}</small>}</span>
            <ChevronRight size={16} />
          </button>
        </section>
      )}
      <section aria-labelledby="pref-tools">
        <h2 id="pref-tools">侧栏入口</h2>
        <div className="pref-list">
          {workspaceTools.map(({ id, name, icon: Icon }) => (
            <label className="pref-tool" key={id}>
              <Icon size={18} />
              <span>{name}</span>
              <input
                type="checkbox"
                checked={!hiddenTools.includes(id)}
                onChange={() => toggle(id)}
              />
            </label>
          ))}
        </div>
      </section>
      {nativePhone && checkAppUpdate && (
        <button className="pref-navigation" type="button" onClick={() => deviceCommand("checkAppUpdate")}>
          <Download size={18}/><span>检查更新</span><ChevronRight size={16}/>
        </button>
      )}
      <button className="pref-navigation" type="button" onClick={onArchives}>
        <Archive size={18} />
        <span>已归档会话</span>
        <ChevronRight size={16} />
      </button>
    </div>
  );
}
