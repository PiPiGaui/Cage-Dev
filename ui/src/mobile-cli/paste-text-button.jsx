import React, { useRef, useState } from "react";
import { ClipboardPaste } from "lucide-react";

export function PasteTextButton({ inputRef, disabled, onChange }) {
  const [note, setNote] = useState("");
  const reading = useRef(false);
  const label = <><ClipboardPaste size={17}/>粘贴文本</>;

  function focusInput() {
    const input = inputRef.current;
    if (!input || input.disabled) return null;
    input.focus({ preventScroll: true });
    return input;
  }

  async function paste() {
    const input = focusInput();
    if (!input || reading.current) return;
    setNote("");
    if (!navigator.clipboard?.readText) {
      setNote("请在输入框内长按并选择粘贴。");
      return;
    }
    const original = input.value;
    const start = input.selectionStart, end = input.selectionEnd;
    reading.current = true;
    try {
      // Invoke the system prompt within this tap. Its reply can outlive the chat.
      const text = await navigator.clipboard.readText();
      if (inputRef.current !== input || !input.isConnected || input.disabled || document.hidden || document.activeElement !== input) return;
      if (input.value !== original || input.selectionStart !== start || input.selectionEnd !== end) {
        setNote("光标或草稿已变化，请重新点粘贴。");
        return;
      }
      if (!text) {
        setNote("剪贴板中没有文字。");
        return;
      }
      input.setRangeText(text.replace(/\r\n?/g, "\n"), start, end, "end");
      onChange(input.value);
    } catch {
      if (inputRef.current === input && input.isConnected) setNote("未能读取剪贴板，请在输入框内长按并选择粘贴。");
    } finally {
      reading.current = false;
    }
  }

  return <>
    {window.__cageDevices?.nativeTextPaste && !disabled
      ? <a href="cage://paste-text" role="button" className="composer-text-paste"
          onMouseDown={e => e.preventDefault()}
          onClick={e => {
            const input = focusInput();
            if (!input) { e.preventDefault(); return; }
            const token = crypto.randomUUID();
            input.dataset.cagePaste = token;
            e.currentTarget.href = "cage://paste-text/" + token;
          }}
          onKeyDown={e => { if (e.key === " ") { e.preventDefault(); e.currentTarget.click(); } }}>{label}</a>
      : <button type="button" disabled={disabled} onMouseDown={e => e.preventDefault()} onClick={paste}>{label}</button>}
    {note && <small className="paste-text-note" role="status">{note}</small>}
  </>;
}
