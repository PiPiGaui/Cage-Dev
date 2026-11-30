import React, { useEffect, useState } from "react";
import { api } from "./api";
import { Modal } from "./modal";
const key = "cage.dev.permissions.v1";
export function PhonePermissionGuide({ onManage }) {
  const [visible, setVisible] = useState(() => {
    try {
      return !localStorage.getItem(key);
    } catch {
      return true;
    }
  });
  const [needsPairing, setNeedsPairing] = useState(false);
  useEffect(() => {
    if (!visible) return;
    let alive = true;
    api("/mobile-pair")
      .then(pair => {
        if (alive) setNeedsPairing(!pair.paired && !pair.devices?.length);
      })
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, [visible]);
  function close() {
    try {
      localStorage.setItem(key, "1");
    } catch {
      /* optional preference */
    }
    setVisible(false);
  }
  if (!visible || !needsPairing) return null;
  return (
    <Modal
      title="连接手机"
      onClose={close}
      footer={
        <>
          <button onClick={close}>稍后</button>
          <button
            className="primary"
            onClick={() => {
              close();
              onManage();
            }}
          >
            配置远程连接
          </button>
        </>
      }
    >
      <p>
        配对后即可在手机上使用电脑文件、项目和终端。在「设置 → 远程连接」移除设备即可断开配对。
      </p>
    </Modal>
  );
}
