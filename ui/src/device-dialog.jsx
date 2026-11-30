import React, { useEffect, useId, useRef } from "react";
import { createPortal } from "react-dom";
import { X } from "lucide-react";
import "./device-dialog.css";

export function DeviceDialog({
  title,
  icon: Icon,
  closeLabel = "关闭",
  onClose,
  children,
  footer,
  role,
}) {
  const panel = useRef(null);
  const heading = useId();
  useEffect(() => {
    const dialog = panel.current;
    dialog.showModal();
    return () => dialog.close();
  }, []);
  return createPortal(
    <dialog
      ref={panel}
      role={role}
      className="device-dialog"
      aria-labelledby={heading}
      onCancel={(event) => {
        event.preventDefault();
        onClose?.();
      }}
    >
      <header className="device-dialog-heading">
        {Icon && <Icon size={19} aria-hidden="true" />}
        <h2 id={heading}>{title}</h2>
        {onClose && (
          <button
            type="button"
            className="device-dialog-close"
            aria-label={closeLabel}
            onClick={onClose}
          >
            <X size={19} />
          </button>
        )}
      </header>
      <div className="device-dialog-content">{children}</div>
      {footer && <footer className="device-dialog-footer">{footer}</footer>}
    </dialog>,
    document.body,
  );
}
