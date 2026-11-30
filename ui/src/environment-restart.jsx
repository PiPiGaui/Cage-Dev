import React, { useEffect, useRef, useState } from "react";
import { RotateCcw } from "lucide-react";
import { DeviceDialog } from "./device-dialog";
import "./environment-restart.css";

const ticketKey = "cage.pending-environment-restart";
function savedTicket() {
  try {
    return sessionStorage.getItem(ticketKey) || "";
  } catch {
    return "";
  }
}
function saveTicket(value) {
  try {
    if (value) sessionStorage.setItem(ticketKey, value);
    else sessionStorage.removeItem(ticketKey);
  } catch {
    /* The host also remembers the request. */
  }
}

export function EnvironmentRestartDialog({ request, onClose, onComplete }) {
  const [state, setState] = useState(null);
  const [job, setJob] = useState(null);
  const [sending, setSending] = useState(false);
  const [error, setError] = useState("");
  const [revision, setRevision] = useState(0);
  const ticket = useRef(savedTicket());
  const posting = useRef(false);
  const epoch = useRef(0);
  const alive = useRef(true);
  const afterFinish = useRef(onComplete);
  afterFinish.current = onComplete;

  function accept(next) {
    setState(next);
    const record = next.job;
    if (!record || (!record.running && record.request_id !== ticket.current))
      return false;
    setJob(record);
    setError("");
    if (record.running) {
      ticket.current = record.request_id;
      saveTicket(ticket.current);
    } else {
      ticket.current = "";
      saveTicket("");
      afterFinish.current?.();
    }
    return record.running;
  }

  useEffect(() => {
    alive.current = true;
    const controller = new AbortController();
    let timer;
    async function poll() {
      const sequence = epoch.current;
      if (posting.current) return;
      let repeat = false;
      try {
        const next = await request(null, controller.signal);
        if (controller.signal.aborted || sequence !== epoch.current) return;
        repeat = accept(next) || (next.busy && !next.job?.running);
      } catch (e) {
        if (controller.signal.aborted || sequence !== epoch.current) return;
        setError(e.message);
        repeat = !!ticket.current && (!e.status || e.status >= 500);
      }
      if (repeat && !controller.signal.aborted) timer = setTimeout(poll, 1400);
    }
    void poll();
    return () => {
      controller.abort();
      clearTimeout(timer);
      alive.current = false;
    };
  }, [request, revision]);

  async function restart() {
    if (posting.current || state?.busy || job?.running) return;
    posting.current = true;
    ++epoch.current;
    setSending(true);
    setError("");
    ticket.current ||= crypto.randomUUID();
    saveTicket(ticket.current);
    try {
      const next = await request(ticket.current);
      if (alive.current) accept(next);
    } catch (e) {
      if (alive.current) setError(e.message);
      if (e.status >= 400 && e.status < 500 && e.status !== 408) {
        ticket.current = "";
        saveTicket("");
      }
    } finally {
      posting.current = false;
      if (alive.current) {
        setSending(false);
        setRevision((value) => value + 1);
      }
    }
  }

  const complete = job && !job.running;
  let message =
    "当前终端和运行中的任务会中断。Cage 会使用原来的虚拟磁盘重新启动，并检查代理出口与网络隔离。";
  if (!state) message = error ? "未能读取环境状态。" : "正在读取环境状态…";
  else if (job?.running) message = job.message || "正在重启环境…";
  else if (complete) {
    if (job.error || job.canceled) message = job.error || "重启已取消。";
    else if (state.ready && state.network_open)
      message = "环境已就绪，外网已放行。";
    else if (state.ready)
      message = state.network_paused
        ? "环境已启动，外网仍处于暂停状态。"
        : "环境已启动，外网尚未通过检查。";
    else message = "重启任务已结束，环境尚未就绪。";
  } else if (state.busy) message = "当前环境正在处理其他操作，请等待操作结束。";
  const footer = (
    <>
      <button type="button" className="restart-secondary" onClick={onClose}>
        {job || sending ? "关闭" : "取消"}
      </button>
      {!complete &&
        !job?.running &&
        (state ? (
          <button
            type="button"
            className="restart-primary"
            disabled={state.busy || sending}
            onClick={restart}
          >
            {sending
              ? "正在提交…"
              : ticket.current
                ? "重试同一次请求"
                : "确认重启"}
          </button>
        ) : (
          error && (
            <button
              type="button"
              className="restart-primary"
              onClick={() => {
                setError("");
                setRevision((n) => n + 1);
              }}
            >
              重新读取
            </button>
          )
        ))}
    </>
  );
  return (
    <DeviceDialog
      title="重启 Cage 环境"
      closeLabel="关闭重启面板"
      icon={RotateCcw}
      onClose={onClose}
      footer={footer}
    >
      <p className="restart-message" role="status">
        {message}
      </p>
      {error && (
        <p className="restart-error" role="alert">
          {error}
        </p>
      )}
    </DeviceDialog>
  );
}
