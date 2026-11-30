import { useEffect, useRef, useState } from "react";
import { retryableSessionError, sessionRetryDelay } from "./session-recovery.mjs";
import { request, sessionPath } from "./transport.mjs";

// A phone can acquire a different loopback origin after restarting. The host
// remembers the applied turn per pairing. Session storage bridges a lost ACK
// while this WebView is alive; it contains no message or attachment contents.
export function useInterruptedDraft({ id, session, visible, restore }) {
  const turn = session?.turns?.at(-1);
  const turnID = turn?.status === "stopped" && !session.paused ? turn.id : null;
  const generation = session?.generation;
  const restoreRef = useRef(restore);
  restoreRef.current = restore;
  const local = useRef("");
  const manual = useRef(null);
  const [offered, setOffered] = useState(null);
  useEffect(() => {
    manual.current = null;
    setOffered(null);
    if (!visible || !turnID || !generation) return;
    const controller = new AbortController();
    const key = "cage-interrupt-draft:" + id;
    const pending = "pending:" + turnID, done = "done:" + turnID;
    let timer, retry = 0;
    const save = value => {
      local.current = value;
      try { sessionStorage.setItem(key, value); } catch { /* host receipt still applies */ }
    };
    try { local.current = sessionStorage.getItem(key) || local.current; } catch { /* optional */ }
    const call = (action, signal) => request(sessionPath(id) + "/interrupt-draft", {
      body: { action, turn_id: turnID, generation }, signal,
    });
    function retryLater(error, fn) {
      if (!controller.signal.aborted && retryableSessionError(error)) {
        timer = setTimeout(fn, sessionRetryDelay(++retry));
      }
    }
    async function acknowledge() {
      try {
        // Keep a just-applied ACK alive when the viewer switches chats.
        await call("ack");
        if (local.current === pending) save(done);
      } catch (error) { retryLater(error, acknowledge); }
    }
    function apply(explicit) {
      if (controller.signal.aborted) return;
      const result = restoreRef.current(turnID, generation, explicit);
      if (result === "applied") {
        save(pending);
        manual.current = null;
        setOffered(null);
        void acknowledge();
      } else if (result === "occupied") {
        manual.current = () => apply(true);
        setOffered(turnID);
      }
    }
    async function check() {
      if (local.current === done) return;
      if (local.current === pending) { await acknowledge(); return; }
      try {
        const result = await call("check", controller.signal);
        if (controller.signal.aborted) return;
        if (result.available) apply(false); else save(done);
      } catch (error) { retryLater(error, check); }
    }
    void check();
    return () => { clearTimeout(timer); controller.abort(); manual.current = null; };
  }, [id, turnID, generation, visible]);
  return offered === turnID && offered ? () => manual.current?.() : null;
}
