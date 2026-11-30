// Some Android 8+ devices still use a WebView released before Array.at or
// crypto.randomUUID. Preserve request-id entropy when using that renderer.
if (!Array.prototype.at) {
  Object.defineProperty(Array.prototype, "at", {
    configurable: true, writable: true,
    value(index) {
      const n = Math.trunc(Number(index)) || 0;
      const i = n < 0 ? this.length + n : n;
      return i >= 0 && i < this.length ? this[i] : undefined;
    },
  });
}
if (globalThis.crypto && !globalThis.crypto.randomUUID) {
  Object.defineProperty(globalThis.crypto, "randomUUID", {
    configurable: true, value() {
      const bytes = crypto.getRandomValues(new Uint8Array(16));
      bytes[6] = (bytes[6] & 15) | 64;
      bytes[8] = (bytes[8] & 63) | 128;
      const s = Array.from(bytes, b => b.toString(16).padStart(2, "0")).join("");
      return [s.slice(0,8),s.slice(8,12),s.slice(12,16),s.slice(16,20),s.slice(20)].join("-");
    },
  });
}
