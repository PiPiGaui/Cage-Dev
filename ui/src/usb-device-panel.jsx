import React, { useState, useEffect, useRef } from "react";
import {
  Check,
  ChevronDown,
  RefreshCw,
  Unplug,
  Usb,
  Cable,
  Smartphone,
} from "lucide-react";
import "./usb-devices.css";

export function USBDevicePanel({ call, initialOpen = false }) {
  const [open, setOpen] = useState(initialOpen);
  const [data, setData] = useState(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [pick, setPick] = useState(null);
  const callRef = useRef(call);
  callRef.current = call;
  async function operation(body) {
    setBusy(true);
    setError("");
    try {
      const result = await callRef.current(body);
      setData((previous) =>
        body.action === "detach" ? { ...previous, active: null } : result,
      );
      setPick(null);
    } catch (e) {
      setError(e.message);
    } finally {
      setBusy(false);
    }
  }
  useEffect(() => {
    if (open) void operation({ action: "list" });
  }, [open]);
  const devices = data?.active ? [data.active] : data?.devices || [];
  return (
    <section className={initialOpen ? "usb-picker" : "usb-settings-group"}>
      {!initialOpen && (
        <button
          type="button"
          className="usb-section-toggle"
          aria-expanded={open}
          onClick={() => setOpen(!open)}
        >
          <Usb size={18} />
          <strong>USB 设备</strong>
          <ChevronDown size={16} className={open ? "turned" : ""} />
        </button>
      )}
      {open && (
        <div className="usb-picker-body">
          <div className="usb-list-heading">
            <span>Mac 上的设备</span>
            <button
              type="button"
              className="usb-refresh"
              disabled={busy}
              onClick={() => operation({ action: "list" })}
            >
              <RefreshCw size={14} />
              刷新设备
            </button>
          </div>
          {devices.map((device) => {
            const active = !!data.active;
            const chosen = pick?.id === device.id;
            const Icon = device.kind === "adb" ? Smartphone : Cable;
            const label = (
              <>
                <span className="usb-device-glyph">
                  <Icon size={20} />
                </span>
                <span className="usb-device-name">
                  <strong>{device.label}</strong>
                  <small>
                    {device.kind === "adb" ? "Android ADB" : "USB 串口"}
                  </small>
                </span>
                {active ? (
                  <span className="usb-active">已连接</span>
                ) : (
                  chosen && <Check size={17} />
                )}
              </>
            );
            return active ? (
              <div key={device.id} className="usb-device-row">
                {label}
              </div>
            ) : (
              <button
                type="button"
                key={device.id}
                disabled={busy}
                className="usb-device-row"
                aria-pressed={chosen}
                onClick={() => setPick(device)}
              >
                {label}
              </button>
            );
          })}
          {!devices.length && !error && (
            <p className="usb-empty" role="status">
              {busy
                ? "正在读取设备…"
                : "未发现可用设备。请检查数据线以及 Mac 和设备上的连接许可。"}
            </p>
          )}
          {pick && !data?.active && (
            <div className="usb-decision">
              <p>连接后，当前 Debian 中的所有会话均可读写和调试这台设备。</p>
              <div>
                <button
                  type="button"
                  className="usb-secondary"
                  disabled={busy}
                  onClick={() => setPick(null)}
                >
                  取消
                </button>
                <button
                  type="button"
                  className="usb-primary"
                  disabled={busy}
                  onClick={() => operation({ action: "attach", id: pick.id })}
                >
                  授权并连接
                </button>
              </div>
            </div>
          )}
          {data?.active && (
            <div className="usb-decision">
              <p>
                {data.active.kind === "adb" ? (
                  <>
                    在 Debian 终端输入 <code>adb devices</code> 查看设备。
                  </>
                ) : (
                  <>
                    串口地址 <code>rfc2217://127.0.0.1:18317</code>
                  </>
                )}
              </p>
              <div>
                <button
                  type="button"
                  className="usb-secondary"
                  disabled={busy}
                  onClick={() => operation({ action: "detach" })}
                >
                  <Unplug size={15} />
                  断开设备并撤销授权
                </button>
              </div>
            </div>
          )}
          {error && (
            <p className="usb-error" role="alert">
              {error}
            </p>
          )}
        </div>
      )}
    </section>
  );
}
