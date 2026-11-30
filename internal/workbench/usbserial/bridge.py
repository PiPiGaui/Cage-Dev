"""Serve one selected serial port to an RFC 2217 client over inherited stdio."""
import os
import sys
import threading
from pathlib import Path

sys.path.insert(0, str(Path(__file__).with_name("pyserial.whl")))
import serial
from serial.rfc2217 import PortManager

class Connection:
    def __init__(self):
        self.lock = threading.Lock()

    def write(self, data):
        with self.lock:
            sys.stdout.buffer.write(data)
            sys.stdout.buffer.flush()

def serve_device(dev):
    conn = Connection()
    protocol = PortManager(dev, conn)
    def receive():
        try:
            while True:
                data = os.read(0, 8192)
                if not data:
                    break
                payload = b"".join(protocol.filter(data))
                if payload:
                    dev.write(payload)
        finally:
            os._exit(0)
    threading.Thread(target=receive, daemon=True).start()
    while True:
        payload = dev.read(dev.in_waiting or 1)
        if payload:
            conn.write(b"".join(protocol.escape(payload)))
        protocol.check_modem_lines()


def main():
    port = sys.argv[1]
    if not port.startswith("/dev/cu.") or os.path.realpath(port) != port:
        raise ValueError("invalid serial endpoint")
    with serial.Serial(port, baudrate=115200, timeout=0.3, write_timeout=2, exclusive=True) as dev:
        serve_device(dev)

if __name__ == "__main__":
    main()
