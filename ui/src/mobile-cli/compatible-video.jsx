import React, { useEffect, useRef, useState } from "react";
import { fileRequest, streamURL } from "./session-files.mjs";

export function CompatibleVideo({ id, selection, version }) {
  const [converted, setConverted] = useState(false),
    [failed, setFailed] = useState(false),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const task = useRef(null);
  useEffect(() => () => task.current?.abort(), []);
  async function convert() {
    if (task.current) return;
    const c = new AbortController();
    task.current = c;
    setBusy(true);
    setError("");
    try {
      while (!c.signal.aborted) {
        const v = await fileRequest(
          id,
          { ...selection, version, variant: "mp4", action: "video" },
          c.signal,
        );
        if (c.signal.aborted) return;
        if (v.ready) {
          setConverted(true);
          setFailed(false);
          return;
        }
        await new Promise((resolve) => setTimeout(resolve, 1500));
      }
    } catch (e) {
      if (!c.signal.aborted) setError(e.message);
    } finally {
      task.current = null;
      if (!c.signal.aborted) setBusy(false);
    }
  }
  const src = streamURL(
    id,
    converted ? { ...selection, variant: "mp4" } : selection,
    version,
    true,
  );
  return (
    <>
      <video
        key={src}
        controls
        playsInline
        preload="metadata"
        src={src}
        onError={() => setFailed(true)}
      />
      {failed && !converted && (
        <button type="button" className="action secondary video-convert" disabled={busy} onClick={convert}>
          {busy ? "电脑正在准备兼容预览…" : "使用电脑生成兼容预览"}
        </button>
      )}
      {error && <small role="alert">{error}</small>}
      {failed && converted && <small>此设备仍无法播放，可下载原视频。</small>}
    </>
  );
}
