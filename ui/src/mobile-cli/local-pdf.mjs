// The native renderer only receives Blob bytes from the active paired WebView.
// There is no project path, HTTP upload, or session message in this transfer.
export async function previewAndroidPDF(file, signal) {
  const bridge = window.CageDevices;
  const id = crypto.randomUUID();
  const step = 48 * 1024;
  if (!file.size) throw Error("PDF 文件为空。");
  try {
    for (let offset = 0; offset < file.size; offset += step) {
      const bytes = new Uint8Array(
        await file.slice(offset, offset + step).arrayBuffer(),
      );
      if (signal.aborted) throw new DOMException("已取消", "AbortError");
      let binary = "";
      for (let i = 0; i < bytes.length; i += 8192)
        binary += String.fromCharCode(...bytes.subarray(i, i + 8192));
      await new Promise((resolve, reject) => {
        function finish(error) {
          clearTimeout(timer);
          signal.removeEventListener("abort", abort);
          bridge.removeEventListener("message", receive);
          if (error) reject(error);
          else resolve();
        }
        function abort() {
          finish(new DOMException("已取消", "AbortError"));
        }
        function receive(event) {
          let message;
          try {
            message = JSON.parse(event.data);
          } catch {
            return;
          }
          if (message.action !== "previewLocalPDF" || message.id !== id) return;
          finish(message.ok ? undefined : Error("手机无法打开此 PDF。"));
        }
        const timer = setTimeout(
          () => finish(Error("手机 PDF 阅读器没有响应。")),
          15000,
        );
        signal.addEventListener("abort", abort, { once: true });
        bridge.addEventListener("message", receive);
        try {
          bridge.postMessage(
            JSON.stringify({
              action: "previewLocalPDF",
              id,
              size: file.size,
              offset,
              data: btoa(binary),
            }),
          );
        } catch (error) {
          finish(error);
        }
      });
    }
  } catch (error) {
    bridge.postMessage(
      JSON.stringify({ action: "previewLocalPDF", id, cancel: true }),
    );
    throw error;
  }
}
