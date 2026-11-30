import React, { useState } from "react";
import { Usb } from "lucide-react";
import { DeviceDialog } from "./device-dialog";
import { USBDevicePanel } from "./usb-device-panel";

export function USBQuickButton({ call }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button
        type="button"
        className="icon-button usb-quick-button"
        title="USB 设备"
        aria-label="USB 设备"
        aria-haspopup="dialog"
        aria-expanded={open}
        onClick={() => setOpen(true)}
      >
        <Usb size={18} />
      </button>
      {open && (
        <DeviceDialog
          title="USB 设备"
          icon={Usb}
          closeLabel="关闭 USB 面板"
          onClose={() => setOpen(false)}
        >
          <USBDevicePanel call={call} initialOpen />
        </DeviceDialog>
      )}
    </>
  );
}
