export const sessionRetryLimit = 5;
export const sessionRetryDelay = attempt => Math.min(8000, 1000 * 2 ** (attempt - 1));
export const retryableSessionError = error => !error.status || error.status >= 500 || [408, 425, 429].includes(error.status);

export function sessionFailureMessage(error) {
  return error.status ? error.message : "手机与电脑的连接暂时中断。";
}

export function waitForSessionRetry(ms, signal) {
  return new Promise((resolve, reject) => {
    if (signal.aborted) { reject(signal.reason); return; }
    const abort = () => { clearTimeout(timer); reject(signal.reason); };
    const timer = setTimeout(() => { signal.removeEventListener("abort", abort); resolve(); }, ms);
    signal.addEventListener("abort", abort, {once:true});
  });
}

// Read first: a lost HTTP receipt does not mean the message was rejected.
// Resends keep the original payload, using the host's durable admission ledger.
export async function recoverPendingMessage({signal, pending, read, send, progress, wait = waitForSessionRetry}) {
  for (let attempt = 1; !signal.aborted; attempt++) {
    progress(attempt);
    await wait(sessionRetryDelay(attempt), signal);
    if (signal.aborted) return false;
    try {
      const snapshot = await read();
      if (signal.aborted) return false;
      const message = pending();
      if (!message) return true;
      if (snapshot?.paused) return false;
      const latest = snapshot?.turns?.at(-1);
      const busy = ["running", "queued", "stopping"].includes(latest?.status);
      const canRetryNow = message.send_now && latest?.status === "running" && !latest.approval && snapshot.terminal_available;
      if (snapshot && snapshot.can_send !== false && (!busy || canRetryNow)) {
        await send(message);
        if (signal.aborted) return false;
        if (!pending()) return true;
      }
    } catch (error) {
      if (signal.aborted) return false;
      if (!retryableSessionError(error)) throw error;
    }
  }
  return false;
}
