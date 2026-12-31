// Unified backend bridge: seamlessly supports both Wails v2 Desktop GUI and Zero-Dep Web HTTP/SSE mode.
(function () {
  const isWails = !!(window.go && window.go.main && window.go.main.App);

  async function apiFetch(url, opts = {}) {
    const res = await fetch(url, {
      headers: opts.body instanceof FormData ? undefined : { "Content-Type": "application/json" },
      ...opts,
    });
    const text = await res.text();
    let data = null;
    try { data = text ? JSON.parse(text) : null; } catch { data = text; }
    if (!res.ok) {
      throw new Error((data && data.error) || text || `HTTP ${res.status}`);
    }
    return data;
  }

  const Bridge = {
    isDesktop: isWails,

    async getAppInfo() {
      return isWails ? window.go.main.App.GetAppInfo() : apiFetch("/api/info");
    },
    async getConfig() {
      return isWails ? window.go.main.App.GetConfig() : apiFetch("/api/config");
    },
    async saveConfig(cfg) {
      return isWails
        ? window.go.main.App.SaveConfig(cfg)
        : apiFetch("/api/config", { method: "POST", body: JSON.stringify(cfg) });
    },
    async listInterfaces() {
      return isWails ? window.go.main.App.ListInterfaces() : apiFetch("/api/interfaces");
    },
    async validateSubnetExpr(expr) {
      if (isWails) return window.go.main.App.ValidateSubnetExpr(expr);
      const r = await apiFetch("/api/subnet/validate", { method: "POST", body: JSON.stringify({ expr }) });
      return r.count;
    },
    async detectServerIP(targetIP) {
      if (isWails) return window.go.main.App.DetectServerIP(targetIP || "");
      const r = await apiFetch(`/api/detect-server-ip?targetIP=${encodeURIComponent(targetIP || "")}`);
      return r.ip;
    },
    async getDevices() {
      return isWails ? window.go.main.App.GetDevices() : apiFetch("/api/devices");
    },
    async clearDevices() {
      return isWails ? window.go.main.App.ClearDevices() : apiFetch("/api/devices", { method: "DELETE" });
    },
    async removeDevice(id) {
      return isWails
        ? window.go.main.App.RemoveDevice(id)
        : apiFetch(`/api/devices?id=${encodeURIComponent(id)}`, { method: "DELETE" });
    },
    async getScanProgress() {
      return isWails ? window.go.main.App.GetScanProgress() : apiFetch("/api/scan/progress");
    },
    async startScan(mode, clearBefore) {
      return isWails
        ? window.go.main.App.StartScan(mode, clearBefore)
        : apiFetch("/api/scan/start", { method: "POST", body: JSON.stringify({ mode, clearBefore }) });
    },
    async scanCustomExpr(expr, port, clearBefore) {
      return isWails
        ? window.go.main.App.ScanCustomExpr(expr, port || 0, clearBefore)
        : apiFetch("/api/scan/start", { method: "POST", body: JSON.stringify({ expr, port: port || 0, clearBefore }) });
    },
    async stopScan() {
      return isWails ? window.go.main.App.StopScan() : apiFetch("/api/scan/stop", { method: "POST" });
    },
    async batchModify(req) {
      return isWails
        ? window.go.main.App.BatchModify(req)
        : apiFetch("/api/modify", { method: "POST", body: JSON.stringify(req) });
    },
    async getFirmwareStatus() {
      return isWails ? window.go.main.App.GetFirmwareStatus() : apiFetch("/api/firmware");
    },
    async pickAndImportFirmware() {
      return window.go.main.App.PickAndImportFirmware();
    },
    async pickFirmwareDir() {
      return window.go.main.App.PickFirmwareDir();
    },
    async uploadWebFirmware(fileList) {
      const fd = new FormData();
      for (const f of fileList) fd.append("files", f);
      return apiFetch("/api/firmware/upload", { method: "POST", body: fd });
    },
    async deleteFirmwareFile(name) {
      return isWails
        ? window.go.main.App.DeleteFirmwareFile(name)
        : apiFetch("/api/firmware/delete", { method: "POST", body: JSON.stringify({ name }) });
    },
    async startUpgrade(req) {
      return isWails
        ? window.go.main.App.StartUpgrade(req)
        : apiFetch("/api/upgrade/start", { method: "POST", body: JSON.stringify(req) });
    },
    async getUpgradeTasks() {
      return isWails ? window.go.main.App.GetUpgradeTasks() : apiFetch("/api/upgrade/tasks");
    },
    async clearUpgradeTasks() {
      return isWails ? window.go.main.App.ClearUpgradeTasks() : apiFetch("/api/upgrade/tasks", { method: "DELETE" });
    },
    async execCommandBatch(devices, cmdLine, timeoutSec) {
      return isWails
        ? window.go.main.App.ExecCommandBatch(devices, cmdLine, timeoutSec || 12)
        : apiFetch("/api/exec", { method: "POST", body: JSON.stringify({ devices, cmdLine, timeoutSec: timeoutSec || 12 }) });
    },
    async getLogs() {
      return isWails ? window.go.main.App.GetLogs() : apiFetch("/api/logs");
    },
    async clearLogs() {
      return isWails ? window.go.main.App.ClearLogs() : apiFetch("/api/logs", { method: "DELETE" });
    },

    subscribe(handlers) {
      if (isWails && window.runtime && window.runtime.EventsOn) {
        for (const [ev, fn] of Object.entries(handlers)) {
          window.runtime.EventsOn("scantool:" + ev, fn);
        }
        return;
      }
      const es = new EventSource("/api/events");
      for (const [ev, fn] of Object.entries(handlers)) {
        es.addEventListener(ev, (e) => {
          try { fn(JSON.parse(e.data)); } catch {}
        });
      }
    },
  };

  window.Bridge = Bridge;
})();
