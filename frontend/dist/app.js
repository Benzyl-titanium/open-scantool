(function () {
  const $ = (id) => document.getElementById(id);

  const state = {
    appInfo: {},
    config: null,
    interfaces: [],
    devices: new Map(), // key = uppercase ID
    selectedIds: new Set(),
    firmware: { running: false, port: 6900, dir: "", files: [] },
    upgradeTasks: new Map(),
    logs: [],
    configTargets: [],
    opsCwd: "",
    opsRunning: false,
    opsHistoryIdx: -1,
    opsDraftInput: "",
    opsTranscript: [], // plain text lines for copy/export
    opsLineNo: 0,
    sortKey: "ip",
    sortDir: "asc",
  };

  function toast(msg, kind = "info") {
    const el = document.createElement("div");
    el.className = `toast toast-${kind}`;
    el.textContent = msg;
    $("toast-container").appendChild(el);
    setTimeout(() => el.remove(), 3800);
  }

  let activeConfirmResolve = null;
  function closeConfirmModal(accepted) {
    $("confirm-modal").classList.add("hidden");
    const resolve = activeConfirmResolve;
    activeConfirmResolve = null;
    if (resolve) resolve(!!accepted);
  }

  function showConfirmModal({ title = "确认操作", message = "", detail = "", confirmText = "确认", danger = true } = {}) {
    if (activeConfirmResolve) closeConfirmModal(false);
    $("confirm-title").textContent = title;
    $("confirm-message").textContent = message;
    const detEl = $("confirm-detail");
    if (detail) {
      detEl.textContent = detail;
      detEl.classList.remove("hidden");
    } else {
      detEl.textContent = "";
      detEl.classList.add("hidden");
    }
    const okBtn = $("btn-confirm-ok");
    okBtn.textContent = confirmText;
    okBtn.className = `btn ${danger ? "btn-danger" : "btn-primary"}`;
    $("confirm-modal").classList.remove("hidden");
    return new Promise((resolve) => {
      activeConfirmResolve = resolve;
    });
  }

  $("btn-confirm-ok").addEventListener("click", () => closeConfirmModal(true));
  $("btn-confirm-cancel").addEventListener("click", () => closeConfirmModal(false));
  $("btn-close-confirm").addEventListener("click", () => closeConfirmModal(false));
  $("confirm-modal").addEventListener("click", (e) => {
    if (e.target === $("confirm-modal")) closeConfirmModal(false);
  });
  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && activeConfirmResolve) closeConfirmModal(false);
  });

  function esc(str) {
    return String(str ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
  }

  async function copyText(text, label = "", flashEl = null) {
    const val = String(text ?? "").trim();
    if (!val || val === "—") return;
    try {
      await navigator.clipboard.writeText(val);
    } catch {
      const ta = document.createElement("textarea");
      ta.value = val;
      ta.style.position = "fixed";
      ta.style.opacity = "0";
      document.body.appendChild(ta);
      ta.select();
      document.execCommand("copy");
      ta.remove();
    }
    if (flashEl) {
      flashEl.classList.add("copied");
      setTimeout(() => flashEl.classList.remove("copied"), 650);
    }
    toast(label ? `已复制 ${label}：${val}` : `已复制：${val}`, "ok");
  }

  function renderCopyable(val, label) {
    const v = String(val ?? "").trim();
    if (!v) return "—";
    return `<span class="copyable" data-copy="${esc(v)}" data-label="${esc(label)}" title="单击复制${esc(label)}">${esc(v)}</span>`;
  }

  function formatBytes(bytes) {
    if (!bytes) return "0 B";
    if (bytes < 1024) return `${bytes} B`;
    if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
    return `${(bytes / (1024 * 1024)).toFixed(2)} MB`;
  }

  function formatKB(kbStr) {
    const n = parseInt(kbStr, 10);
    if (!n || isNaN(n)) return "—";
    if (n >= 1024) return `${(n / 1024).toFixed(1)} MB`;
    return `${n} KB`;
  }

  function parse4GBadge(raw) {
    if (!raw || raw.includes("faile to read")) return '<span class="muted">无/未检出</span>';
    if (raw.includes("+4g_network:OK")) return '<span class="tag tag-ok">4G在线</span>';
    if (raw.includes("ttyUSB")) return '<span class="tag tag-warn">4G模块</span>';
    return '<span class="muted">—</span>';
  }

  function getSelectedDevices() {
    const out = [];
    for (const id of state.selectedIds) {
      const dev = state.devices.get(id);
      if (dev) out.push(dev);
    }
    return out;
  }

  function toDeviceRefs(devs) {
    return devs.map((d) => ({
      id: d.id,
      targetIP: d.sourceIP && d.sourceIP !== "0.0.0.0" ? d.sourceIP : d.ip,
      name: d.name,
    }));
  }

  // --- Navigation ---
  function switchTab(tab) {
    document.querySelectorAll(".nav-item").forEach((b) => b.classList.toggle("active", b.dataset.tab === tab));
    document.querySelectorAll(".tab-panel").forEach((p) => p.classList.toggle("active", p.id === `tab-${tab}`));
    if (tab === "upgrade") {
      refreshFirmware();
      renderSelectedChips();
    } else if (tab === "ops") {
      renderSelectedChips();
      renderOpsQuickDeviceSelect();
      renderOpsCommandLibrary();
      setTimeout(() => focusActiveInlineInput(), 40);
    }
  }

  document.querySelectorAll(".nav-item").forEach((btn) => {
    btn.addEventListener("click", () => switchTab(btn.dataset.tab));
  });

  async function persistConfigPatch(patch) {
    if (!state.config) return;
    state.config = { ...state.config, ...patch };
    try {
      await Bridge.saveConfig(state.config);
    } catch {
      // ignore transient background preference save errors
    }
  }

  $("btn-theme").addEventListener("click", () => {
    const html = document.documentElement;
    const next = html.getAttribute("data-theme") === "dark" ? "light" : "dark";
    html.setAttribute("data-theme", next);
    localStorage.setItem("scantool-theme", next);
    persistConfigPatch({ theme: next });
  });
  const savedTheme = localStorage.getItem("scantool-theme");
  if (savedTheme) document.documentElement.setAttribute("data-theme", savedTheme);

  // --- Render Devices ---
  function renderDevices() {
    const q = $("device-search").value.trim().toLowerCase();
    const scope = $("device-scope-filter").value;

    const all = Array.from(state.devices.values());
    $("nav-device-count").textContent = all.length;
    const onlineCnt = all.filter((d) => !!d.online).length;
    const cachedCnt = all.length - onlineCnt;
    const summaryEl = $("device-stats-summary");
    if (summaryEl) {
      summaryEl.textContent = all.length === 0 ? "" : `在线 ${onlineCnt} · 缓存 ${cachedCnt}`;
    }

    const filtered = all.filter((d) => {
      if (scope === "online" && !d.online) return false;
      if (scope === "cached" && d.online) return false;
      if (scope === "lan" && d.discoveryMode !== "lan" && d.discoveryMode !== "multicast" && d.discoveryMode !== "l2cross") return false;
      if (scope === "subnet" && d.discoveryMode !== "subnet") return false;
      if (!q) return true;
      const hay = [d.name, d.ip, d.sourceIP, d.gw, d.netMask, d.id, d.mac, d.type, d.typeLabel, d.sn, d.version, d.subnetTag, d.mqtt_server_address]
        .join(" ").toLowerCase();
      return hay.includes(q);
    });

    // Sort by active column
    sortDevicesList(filtered);

    const tbody = $("device-tbody");
    if (filtered.length === 0) {
      tbody.innerHTML = `<tr class="empty-row"><td colspan="12"><div class="empty-state">
        <p>${all.length === 0 ? "尚未发现终端设备" : "没有匹配的设备"}</p>
        <small>${all.length === 0 ? "点击顶部“扫描全部”搜索设备，或点击右侧“自定义网段”设置 IP 范围与网卡" : "请尝试调整筛选关键字"}</small>
      </div></td></tr>`;
      updateSelectionUI();
      return;
    }

    tbody.innerHTML = filtered.map((d) => {
      const key = d.id.toUpperCase();
      const checked = state.selectedIds.has(key);
      const effIP = d.sourceIP && d.sourceIP !== "0.0.0.0" ? d.sourceIP : d.ip;
      const ipDiff = d.sourceIP && d.ip && d.sourceIP !== d.ip
        ? `<div class="muted mono" style="font-size:11px">配置IP: ${renderCopyable(d.ip, "配置IP")}</div>` : "";
      const modeTag = d.discoveryMode === "subnet"
        ? `<span class="tag tag-subnet" title="三层跨网段扫描">${esc(d.subnetTag || "跨网段")}</span>`
        : d.discoveryMode === "l2cross"
          ? `<span class="tag tag-warn" title="同二层局域网（与本机不同网段），无需改本机 IP 可直接点“配置”修改设备网段">${esc(d.subnetTag || "二层异网段")}</span>`
          : `<span class="tag tag-lan">${esc(d.subnetTag || "局域网")}</span>`;
      const autoTag = d.autoip === "1"
        ? `<span class="tag tag-ok">启用</span>`
        : `<span class="tag tag-static">禁用</span>`;
      const mqttText = d.mqtt_server_address
        ? `${d.mqtt_server_address}${d.mqtt_server_port ? ":" + d.mqtt_server_port : ""}`
        : "";

      const isOnline = !!d.online;
      const statusDot = isOnline
        ? `<span class="dev-status-dot online" title="本次在线（${esc(d.lastSeenText || "")}）"></span>`
        : `<span class="dev-status-dot cached" title="历史缓存（上次在线: ${esc(d.lastSeenText || "未知")}）"></span>`;
      const cacheBadge = isOnline ? "" : `<span class="tag tag-cached" title="来自本地持久化缓存，本次尚未扫描到">缓存</span>`;
      const rowClasses = [checked ? "selected" : "", isOnline ? "" : "cached-row"].filter(Boolean).join(" ");

      return `<tr class="${rowClasses}" data-id="${esc(key)}">
        <td class="col-check"><input type="checkbox" class="row-chk" data-id="${esc(key)}" ${checked ? "checked" : ""} /></td>
        <td><span class="dev-name-cell">${statusDot}<strong>${esc(d.name || "—")}</strong>${cacheBadge}</span></td>
        <td>${modeTag}</td>
        <td class="mono">${renderCopyable(effIP, "IP")}${ipDiff}</td>
        <td class="mono" style="font-size:11.5px">${renderCopyable(d.gw, "网关")}<div class="muted">${esc(d.netMask || "")}</div></td>
        <td>${autoTag}</td>
        <td class="mono">${renderCopyable(d.id, "MAC")}</td>
        <td>${esc(d.typeLabel || d.type)}</td>
        <td class="mono">${renderCopyable(d.sn, "序列号")}</td>
        <td class="mono" style="font-size:11.5px">${renderCopyable(mqttText, "MQTT")}</td>
        <td>${parse4GBadge(d["4g_module_info"])} <span class="muted">${formatKB(d.size)}</span></td>
        <td class="col-actions">
          <button class="btn btn-ghost btn-sm btn-row-cfg" data-id="${esc(key)}">配置</button>
          <button class="btn btn-ghost btn-sm btn-row-detail" data-id="${esc(key)}">详情</button>
          <button class="btn btn-ghost btn-sm btn-row-remove" data-id="${esc(key)}" title="移除此条记录">&times;</button>
        </td>
      </tr>`;
    }).join("");

    tbody.querySelectorAll(".copyable").forEach((el) => {
      el.addEventListener("click", (e) => {
        e.stopPropagation();
        copyText(el.dataset.copy, el.dataset.label, el);
      });
    });

    tbody.querySelectorAll(".row-chk").forEach((chk) => {
      chk.addEventListener("change", (e) => {
        const id = e.target.dataset.id;
        if (e.target.checked) state.selectedIds.add(id);
        else state.selectedIds.delete(id);
        e.target.closest("tr").classList.toggle("selected", e.target.checked);
        updateSelectionUI();
      });
    });

    tbody.querySelectorAll(".btn-row-cfg").forEach((btn) => {
      btn.addEventListener("click", () => {
        const d = state.devices.get(btn.dataset.id);
        if (d) openConfigModal([d]);
      });
    });

    tbody.querySelectorAll(".btn-row-detail").forEach((btn) => {
      btn.addEventListener("click", () => {
        const d = state.devices.get(btn.dataset.id);
        if (d) openDetailModal(d);
      });
    });

    tbody.querySelectorAll(".btn-row-remove").forEach((btn) => {
      btn.addEventListener("click", async () => {
        const id = btn.dataset.id;
        const d = state.devices.get(id);
        await Bridge.removeDevice(id);
        state.devices.delete(id);
        state.selectedIds.delete(id);
        renderDevices();
        toast(`已移除设备 ${d?.name || id}`, "info");
      });
    });

    updateSelectionUI();
  }

  function ipNum(ip) {
    const p = String(ip || "").split(".").map(Number);
    if (p.length !== 4 || p.some(isNaN)) return 0xffffffff;
    return (((p[0] << 24) >>> 0) + (p[1] << 16) + (p[2] << 8) + p[3]) >>> 0;
  }

  function sortDevicesList(arr) {
    const key = state.sortKey || "ip";
    const dir = state.sortDir === "desc" ? -1 : 1;
    const cmpStr = (a, b) => String(a || "").localeCompare(String(b || ""), "zh-CN", { numeric: true, sensitivity: "base" });
    arr.sort((a, b) => {
      let c = 0;
      switch (key) {
        case "ip":
          c = ipNum(a.sourceIP || a.ip) - ipNum(b.sourceIP || b.ip);
          break;
        case "gw":
          c = ipNum(a.gw) - ipNum(b.gw);
          break;
        case "name":
          c = cmpStr(a.name, b.name);
          break;
        case "source":
          c = cmpStr(a.subnetTag || a.discoveryMode, b.subnetTag || b.discoveryMode);
          break;
        case "dhcp":
          c = (a.autoip === "1" ? 1 : 0) - (b.autoip === "1" ? 1 : 0);
          break;
        case "id":
          c = cmpStr(a.id, b.id);
          break;
        case "type":
          c = cmpStr(a.typeLabel || a.type, b.typeLabel || b.type);
          break;
        case "sn":
          c = cmpStr(a.sn, b.sn);
          break;
        case "mqtt":
          c = cmpStr(a.mqtt_server_address, b.mqtt_server_address);
          break;
        default:
          c = ipNum(a.sourceIP || a.ip) - ipNum(b.sourceIP || b.ip);
      }
      if (c === 0) c = ipNum(a.sourceIP || a.ip) - ipNum(b.sourceIP || b.ip);
      return c * dir;
    });
  }

  function updateSortHeadersUI() {
    document.querySelectorAll("#tab-devices th.sortable").forEach((th) => {
      const active = th.dataset.sort === state.sortKey;
      th.classList.toggle("sort-active", active);
      const ind = th.querySelector(".sort-ind");
      if (ind) ind.textContent = active ? (state.sortDir === "desc" ? "▼" : "▲") : "";
    });
  }

  document.querySelectorAll("#tab-devices th.sortable").forEach((th) => {
    th.addEventListener("click", () => {
      const k = th.dataset.sort;
      if (state.sortKey === k) {
        state.sortDir = state.sortDir === "asc" ? "desc" : "asc";
      } else {
        state.sortKey = k;
        state.sortDir = "asc";
      }
      updateSortHeadersUI();
      renderDevices();
    });
  });

  function updateSelectionUI() {
    const n = getSelectedDevices().length;
    $("selected-count").textContent = `已选 ${n} 台`;
    $("btn-open-config").disabled = n === 0;
    $("btn-goto-upgrade").disabled = n === 0;
    $("btn-goto-ops").disabled = n === 0;
    const allChecks = document.querySelectorAll(".row-chk");
    $("chk-select-all").checked = allChecks.length > 0 && Array.from(allChecks).every((c) => c.checked);
    renderSelectedChips();
  }

  function renderSelectedChips() {
    const devs = getSelectedDevices();
    const upgradeHtml = devs.length === 0
      ? "未选择设备（请先在“设备管理”勾选目标终端）"
      : devs.map((d) => `<span class="chip mono">${esc(d.name || d.id)} (${esc(d.sourceIP || d.ip)})</span>`).join("");
    $("upgrade-target-chips").innerHTML = upgradeHtml;

    const opsBox = $("ops-target-chips");
    if (devs.length === 0) {
      opsBox.innerHTML = `<span>未选择设备（可在右上角下拉切换，或在“设备管理”勾选多台）</span>`;
    } else {
      opsBox.innerHTML = devs.map((d) => {
        const key = d.id.toUpperCase();
        return `<span class="term-chip mono">${esc(d.name || d.id)} (${esc(d.sourceIP || d.ip)})<button type="button" class="term-chip-x" data-id="${esc(key)}" title="移除">&times;</button></span>`;
      }).join("");
      opsBox.querySelectorAll(".term-chip-x").forEach((btn) => {
        btn.addEventListener("click", () => {
          state.selectedIds.delete(btn.dataset.id);
          renderDevices();
        });
      });
    }
    updateOpsPromptUI();
    renderOpsQuickDeviceSelect();
    renderUpgradeGuardHint();
  }

  $("chk-select-all").addEventListener("change", (e) => {
    document.querySelectorAll(".row-chk").forEach((chk) => {
      chk.checked = e.target.checked;
      const id = chk.dataset.id;
      if (e.target.checked) state.selectedIds.add(id);
      else state.selectedIds.delete(id);
      chk.closest("tr").classList.toggle("selected", e.target.checked);
    });
    updateSelectionUI();
  });

  $("device-search").addEventListener("input", renderDevices);
  $("device-scope-filter").addEventListener("change", renderDevices);
  $("chk-clear-before").addEventListener("change", (e) => {
    persistConfigPatch({ clearBeforeScan: e.target.checked });
  });

  $("btn-clear-devices").addEventListener("click", async () => {
    await Bridge.clearDevices();
    state.devices.clear();
    state.selectedIds.clear();
    renderDevices();
  });

  $("btn-export-csv").addEventListener("click", () => {
    const rows = Array.from(state.devices.values());
    if (!rows.length) return toast("当前没有可导出的设备", "err");
    sortDevicesList(rows);
    const header = ["状态", "编号", "来源", "IP地址", "配置IP", "网关", "掩码", "DHCP", "MAC/ID", "设备类型", "序列号", "固件版本", "MQTT地址", "MQTT端口", "SIP服务器"];
    const lines = [header.join(",")];
    for (const d of rows) {
      const vals = [
        d.online ? "在线" : "缓存",
        d.name,
        d.subnetTag,
        d.sourceIP || d.ip,
        d.ip,
        d.gw,
        d.netMask,
        d.autoip === "1" ? "启用" : "禁用",
        d.id,
        d.typeLabel || d.type,
        d.sn,
        d.version,
        d.mqtt_server_address,
        d.mqtt_server_port,
        d.sip_server_address,
      ];
      lines.push(vals.map((v) => `"${String(v ?? "").replace(/"/g, '""')}"`).join(","));
    }
    const blob = new Blob(["\uFEFF" + lines.join("\n")], { type: "text/csv;charset=utf-8;" });
    const a = document.createElement("a");
    a.href = URL.createObjectURL(blob);
    a.download = `scantool-devices-${new Date().toISOString().slice(0, 10)}.csv`;
    a.click();
    toast(`已导出 ${rows.length} 台设备到 CSV`, "ok");
  });

  // --- Scan Actions ---
  async function triggerScan(mode) {
    const clearBefore = $("chk-clear-before").checked;
    if (clearBefore) {
      state.devices.clear();
      state.selectedIds.clear();
      renderDevices();
    }
    try {
      await Bridge.startScan(mode, clearBefore);
    } catch (err) {
      toast("启动扫描失败: " + err.message, "err");
    }
  }

  $("btn-scan-all").addEventListener("click", () => triggerScan("all"));
  $("btn-scan-lan").addEventListener("click", () => triggerScan("lan"));
  $("btn-scan-subnets").addEventListener("click", () => {
    const enabled = (state.config?.customSubnets || []).filter((s) => s.enabled);
    if (enabled.length === 0) {
      toast("请先添加或勾选需要扫描的 IP 范围", "info");
      openSubnetModal();
      return;
    }
    triggerScan("subnets");
  });
  $("btn-scan-stop").addEventListener("click", () => Bridge.stopScan());

  async function runQuickScan() {
    const expr = $("quick-expr").value.trim();
    if (!expr) return toast("请输入要探测的 IP 范围（如 192.168.10.1-192.168.10.254）", "err");
    persistConfigPatch({ lastQuickExpr: expr });
    const clearBefore = $("chk-clear-before").checked;
    if (clearBefore) {
      state.devices.clear();
      state.selectedIds.clear();
      renderDevices();
    }
    try {
      await Bridge.scanCustomExpr(expr, state.config?.deviceUDPPort || 9528, clearBefore);
      switchTab("devices");
    } catch (err) {
      toast("网段表达式无效: " + err.message, "err");
    }
  }
  $("btn-quick-scan").addEventListener("click", runQuickScan);
  $("quick-expr").addEventListener("keydown", (e) => { if (e.key === "Enter") runQuickScan(); });
  $("quick-expr").addEventListener("change", () => {
    persistConfigPatch({ lastQuickExpr: $("quick-expr").value.trim() });
  });

  function renderProgress(p) {
    const wrap = $("scan-progress-wrap");
    const stopBtn = $("btn-scan-stop");
    if (p.running) {
      wrap.classList.remove("hidden");
      stopBtn.classList.remove("hidden");
    } else {
      stopBtn.classList.add("hidden");
      if (p.phase === "done") {
        setTimeout(() => {
          if (!$("btn-scan-stop").classList.contains("hidden")) return;
          wrap.classList.add("hidden");
        }, 2500);
      }
    }
    $("scan-progress-msg").textContent = p.message || "";
    $("scan-progress-stat").textContent = `${p.sent || 0} / ${p.total || 0} · 已发现 ${p.found || 0} 台`;
    const pct = p.total > 0 ? Math.min(100, (p.sent / p.total) * 100) : 0;
    $("scan-progress-fill").style.width = `${pct.toFixed(1)}%`;
  }

  // --- Custom IP Ranges & NICs Modal (Hikvision-style) ---
  function isValidIPv4(ip) {
    const parts = String(ip || "").trim().split(".");
    if (parts.length !== 4) return false;
    return parts.every((p) => /^\d{1,3}$/.test(p) && Number(p) >= 0 && Number(p) <= 255);
  }

  function buildRangeExpr() {
    const startIP = $("subnet-start-ip").value.trim();
    const endIP = $("subnet-end-ip").value.trim();
    if (!startIP && !endIP) return "";
    if (!startIP) return endIP;
    if (!endIP || endIP === startIP) return startIP;
    return `${startIP}-${endIP}`;
  }

  function formatRangeLabel(expr) {
    const s = String(expr || "").trim();
    if (s.includes("-") && !s.includes(",")) {
      const [a, b] = s.split("-", 2).map((x) => x.trim());
      if (isValidIPv4(a) && /^\d{1,3}$/.test(b)) {
        const octs = a.split(".");
        return `${a}  —  ${octs[0]}.${octs[1]}.${octs[2]}.${b}`;
      }
      return `${a}  —  ${b}`;
    }
    return s;
  }

  function updateSubnetSummary() {
    const enabledCount = (state.config?.customSubnets || []).filter((s) => s.enabled).length;
    const nicCount = (state.config?.selectedNICs || []).length;
    const badge = $("subnet-count-badge");
    if (badge) badge.textContent = enabledCount;
    const sum = $("subnet-modal-summary");
    if (sum) {
      const nicText = nicCount > 0 ? `已选 ${nicCount} 块网卡` : "全部活动网卡";
      sum.textContent = `已启用 ${enabledCount} 个 IP 范围 · ${nicText}`;
    }
  }

  function openSubnetModal() {
    renderSubnets();
    renderNICs();
    updateSubnetSummary();
    $("subnet-modal").classList.remove("hidden");
  }

  function closeSubnetModal() {
    $("subnet-modal").classList.add("hidden");
  }

  $("btn-open-subnet-modal").addEventListener("click", openSubnetModal);
  $("btn-close-subnet-modal").addEventListener("click", closeSubnetModal);
  $("btn-cancel-subnet-modal").addEventListener("click", closeSubnetModal);
  $("subnet-modal").addEventListener("click", (e) => {
    if (e.target === $("subnet-modal")) closeSubnetModal();
  });

  function renderSubnets() {
    const list = state.config?.customSubnets || [];
    updateSubnetSummary();
    const box = $("subnet-list");
    if (list.length === 0) {
      box.innerHTML = `<div class="empty-state" style="padding:18px 12px"><small>暂无保存的 IP 范围，请在上方输入起始 IP 到结束 IP 后点击“添加”</small></div>`;
      return;
    }
    box.innerHTML = list.map((s, idx) => {
      const rangeText = formatRangeLabel(s.expr);
      const hasRemark = s.name && s.name !== s.expr && s.name !== rangeText;
      return `
      <div class="list-item">
        <div class="list-item-main">
          <input type="checkbox" class="subnet-toggle" data-idx="${idx}" ${s.enabled ? "checked" : ""} />
          <div>
            <div class="list-item-title mono">${esc(rangeText)}</div>
            <div class="list-item-sub">${hasRemark ? esc(s.name) + " · " : ""}UDP:${s.port || 9528}</div>
          </div>
        </div>
        <div class="btn-group">
          <button class="btn btn-secondary btn-sm subnet-scan-one" data-idx="${idx}">扫此段</button>
          <button class="btn btn-ghost btn-sm subnet-del" data-idx="${idx}">删除</button>
        </div>
      </div>`;
    }).join("");

    box.querySelectorAll(".subnet-toggle").forEach((chk) => {
      chk.addEventListener("change", async (e) => {
        const i = Number(e.target.dataset.idx);
        state.config.customSubnets[i].enabled = e.target.checked;
        await Bridge.saveConfig(state.config);
        renderSubnets();
      });
    });

    box.querySelectorAll(".subnet-scan-one").forEach((btn) => {
      btn.addEventListener("click", async () => {
        const s = state.config.customSubnets[Number(btn.dataset.idx)];
        closeSubnetModal();
        switchTab("devices");
        const clearBefore = $("chk-clear-before").checked;
        if (clearBefore) {
          state.devices.clear();
          state.selectedIds.clear();
          renderDevices();
        }
        try {
          await Bridge.scanCustomExpr(s.expr, s.port || state.config.deviceUDPPort, clearBefore);
        } catch (err) {
          toast("扫描失败: " + err.message, "err");
        }
      });
    });

    box.querySelectorAll(".subnet-del").forEach((btn) => {
      btn.addEventListener("click", async () => {
        const i = Number(btn.dataset.idx);
        state.config.customSubnets.splice(i, 1);
        await Bridge.saveConfig(state.config);
        renderSubnets();
        toast("已删除 IP 范围", "info");
      });
    });
  }

  let validateTimer = null;
  function scheduleRangeValidation() {
    clearTimeout(validateTimer);
    const expr = buildRangeExpr();
    const hint = $("subnet-validate-hint");
    if (!expr) { hint.textContent = ""; hint.className = "validation-hint"; return; }
    validateTimer = setTimeout(async () => {
      try {
        const cnt = await Bridge.validateSubnetExpr(expr);
        hint.textContent = `有效范围，将探测 ${cnt} 个 IPv4 地址`;
        hint.className = "validation-hint ok";
      } catch (err) {
        hint.textContent = err.message;
        hint.className = "validation-hint err";
      }
    }, 180);
  }

  $("subnet-start-ip").addEventListener("input", scheduleRangeValidation);
  $("subnet-end-ip").addEventListener("input", scheduleRangeValidation);
  $("subnet-start-ip").addEventListener("blur", () => {
    const startIP = $("subnet-start-ip").value.trim();
    const endInput = $("subnet-end-ip");
    if (isValidIPv4(startIP) && !endInput.value.trim()) {
      const octs = startIP.split(".");
      const last = Number(octs[3]);
      endInput.value = `${octs[0]}.${octs[1]}.${octs[2]}.${last < 254 ? 254 : last}`;
      scheduleRangeValidation();
    }
  });

  async function addDraftRangeIfPresent(silentIfEmpty = false) {
    const expr = buildRangeExpr();
    if (!expr) {
      if (!silentIfEmpty) toast("请先输入起始 IP 和结束 IP", "err");
      return false;
    }
    const name = $("subnet-name").value.trim() || formatRangeLabel(expr);
    const port = parseInt($("subnet-port").value, 10) || 9528;
    const cnt = await Bridge.validateSubnetExpr(expr);
    const existing = state.config.customSubnets.find((s) => s.expr === expr && (s.port || 9528) === port);
    if (existing) {
      existing.enabled = true;
      if ($("subnet-name").value.trim()) existing.name = name;
    } else {
      state.config.customSubnets.push({
        id: "sn_" + Date.now(),
        name,
        expr,
        port,
        enabled: true,
      });
    }
    await Bridge.saveConfig(state.config);
    $("subnet-start-ip").value = "";
    $("subnet-end-ip").value = "";
    $("subnet-name").value = "";
    $("subnet-validate-hint").textContent = "";
    renderSubnets();
    if (!silentIfEmpty) toast(`已添加 IP 范围「${formatRangeLabel(expr)}」（${cnt} 个 IP）`, "ok");
    return true;
  }

  $("btn-add-subnet").addEventListener("click", async () => {
    try {
      await addDraftRangeIfPresent(false);
    } catch (err) {
      toast(err.message, "err");
    }
  });
  ["subnet-start-ip", "subnet-end-ip", "subnet-name"].forEach((id) => {
    $(id).addEventListener("keydown", async (e) => {
      if (e.key === "Enter") {
        e.preventDefault();
        try {
          await addDraftRangeIfPresent(false);
        } catch (err) {
          toast(err.message, "err");
        }
      }
    });
  });

  $("btn-subnet-scan-all").addEventListener("click", async () => {
    try {
      if (buildRangeExpr()) await addDraftRangeIfPresent(true);
    } catch (err) {
      return toast(err.message, "err");
    }
    closeSubnetModal();
    switchTab("devices");
    triggerScan("all");
  });

  $("btn-subnet-scan-only").addEventListener("click", async () => {
    try {
      if (buildRangeExpr()) await addDraftRangeIfPresent(true);
    } catch (err) {
      return toast(err.message, "err");
    }
    const enabled = (state.config?.customSubnets || []).filter((s) => s.enabled);
    if (enabled.length === 0) {
      return toast("请先添加或勾选至少一个 IP 范围", "err");
    }
    closeSubnetModal();
    switchTab("devices");
    triggerScan("subnets");
  });

  function renderNICs() {
    const selected = new Set(state.config?.selectedNICs || []);
    const box = $("nic-list");
    if (!state.interfaces.length) {
      box.innerHTML = `<div class="empty-state" style="padding:18px 12px"><small>未检测到活动 IPv4 网卡</small></div>`;
      return;
    }
    box.innerHTML = state.interfaces.map((nic) => `
      <div class="list-item">
        <div class="list-item-main">
          <input type="checkbox" class="nic-chk" data-name="${esc(nic.name)}" ${selected.has(nic.name) ? "checked" : ""} />
          <div>
            <div class="list-item-title">${esc(nic.name)} <span class="mono" style="color:var(--primary)">${esc(nic.ip)}</span></div>
            <div class="list-item-sub mono">掩码: ${esc(nic.netMask || "")} · 广播: ${esc(nic.broadcast)}</div>
          </div>
        </div>
      </div>`).join("");

    box.querySelectorAll(".nic-chk").forEach((chk) => {
      chk.addEventListener("change", async () => {
        const chosen = Array.from(box.querySelectorAll(".nic-chk:checked")).map((c) => c.dataset.name);
        state.config.selectedNICs = chosen;
        await Bridge.saveConfig(state.config);
        updateSubnetSummary();
        toast(chosen.length ? `已限定 ${chosen.length} 块局域网网卡` : "已恢复为全部活动网卡", "info");
      });
    });
  }

  $("btn-refresh-nics").addEventListener("click", async () => {
    state.interfaces = await Bridge.listInterfaces();
    renderNICs();
    toast("已刷新本机网卡列表", "ok");
  });

  // --- Config / Batch Modify Modal ---
  function openConfigModal(devs) {
    state.configTargets = devs;
    const isBatch = devs.length > 1;
    $("config-modal-title").textContent = isBatch ? `批量配置 ${devs.length} 台终端` : `配置终端：${devs[0].name || devs[0].id}`;
    $("config-modal-sub").textContent = isBatch
      ? "留空的字段将保持各终端原值不变；静态 IP 模式支持逐台 +1 连续分配"
      : `MAC/ID: ${devs[0].id} · 当前通信 IP: ${devs[0].sourceIP || devs[0].ip}`;

    $("cfg-seq-wrap").classList.toggle("hidden", !isBatch);
    $("cfg-ip-label").textContent = isBatch ? "起始 IP 地址（静态 IP）" : "设备 IP 地址";
    $("cfg-name-label").textContent = isBatch ? "设备编号前缀（留空不改）" : "设备编号 / 名称 (name)";
    $("cfg-results").classList.add("hidden");
    $("cfg-results").innerHTML = "";

    if (!isBatch) {
      const d = devs[0];
      $("cfg-autoip").value = d.autoip || "0";
      $("cfg-ip").value = d.ip || d.sourceIP || "";
      $("cfg-mask").value = d.netMask || "255.255.255.0";
      $("cfg-gw").value = d.gw || "";
      $("cfg-name").value = d.name || "";
      $("cfg-mqtt-addr").value = d.mqtt_server_address || "";
      $("cfg-mqtt-port").value = d.mqtt_server_port || "";
      $("cfg-sip-addr").value = d.sip_server_address || "";
      $("cfg-sip-port").value = d.sip_server_port || "";
      $("cfg-sip-account").value = d.sip_account || "";
      $("cfg-sip-pass").value = d.sip_password || "";
      $("cfg-sip-domain").value = d.sip_domain || "";
      $("cfg-check-host").value = d.check_host || "";
    } else {
      $("cfg-autoip").value = "";
      $("cfg-ip").value = "";
      $("cfg-mask").value = "";
      $("cfg-gw").value = "";
      $("cfg-name").value = "";
      $("cfg-mqtt-addr").value = "";
      $("cfg-mqtt-port").value = "";
      $("cfg-sip-addr").value = "";
      $("cfg-sip-port").value = "";
      $("cfg-sip-account").value = "";
      $("cfg-sip-pass").value = "";
      $("cfg-sip-domain").value = "";
      $("cfg-check-host").value = "";
    }
    const hasL2Cross = devs.some((d) => d.discoveryMode === "l2cross");
    const helperBar = $("cfg-local-subnet-bar");
    const helperHint = $("cfg-local-subnet-hint");
    const prefNIC = pickPreferredLocalNIC();
    helperBar.classList.toggle("l2warn", hasL2Cross);
    if (hasL2Cross) {
      helperHint.textContent = prefNIC
        ? `检测到「二层异网段」设备，可一键填入本机同网段（${prefNIC.name}: ${prefNIC.cidr}）拉回当前网段`
        : "检测到「二层异网段」设备，可一键填入本机同网段参数或启用 DHCP";
    } else {
      helperHint.textContent = prefNIC
        ? `本机参考网卡 ${prefNIC.name}（${prefNIC.ip} / ${prefNIC.netMask}）`
        : "快速填入本机同网段的 IP、掩码与网关";
    }

    syncConfigDHCPFields();
    updateBatchPreview();
    $("config-modal").classList.remove("hidden");
  }

  function pickPreferredLocalNIC() {
    const all = state.interfaces || [];
    if (!all.length) return null;
    const sel = new Set(state.config?.selectedNICs || []);
    if (sel.size > 0) {
      const picked = all.find((n) => sel.has(n.name));
      if (picked) return picked;
    }
    const physical = all.find((n) => !/^(docker|br-|veth|virbr|vmnet|vboxnet|tailscale|wg|tun|tap)/i.test(n.name));
    return physical || all[0];
  }

  function syncConfigDHCPFields() {
    const isDHCP = $("cfg-autoip").value === "1";
    ["cfg-ip", "cfg-mask", "cfg-gw", "cfg-seq-ip"].forEach((id) => {
      const el = $(id);
      if (el) el.disabled = isDHCP;
    });
  }

  $("btn-fill-local-subnet").addEventListener("click", async () => {
    if (!state.interfaces.length) {
      try {
        state.interfaces = await Bridge.listInterfaces();
      } catch {}
    }
    const nic = pickPreferredLocalNIC();
    if (!nic || !isValidIPv4(nic.ip)) {
      return toast("未检测到可用的本机 IPv4 网卡", "err");
    }
    const nicOcts = nic.ip.split(".").map(Number);
    const prefix = `${nicOcts[0]}.${nicOcts[1]}.${nicOcts[2]}`;
    const firstDev = state.configTargets[0];
    const devIP = firstDev ? (firstDev.ip || firstDev.sourceIP || "") : "";
    let hostOct = 100;
    if (isValidIPv4(devIP)) {
      const candidate = Number(devIP.split(".")[3]);
      if (candidate >= 2 && candidate <= 254 && candidate !== nicOcts[3]) {
        hostOct = candidate;
      }
    }
    if (hostOct === nicOcts[3]) hostOct = nicOcts[3] < 250 ? nicOcts[3] + 1 : 100;

    const suggestedIP = `${prefix}.${hostOct}`;
    const suggestedGW = `${prefix}.1`;
    $("cfg-autoip").value = "0";
    $("cfg-ip").value = suggestedIP;
    $("cfg-mask").value = nic.netMask || "255.255.255.0";
    $("cfg-gw").value = suggestedGW;
    syncConfigDHCPFields();
    updateBatchPreview();
    toast(`已填入 ${nic.name} 同网段参数：${suggestedIP}（网关 ${suggestedGW}）`, "ok");

    const ipInput = $("cfg-ip");
    ipInput.focus();
    const dotIdx = suggestedIP.lastIndexOf(".");
    if (dotIdx > 0) ipInput.setSelectionRange(dotIdx + 1, suggestedIP.length);
  });

  function updateBatchPreview() {
    const box = $("cfg-batch-preview");
    const devs = state.configTargets;
    const startIP = $("cfg-ip").value.trim();
    const autoip = $("cfg-autoip").value;
    const seq = $("cfg-seq-ip").checked;
    if (devs.length <= 1 || autoip === "1" || !startIP || !seq) {
      box.classList.add("hidden");
      return;
    }
    const parts = startIP.split(".").map(Number);
    if (parts.length !== 4 || parts.some((x) => isNaN(x) || x < 0 || x > 255)) {
      box.classList.add("hidden");
      return;
    }
    const base = (((parts[0] << 24) >>> 0) + (parts[1] << 16) + (parts[2] << 8) + parts[3]) >>> 0;
    const preview = devs.map((d, i) => {
      const v = (base + i) >>> 0;
      const ip = [(v >>> 24) & 255, (v >>> 16) & 255, (v >>> 8) & 255, v & 255].join(".");
      return `<div class="mono">${esc(d.name || d.id)} (${esc(d.sourceIP || d.ip)}) → <strong>${ip}</strong></div>`;
    }).join("");
    box.innerHTML = `<div style="margin-bottom:4px;font-weight:600">IP 递增分配预览：</div>${preview}`;
    box.classList.remove("hidden");
  }

  ["cfg-ip", "cfg-autoip", "cfg-seq-ip"].forEach((id) => {
    $(id).addEventListener("input", () => {
      syncConfigDHCPFields();
      updateBatchPreview();
    });
    $(id).addEventListener("change", () => {
      syncConfigDHCPFields();
      updateBatchPreview();
    });
  });

  $("btn-open-config").addEventListener("click", () => openConfigModal(getSelectedDevices()));
  $("btn-close-config").addEventListener("click", () => $("config-modal").classList.add("hidden"));
  $("btn-cancel-config").addEventListener("click", () => $("config-modal").classList.add("hidden"));
  $("config-modal").addEventListener("click", (e) => {
    if (e.target === $("config-modal")) $("config-modal").classList.add("hidden");
  });

  $("btn-submit-config").addEventListener("click", async () => {
    const optStr = (id) => {
      const v = $(id).value.trim();
      return v === "" ? null : v;
    };
    const isBatch = state.configTargets.length > 1;
    const autoipVal = optStr("cfg-autoip");
    const isDHCP = autoipVal === "1";
    const req = {
      devices: toDeviceRefs(state.configTargets),
      autoip: autoipVal,
      startIP: isDHCP ? "" : $("cfg-ip").value.trim(),
      sequentialIP: !isDHCP && isBatch && $("cfg-seq-ip").checked,
      netMask: isDHCP ? null : optStr("cfg-mask"),
      gw: isDHCP ? null : optStr("cfg-gw"),
      namePrefix: $("cfg-name").value.trim(),
      sequentialName: isBatch,
      mqtt_server_address: optStr("cfg-mqtt-addr"),
      mqtt_server_port: optStr("cfg-mqtt-port"),
      sip_server_address: optStr("cfg-sip-addr"),
      sip_server_port: optStr("cfg-sip-port"),
      sip_account: optStr("cfg-sip-account"),
      sip_password: optStr("cfg-sip-pass"),
      sip_domain: optStr("cfg-sip-domain"),
      check_host: optStr("cfg-check-host"),
      timeoutSec: 6,
    };

    const btn = $("btn-submit-config");
    btn.disabled = true;
    btn.textContent = "正在下发并等待确认...";
    try {
      const results = await Bridge.batchModify(req);
      const okCnt = results.filter((r) => r.success).length;
      const box = $("cfg-results");
      box.innerHTML = results.map((r) => `
        <div style="margin:4px 0">
          <span class="tag ${r.success ? "tag-ok" : "tag-err"}">${r.success ? "成功" : "失败"}</span>
          <span class="mono">${esc(r.id)}</span>
          ${r.assignedIP ? `→ <span class="mono">${esc(r.assignedIP)}</span>` : ""}
          <span class="muted">${esc(r.message)}</span>
        </div>`).join("");
      box.classList.remove("hidden");
      toast(`配置完成：${okCnt}/${results.length} 台成功`, okCnt === results.length ? "ok" : "err");
    } catch (err) {
      toast("下发配置出错: " + err.message, "err");
    } finally {
      btn.disabled = false;
      btn.textContent = "下发配置";
    }
  });

  // --- Device Detail Modal ---
  function openDetailModal(d) {
    $("detail-title").textContent = `设备详情 — ${d.name || d.id}`;
    const fields = [
      ["MAC / 设备 ID", d.id],
      ["设备编号 (name)", d.name],
      ["设备类型", `${d.typeLabel || ""} (${d.type})`],
      ["固件版本", d.version],
      ["实际通信 IP", d.sourceIP || d.ip],
      ["配置 IP", d.ip],
      ["子网掩码", d.netMask],
      ["默认网关", d.gw],
      ["DHCP（自动获取 IP）", d.autoip === "1" ? "启用" : "禁用"],
      ["发现来源", `${d.discoveryMode} (${d.subnetTag || ""})`],
      ["剩余存储空间", formatKB(d.size)],
      ["序列号 (SN)", d.sn],
      ["厂商 (vendor)", d.vendor],
      ["MQTT 服务器", `${d.mqtt_server_address || ""}:${d.mqtt_server_port || ""}`],
      ["SIP 服务器", `${d.sip_server_address || ""}:${d.sip_server_port || ""} (账号: ${d.sip_account || "—"}, 域: ${d.sip_domain || "—"})`],
      ["心跳检测主机", d.check_host],
      ["最后响应时间", d.lastSeenText],
    ];
    $("detail-body").innerHTML = `
      <div class="detail-grid">
        ${fields.map(([k, v]) => `<div class="detail-k">${esc(k)}</div><div class="detail-v mono">${renderCopyable(v, k)}</div>`).join("")}
      </div>
      <h4 style="margin:14px 0 6px;font-size:13px">4G 模块诊断信息</h4>
      <pre class="terminal-output" style="min-height:90px;max-height:200px">${esc(d["4g_module_info"] || "无 4G 信息")}</pre>
    `;
    $("detail-body").querySelectorAll(".copyable").forEach((el) => {
      el.addEventListener("click", () => copyText(el.dataset.copy, el.dataset.label, el));
    });
    $("detail-modal").classList.remove("hidden");
  }
  $("btn-close-detail").addEventListener("click", () => $("detail-modal").classList.add("hidden"));
  $("btn-detail-ok").addEventListener("click", () => $("detail-modal").classList.add("hidden"));
  $("detail-modal").addEventListener("click", (e) => {
    if (e.target === $("detail-modal")) $("detail-modal").classList.add("hidden");
  });

  // --- Firmware Upgrade ---
  async function refreshFirmware() {
    try {
      const st = await Bridge.getFirmwareStatus();
      state.firmware = st;
      $("fw-dir-label").textContent = `目录: ${st.dir} · HTTP 端口 :${st.port}`;
      $("status-http").textContent = `HTTP :${st.port}`;
      $("dot-http").className = `dot ${st.running ? "dot-ok" : "dot-off"}`;

      const list = $("fw-file-list");
      const files = st.files || [];
      if (!files.length) {
        list.innerHTML = `<div class="empty-state"><small>目录为空，请点击“添加固件文件”导入 comUpgrade 及 *.tar.bz2 固件包</small></div>`;
      } else {
        list.innerHTML = files.map((f) => {
          const kindTag = f.kind === "script"
            ? `<span class="tag tag-ok">升级脚本</span>`
            : f.kind === "package"
              ? `<span class="tag tag-subnet">${esc(f.prefix || "固件包")}</span>`
              : `<span class="tag tag-static">其他</span>`;
          return `<div class="list-item">
            <div>
              <div class="list-item-title mono">${esc(f.name)} ${kindTag}</div>
              <div class="list-item-sub">${formatBytes(f.size)} · ${esc(f.modTime)}</div>
            </div>
            <button class="btn btn-ghost btn-sm btn-del-fw" data-name="${esc(f.name)}">删除</button>
          </div>`;
        }).join("");

        list.querySelectorAll(".btn-del-fw").forEach((btn) => {
          btn.addEventListener("click", async () => {
            await Bridge.deleteFirmwareFile(btn.dataset.name);
            toast("已删除 " + btn.dataset.name, "info");
            refreshFirmware();
          });
        });
      }

      const scripts = files.filter((f) => f.kind === "script");
      const pkgs = files.filter((f) => f.kind === "package");
      const prevPkg = $("upgrade-pkg-select").value;
      $("upgrade-script-select").innerHTML = scripts.length
        ? scripts.map((f) => `<option value="${esc(f.name)}">${esc(f.name)}</option>`).join("")
        : `<option value="comUpgrade">comUpgrade（请先导入）</option>`;
      $("upgrade-pkg-select").innerHTML = pkgs.length
        ? pkgs.map((f) => `<option value="${esc(f.name)}">${esc(f.name)} (${formatBytes(f.size)})</option>`).join("")
        : `<option value="">未找到 *.tar.bz2 固件包</option>`;
      if (prevPkg && pkgs.some((f) => f.name === prevPkg)) {
        $("upgrade-pkg-select").value = prevPkg;
      } else {
        autoMatchFirmwarePackage();
      }
      renderUpgradeGuardHint();
    } catch (err) {
      toast("加载固件目录失败: " + err.message, "err");
    }
  }

  function analyzeUpgradeSafety(devs, pkgName) {
    const pkgMeta = (state.firmware.files || []).find((f) => f.name === pkgName) || null;
    const l2CrossDevs = devs.filter((d) => d.discoveryMode === "l2cross");
    const mismatchedDevs = pkgMeta && pkgMeta.typeCode
      ? devs.filter((d) => d.type && d.type !== pkgMeta.typeCode)
      : [];
    return { pkgMeta, l2CrossDevs, mismatchedDevs };
  }

  function autoMatchFirmwarePackage() {
    const devs = getSelectedDevices();
    const pkgs = (state.firmware.files || []).filter((f) => f.kind === "package");
    if (!devs.length || !pkgs.length) return;
    const types = Array.from(new Set(devs.map((d) => d.type).filter(Boolean)));
    if (types.length === 1) {
      const match = pkgs.find((f) => f.typeCode === types[0]);
      if (match) $("upgrade-pkg-select").value = match.name;
    }
  }

  function renderUpgradeGuardHint() {
    const box = $("upgrade-guard-box");
    if (!box) return;
    const devs = getSelectedDevices();
    const pkgName = $("upgrade-pkg-select").value;
    if (!devs.length || !pkgName) {
      box.className = "upgrade-guard-box hidden";
      box.textContent = "";
      return;
    }
    const { pkgMeta, l2CrossDevs, mismatchedDevs } = analyzeUpgradeSafety(devs, pkgName);
    const msgs = [];
    let level = "ok";

    if (mismatchedDevs.length > 0) {
      level = "err";
      const sample = mismatchedDevs.slice(0, 3).map((d) => `${d.name || d.id}(${d.typeLabel || d.type})`).join("、");
      const more = mismatchedDevs.length > 3 ? ` 等 ${mismatchedDevs.length} 台` : "";
      msgs.push(`机型不匹配：${sample}${more} 与固件包 ${pkgMeta.prefix} (${pkgMeta.typeCode}) 不一致，强行升级可能导致设备变砖！`);
    }
    if (l2CrossDevs.length > 0) {
      if (level !== "err") level = "warn";
      const sample = l2CrossDevs.slice(0, 3).map((d) => `${d.name || d.id}(${d.sourceIP || d.ip})`).join("、");
      msgs.push(`包含「二层异网段」设备：${sample}，HTTP 拉取固件需先在「设备管理」点「配置」改为同网段或启用 DHCP。`);
    }
    if (msgs.length === 0) {
      if (pkgMeta && pkgMeta.typeCode) {
        msgs.push(`机型校验通过：所选 ${devs.length} 台设备均匹配固件包前缀 ${pkgMeta.prefix} (${pkgMeta.typeCode})。`);
      } else {
        box.className = "upgrade-guard-box hidden";
        box.textContent = "";
        return;
      }
    }
    box.className = `upgrade-guard-box ${level}`;
    box.textContent = msgs.join("\n");
  }

  $("upgrade-pkg-select").addEventListener("change", renderUpgradeGuardHint);

  $("btn-goto-upgrade").addEventListener("click", async () => {
    switchTab("upgrade");
    autoMatchFirmwarePackage();
    renderUpgradeGuardHint();
    const devs = getSelectedDevices();
    if (devs.length && !$("upgrade-server-ip").value.trim()) {
      const ip = await Bridge.detectServerIP(devs[0].sourceIP || devs[0].ip);
      if (ip) $("upgrade-server-ip").value = ip;
    }
  });
  $("btn-goto-ops").addEventListener("click", () => switchTab("ops"));

  $("btn-refresh-fw").addEventListener("click", refreshFirmware);
  $("btn-pick-fw-dir").addEventListener("click", async () => {
    if (!Bridge.isDesktop) {
      return toast("Web 模式下请在配置文件或启动参数中指定目录，可直接使用“添加固件文件”上传", "info");
    }
    try {
      const dir = await Bridge.pickFirmwareDir();
      if (dir) {
        state.config = await Bridge.getConfig();
        toast("已切换固件目录: " + dir, "ok");
        refreshFirmware();
      }
    } catch (err) {
      toast(err.message, "err");
    }
  });

  $("btn-import-fw").addEventListener("click", async () => {
    if (Bridge.isDesktop) {
      try {
        const added = await Bridge.pickAndImportFirmware();
        if (added && added.length) {
          toast(`已导入 ${added.length} 个文件`, "ok");
          refreshFirmware();
        }
      } catch (err) {
        toast("导入失败: " + err.message, "err");
      }
    } else {
      $("web-file-upload").click();
    }
  });

  $("web-file-upload").addEventListener("change", async (e) => {
    if (!e.target.files.length) return;
    try {
      const r = await Bridge.uploadWebFirmware(e.target.files);
      toast(`已上传 ${(r.files || []).length} 个文件`, "ok");
      e.target.value = "";
      refreshFirmware();
    } catch (err) {
      toast("上传失败: " + err.message, "err");
    }
  });

  $("btn-auto-detect-ip").addEventListener("click", async () => {
    const devs = getSelectedDevices();
    const target = devs.length ? (devs[0].sourceIP || devs[0].ip) : "";
    const ip = await Bridge.detectServerIP(target);
    if (ip) {
      $("upgrade-server-ip").value = ip;
      persistConfigPatch({ lastUpgradeServerIP: ip });
      toast("自动探测到本机出口 IP: " + ip, "ok");
    } else {
      toast("无法自动探测本机 IP，请手动填写", "err");
    }
  });
  $("upgrade-server-ip").addEventListener("change", () => {
    persistConfigPatch({ lastUpgradeServerIP: $("upgrade-server-ip").value.trim() });
  });

  $("btn-start-upgrade").addEventListener("click", async () => {
    const devs = getSelectedDevices();
    if (!devs.length) return toast("请先在“设备管理”中勾选需要升级的设备", "err");
    const pkg = $("upgrade-pkg-select").value;
    if (!pkg) return toast("请先导入并选择一个固件包 (*.tar.bz2)", "err");

    const { pkgMeta, l2CrossDevs, mismatchedDevs } = analyzeUpgradeSafety(devs, pkg);
    if (mismatchedDevs.length > 0) {
      const detail = mismatchedDevs
        .map((d) => `• ${d.name || d.id} (${d.sourceIP || d.ip}) — 设备类型: ${d.typeLabel || d.type}`)
        .join("\n") + `\n\n当前所选固件包: ${pkg} (${pkgMeta.prefix} / 类型码 ${pkgMeta.typeCode})`;
      const proceed = await showConfirmModal({
        title: "机型不匹配警告（高危）",
        message: `检测到 ${mismatchedDevs.length} 台设备的机型与所选固件包不匹配，刷入错误固件可能导致终端无法启动！是否确认仍要继续？`,
        detail,
        confirmText: "忽略警告并继续",
        danger: true,
      });
      if (!proceed) return;
    }
    if (l2CrossDevs.length > 0) {
      const detail = l2CrossDevs
        .map((d) => `• ${d.name || d.id} (${d.sourceIP || d.ip}) [二层异网段]`)
        .join("\n");
      const proceed = await showConfirmModal({
        title: "二层异网段升级提醒",
        message: `所选设备包含 ${l2CrossDevs.length} 台「二层异网段」设备。固件升级需要终端通过 HTTP 访问本机下载升级包，建议先在「设备管理」点「配置」将设备改到同网段或启用 DHCP 后再升级。`,
        detail,
        confirmText: "仍要尝试下发",
        danger: false,
      });
      if (!proceed) return;
    }

    const srvIP = $("upgrade-server-ip").value.trim();
    if (srvIP) persistConfigPatch({ lastUpgradeServerIP: srvIP });
    try {
      const tasks = await Bridge.startUpgrade({
        devices: toDeviceRefs(devs),
        scriptFile: $("upgrade-script-select").value || "comUpgrade",
        masterPackage: pkg,
        serverIP: srvIP,
        useBroadcastAck: $("chk-upgrade-bcast-ack").checked,
      });
      for (const t of tasks) state.upgradeTasks.set(t.deviceID.toUpperCase(), t);
      renderUpgradeTasks();
      toast(`已向 ${tasks.length} 台设备发送升级指令`, "ok");
    } catch (err) {
      toast("启动升级失败: " + err.message, "err");
    }
  });

  $("btn-clear-upgrades").addEventListener("click", async () => {
    await Bridge.clearUpgradeTasks();
    state.upgradeTasks.clear();
    renderUpgradeTasks();
  });

  function renderUpgradeTasks() {
    const tbody = $("upgrade-tasks-tbody");
    const list = Array.from(state.upgradeTasks.values());
    if (!list.length) {
      tbody.innerHTML = `<tr class="empty-row"><td colspan="7"><div class="empty-state"><small>暂无升级任务</small></div></td></tr>`;
      return;
    }
    tbody.innerHTML = list.map((t) => {
      const tagClass = t.stage === "pkg_ok" ? "tag-ok" : t.stage === "failed" ? "tag-err" : "tag-subnet";
      return `<tr>
        <td class="mono">${esc(t.deviceID)}</td>
        <td class="mono">${esc(t.deviceIP)}</td>
        <td class="mono">${esc(t.serverIP)}</td>
        <td class="mono">${esc(t.masterPackage)}</td>
        <td><span class="mini-progress"><span style="width:${Math.round(t.percent || 0)}%"></span></span>${Math.round(t.percent || 0)}%</td>
        <td><span class="tag ${tagClass}">${esc(t.stage)}</span> ${esc(t.message)}</td>
        <td class="mono">${esc(t.updatedAt)}</td>
      </tr>`;
    }).join("");
  }

  // --- Remote Ops / SSH-style Terminal Workbench ---
  function getBuiltinCommandGroups() {
    const reboot4g = state.appInfo.reboot4g || "echo 0 >/sys/bus/platform/devices/leds/leds/PB3/brightness; sleep 3; echo 1 >/sys/bus/platform/devices/leds/leds/PB3/brightness;";
    return [
      {
        title: "设备与系统",
        items: [
          { name: "系统负载与内存", cmd: "uname -a; uptime; free" },
          { name: "磁盘空间占用", cmd: "df -h" },
          { name: "查看运行进程", cmd: "ps" },
          { name: "版本与设备配置", cmd: "cat /root/app/version; echo '---'; cat /root/app/DeviceConfig.ini" },
          { name: "查看 /root/app 目录", cmd: "ls -lh /root/app" },
          { name: "查看系统时间", cmd: "date" },
        ],
      },
      {
        title: "网络诊断",
        items: [
          { name: "查看网卡与 IP", cmd: "ifconfig" },
          { name: "查看路由表", cmd: "route -n" },
          { name: "查看监听端口", cmd: "netstat -tulnp 2>/dev/null || ss -tulnp" },
          { name: "查看 DNS 配置", cmd: "cat /etc/resolv.conf" },
          { name: "Ping 测试 (114)", cmd: "ping -c 3 114.114.114.114" },
          { name: "查看 ARP 邻居表", cmd: "arp -n" },
        ],
      },
      {
        title: "4G 模块运维",
        items: [
          { name: "查看 4G 串口设备", cmd: "ls -l /dev/ttyUSB* 2>/dev/null || echo '未检出 ttyUSB'" },
          { name: "查看 4G 网卡 (usb0)", cmd: "ifconfig usb0 2>/dev/null || echo '未检出 usb0'" },
          { name: "查看 PB3 电源状态", cmd: "cat /sys/bus/platform/devices/leds/leds/PB3/brightness 2>/dev/null || echo '无 PB3 节点'" },
          { name: "重启 4G 模块 (PB3)", cmd: reboot4g, risk: "warn", confirm: "确认重启所选终端的 4G 模块（PB3 断电 3 秒后上电）？" },
        ],
      },
      {
        title: "维护与控制",
        items: [
          { name: "内核日志 (近 30 行)", cmd: "dmesg | tail -n 30" },
          { name: "同步磁盘缓存", cmd: "sync && echo 'sync OK'" },
          { name: "重启终端设备", cmd: "/sbin/reboot", risk: "danger", confirm: "确认立即重启所选终端设备（重启约需 30 秒）？" },
        ],
      },
    ];
  }

  function nowMsTimestamp() {
    const d = new Date();
    const pad = (n, w = 2) => String(n).padStart(w, "0");
    return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}.${pad(d.getMilliseconds(), 3)}`;
  }

  function getOpsPromptParts() {
    const devs = getSelectedDevices();
    const cwd = state.opsCwd || "~";
    let host = "device";
    let titleText = "root@未选择设备 — UDP:9528 免密终端";
    if (devs.length === 1) {
      const d = devs[0];
      const ip = d.sourceIP && d.sourceIP !== "0.0.0.0" ? d.sourceIP : d.ip;
      host = d.name || ip || d.id;
      titleText = `root@${host} (${ip}) ${cwd}> — UDP:9528 免密终端`;
    } else if (devs.length > 1) {
      host = `batch:${devs.length}台`;
      titleText = `root@批量会话 (${devs.length} 台设备) ${cwd}> — UDP:9528 免密终端`;
    }
    return {
      user: "root",
      host,
      cwd,
      plain: `root@${host} ${cwd}>`,
      html: `<span class="term-ps1-rich"><span class="ps-user">root</span><span class="ps-at">@</span><span class="ps-host">${esc(host)}</span><span class="ps-cwd">${esc(cwd)}</span><span class="ps-arrow">&gt;</span></span>`,
      titleText,
    };
  }

  function updateOpsPromptUI() {
    const p = getOpsPromptParts();
    $("ops-term-title").textContent = p.titleText;
    const activeRow = $("ops-output")?.querySelector(".term-active-row");
    if (activeRow) {
      const psEl = activeRow.querySelector(".term-ps1-slot");
      if (psEl) psEl.innerHTML = p.html;
    }
  }

  function focusActiveInlineInput() {
    const inp = $("ops-output")?.querySelector(".term-inline-input");
    if (inp && !inp.disabled) {
      inp.focus();
      return true;
    }
    $("ops-cmdline")?.focus();
    return false;
  }

  function bindTerminalKeyHandler(inputEl, sourceMode) {
    inputEl.addEventListener("keydown", (e) => {
      const hist = state.config?.cmdHistory || [];
      if (e.key === "Enter") {
        e.preventDefault();
        executeTerminalCommand(inputEl.value, sourceMode);
      } else if (e.key === "ArrowUp") {
        if (!hist.length) return;
        e.preventDefault();
        if (state.opsHistoryIdx === -1) {
          state.opsDraftInput = inputEl.value;
          state.opsHistoryIdx = hist.length - 1;
        } else if (state.opsHistoryIdx > 0) {
          state.opsHistoryIdx--;
        }
        inputEl.value = hist[state.opsHistoryIdx] || "";
        const len = inputEl.value.length;
        inputEl.setSelectionRange(len, len);
      } else if (e.key === "ArrowDown") {
        if (state.opsHistoryIdx === -1) return;
        e.preventDefault();
        if (state.opsHistoryIdx < hist.length - 1) {
          state.opsHistoryIdx++;
          inputEl.value = hist[state.opsHistoryIdx] || "";
        } else {
          state.opsHistoryIdx = -1;
          inputEl.value = state.opsDraftInput || "";
        }
        const len = inputEl.value.length;
        inputEl.setSelectionRange(len, len);
      } else if (e.ctrlKey && e.key.toLowerCase() === "l") {
        e.preventDefault();
        clearTerminalScreen();
      }
    });
  }

  function createTermRow(ts, lineNo, cellHtml, extraRowClass = "") {
    const row = document.createElement("div");
    row.className = `term-row ${extraRowClass}`.trim();
    row.innerHTML = `
      <div class="term-gutter">
        <span class="term-ts">[${esc(ts)}]</span>
        <span class="term-lineno">${lineNo}</span>
      </div>
      <div class="term-cell">${cellHtml}</div>
    `;
    return row;
  }

  function mountActivePromptRow(preserveDraft = "") {
    const screen = $("ops-output");
    if (!screen) return;
    const old = screen.querySelector(".term-active-row");
    if (old) old.remove();

    state.opsLineNo += 1;
    const ts = nowMsTimestamp();
    const p = getOpsPromptParts();
    const row = createTermRow(
      ts,
      state.opsLineNo,
      `<span class="term-ps1-slot">${p.html}</span><input type="text" class="term-inline-input mono" autocomplete="off" spellcheck="false" />`,
      "term-active-row"
    );
    const inp = row.querySelector(".term-inline-input");
    inp.value = preserveDraft;
    bindTerminalKeyHandler(inp, "inline");
    screen.appendChild(row);
    screen.scrollTop = screen.scrollHeight;
    return inp;
  }

  function renderOpsQuickDeviceSelect() {
    const sel = $("ops-quick-device");
    if (!sel) return;
    const all = Array.from(state.devices.values()).sort((a, b) => ipNum(a.sourceIP || a.ip) - ipNum(b.sourceIP || b.ip));
    const selected = getSelectedDevices();
    const opts = [];
    if (selected.length > 1) {
      opts.push(`<option value="__batch__">批量模式：已选 ${selected.length} 台</option>`);
    } else {
      opts.push(`<option value="">${all.length ? "快速切换目标设备..." : "暂无设备（先扫描）"}</option>`);
    }
    for (const d of all) {
      const key = d.id.toUpperCase();
      const ip = d.sourceIP && d.sourceIP !== "0.0.0.0" ? d.sourceIP : d.ip;
      const label = `${d.name || d.id} (${ip})`;
      const isSel = selected.length === 1 && selected[0].id.toUpperCase() === key;
      opts.push(`<option value="${esc(key)}" ${isSel ? "selected" : ""}>${esc(label)}</option>`);
    }
    sel.innerHTML = opts.join("");
    if (selected.length === 1) {
      sel.value = selected[0].id.toUpperCase();
    } else if (selected.length > 1) {
      sel.value = "__batch__";
    } else {
      sel.value = "";
    }
  }

  $("ops-quick-device").addEventListener("change", (e) => {
    const val = e.target.value;
    if (!val || val === "__batch__") return;
    state.selectedIds.clear();
    state.selectedIds.add(val);
    state.opsCwd = "";
    renderDevices();
    focusActiveInlineInput();
  });

  function renderTerminalBanner() {
    const screen = $("ops-output");
    screen.innerHTML = "";
    state.opsTranscript = [];
    state.opsLineNo = 0;
    mountActivePromptRow();
  }

  function clearTerminalScreen() {
    renderTerminalBanner();
    focusActiveInlineInput();
  }

  $("btn-term-clear").addEventListener("click", clearTerminalScreen);
  $("btn-term-copy").addEventListener("click", async () => {
    const text = state.opsTranscript.join("\n").trim();
    if (!text) return toast("当前终端没有可复制的输出", "info");
    try {
      await navigator.clipboard.writeText(text);
      toast("已复制终端输出到剪贴板", "ok");
    } catch {
      const ta = document.createElement("textarea");
      ta.value = text;
      document.body.appendChild(ta);
      ta.select();
      document.execCommand("copy");
      ta.remove();
      toast("已复制终端输出到剪贴板", "ok");
    }
  });
  $("btn-term-export").addEventListener("click", () => {
    const text = state.opsTranscript.join("\n").trim();
    if (!text) return toast("当前终端没有可导出的会话日志", "info");
    const blob = new Blob([text + "\n"], { type: "text/plain;charset=utf-8;" });
    const a = document.createElement("a");
    a.href = URL.createObjectURL(blob);
    a.download = `scantool-terminal-${new Date().toISOString().slice(0, 19).replace(/[:T]/g, "-")}.log`;
    a.click();
    toast("已导出终端会话日志", "ok");
  });

  // Click empty area of terminal screen focuses the inline prompt input (without interrupting text selection)
  $("ops-output").addEventListener("click", (e) => {
    if (e.target && e.target.classList && e.target.classList.contains("term-inline-input")) return;
    const sel = window.getSelection();
    if (sel && sel.toString().length > 0) return;
    focusActiveInlineInput();
  });

  function pushCommandHistory(cmd) {
    if (!state.config) return;
    const hist = Array.isArray(state.config.cmdHistory) ? [...state.config.cmdHistory] : [];
    if (hist[hist.length - 1] !== cmd) {
      hist.push(cmd);
      if (hist.length > 100) hist.splice(0, hist.length - 100);
    }
    state.opsHistoryIdx = -1;
    state.opsDraftInput = "";
    persistConfigPatch({ cmdHistory: hist, lastOpsCmd: cmd });
  }

  function shellSingleQuote(str) {
    return `'${String(str).replace(/'/g, "'\\''")}'`;
  }

  async function executeTerminalCommand(rawCmd, sourceMode = "bottom") {
    const cmdLine = String(rawCmd || "").trim();
    if (!cmdLine) return;

    if (cmdLine === "clear" || cmdLine === "cls") {
      $("ops-cmdline").value = "";
      clearTerminalScreen();
      return;
    }

    const devs = getSelectedDevices();
    if (!devs.length) {
      toast("请先在右上角选择设备，或在“设备管理”中勾选目标设备", "err");
      return;
    }
    if (state.opsRunning) {
      toast("上一条命令正在执行，请稍候...", "info");
      return;
    }

    pushCommandHistory(cmdLine);
    if (sourceMode === "bottom") $("ops-cmdline").value = "";

    const ts = nowMsTimestamp();
    const promptParts = getOpsPromptParts();
    const screen = $("ops-output");

    // Detect `cd <dir>` to provide persistent working-directory feel across UDP calls
    const isCdOnly = /^cd(\s+[^;&|<>]+)?$/.test(cmdLine);
    let actualCmd = cmdLine;
    if (isCdOnly) {
      const arg = cmdLine.slice(2).trim();
      if (!arg || arg === "~") {
        actualCmd = "cd /root 2>/dev/null || cd /; pwd";
      } else if (state.opsCwd && !arg.startsWith("/")) {
        actualCmd = `cd ${shellSingleQuote(state.opsCwd)} && cd ${arg} && pwd`;
      } else {
        actualCmd = `cd ${arg} && pwd`;
      }
    } else if (state.opsCwd) {
      actualCmd = `cd ${shellSingleQuote(state.opsCwd)} && ${cmdLine}`;
    }

    // Freeze the active inline prompt row into a static committed command row
    let cmdRow = screen.querySelector(".term-active-row");
    let cmdLineNo = state.opsLineNo;
    if (cmdRow) {
      cmdRow.classList.remove("term-active-row");
      const tsEl = cmdRow.querySelector(".term-ts");
      if (tsEl) tsEl.textContent = `[${ts}]`;
      const cell = cmdRow.querySelector(".term-cell");
      cell.classList.add("cmd-row");
      cell.innerHTML = `${promptParts.html}<span class="term-cmd-text">${esc(cmdLine)}</span><span class="term-dur">执行中...</span>`;
    } else {
      state.opsLineNo += 1;
      cmdLineNo = state.opsLineNo;
      cmdRow = createTermRow(
        ts,
        cmdLineNo,
        `${promptParts.html}<span class="term-cmd-text">${esc(cmdLine)}</span><span class="term-dur">执行中...</span>`
      );
      cmdRow.querySelector(".term-cell").classList.add("cmd-row");
      screen.appendChild(cmdRow);
    }

    const pendingRow = createTermRow(
      ts,
      state.opsLineNo + 1,
      `<span class="term-out-text muted-line">正在等待 ${devs.length} 台终端回执...</span>`,
      "term-pending-row"
    );
    screen.appendChild(pendingRow);
    screen.scrollTop = screen.scrollHeight;

    function appendOutputLines(resTs, rawText, extraClass = "") {
      const lines = String(rawText ?? "").replace(/\r?\n$/, "").split(/\r?\n/);
      for (const line of lines) {
        state.opsLineNo += 1;
        const row = createTermRow(
          resTs,
          state.opsLineNo,
          `<span class="term-out-text ${extraClass}">${esc(line)}</span>`
        );
        screen.appendChild(row);
        state.opsTranscript.push(`[${resTs}] ${String(state.opsLineNo).padStart(4, " ")} | ${line}`);
      }
    }

    state.opsRunning = true;
    $("btn-run-cmd").disabled = true;
    const t0 = performance.now();

    try {
      const results = await Bridge.execCommandBatch(toDeviceRefs(devs), actualCmd, 12);
      const fallbackTs = nowMsTimestamp();
      const elapsed = Math.round(performance.now() - t0);
      cmdRow.querySelector(".term-dur").textContent = `${elapsed}ms`;
      pendingRow.remove();

      state.opsTranscript.push(`[${ts}] ${String(cmdLineNo).padStart(4, " ")} | ${promptParts.plain} ${cmdLine}`);

      // If single-device `cd` succeeded, update virtual working directory
      if (isCdOnly && results.length === 1 && results[0].success) {
        const lines = String(results[0].output || "").trim().split(/\r?\n/).filter(Boolean);
        const nextDir = lines[lines.length - 1] || "";
        if (nextDir.startsWith("/")) {
          state.opsCwd = nextDir;
        }
      }

      for (const r of results) {
        const resTs = r.receivedAt || fallbackTs;
        const devObj = state.devices.get(String(r.id || "").toUpperCase());
        const devLabel = devObj && devObj.name ? `${devObj.name} · ${r.targetIP}` : `${r.id} · ${r.targetIP}`;
        if (results.length > 1 || !r.success) {
          state.opsLineNo += 1;
          const hdrRow = createTermRow(
            resTs,
            state.opsLineNo,
            `<span class="term-dev-text ${r.success ? "" : "fail"}">── [${esc(devLabel)}] ${r.success ? "OK" : "FAIL"} ──</span>`
          );
          screen.appendChild(hdrRow);
          state.opsTranscript.push(`[${resTs}] ${String(state.opsLineNo).padStart(4, " ")} | ── [${devLabel}] ${r.success ? "OK" : "FAIL"} ──`);
        }

        if (r.error) {
          appendOutputLines(resTs, `错误: ${r.error}`, "err");
        } else if (r.output && r.output.trim() !== "") {
          appendOutputLines(resTs, r.output, "");
        } else {
          appendOutputLines(resTs, "(命令执行成功，无输出)", "muted-line");
        }
      }
      state.opsTranscript.push("");
    } catch (err) {
      const errTs = nowMsTimestamp();
      cmdRow.querySelector(".term-dur").textContent = "异常";
      pendingRow.remove();
      appendOutputLines(errTs, `执行异常: ${err.message}`, "err");
      state.opsTranscript.push("");
    } finally {
      state.opsRunning = false;
      $("btn-run-cmd").disabled = false;
      const newInline = mountActivePromptRow();
      updateOpsPromptUI();
      screen.scrollTop = screen.scrollHeight;
      if (sourceMode === "bottom") {
        $("ops-cmdline").focus();
      } else if (newInline) {
        newInline.focus();
      }
    }
  }

  $("btn-run-cmd").addEventListener("click", () => executeTerminalCommand($("ops-cmdline").value, "bottom"));
  bindTerminalKeyHandler($("ops-cmdline"), "bottom");

  // Right-side Categorized Common Commands & Custom Snippets
  function renderOpsCommandLibrary() {
    const q = ($("ops-cmd-search").value || "").trim().toLowerCase();
    const box = $("ops-cmd-library");
    const customList = state.config?.customCommands || [];
    const groups = [];

    if (customList.length > 0) {
      groups.push({
        title: "自定义常用命令",
        custom: true,
        items: customList.map((c, idx) => ({ ...c, idx })),
      });
    }
    groups.push(...getBuiltinCommandGroups());

    const htmlParts = [];
    for (const g of groups) {
      const matched = g.items.filter((it) => {
        if (!q) return true;
        return (it.name + " " + it.cmd).toLowerCase().includes(q);
      });
      if (!matched.length) continue;

      const itemsHtml = matched.map((it) => {
        const riskBadge = it.risk === "danger"
          ? `<span class="tag tag-err">高危</span>`
          : it.risk === "warn"
            ? `<span class="tag tag-warn">注意</span>`
            : "";
        const delBtn = g.custom
          ? `<button type="button" class="cmd-mini-btn danger btn-cmd-del" data-idx="${it.idx}" title="删除">删</button>`
          : "";
        return `
          <div class="cmd-item">
            <div class="cmd-item-top">
              <span class="cmd-item-name">${esc(it.name)} ${riskBadge}</span>
              <span class="cmd-item-actions">
                <button type="button" class="cmd-mini-btn btn-cmd-fill" data-cmd="${esc(it.cmd)}" title="填入命令行编辑">填入</button>
                <button type="button" class="cmd-mini-btn run btn-cmd-exec" data-cmd="${esc(it.cmd)}" data-confirm="${esc(it.confirm || "")}" title="立即执行">执行</button>
                ${delBtn}
              </span>
            </div>
            <div class="cmd-item-code mono" data-cmd="${esc(it.cmd)}" title="${esc(it.cmd)}">${esc(it.cmd)}</div>
          </div>`;
      }).join("");

      htmlParts.push(`<div><div class="cmd-group-title">${esc(g.title)}</div><div class="cmd-group-list">${itemsHtml}</div></div>`);
    }

    box.innerHTML = htmlParts.length
      ? htmlParts.join("")
      : `<div class="empty-state" style="padding:20px 8px"><small>没有匹配的常用命令</small></div>`;

    box.querySelectorAll(".btn-cmd-fill, .cmd-item-code").forEach((el) => {
      el.addEventListener("click", () => {
        $("ops-cmdline").value = el.dataset.cmd || "";
        $("ops-cmdline").focus();
      });
    });

    box.querySelectorAll(".btn-cmd-exec").forEach((btn) => {
      btn.addEventListener("click", async () => {
        const confirmMsg = btn.dataset.confirm;
        if (confirmMsg) {
          const ok = await showConfirmModal({
            title: "高危操作确认",
            message: confirmMsg,
            detail: btn.dataset.cmd || "",
            confirmText: "确认执行",
            danger: true,
          });
          if (!ok) return;
        }
        executeTerminalCommand(btn.dataset.cmd || "", "inline");
      });
    });

    box.querySelectorAll(".btn-cmd-del").forEach((btn) => {
      btn.addEventListener("click", async () => {
        const idx = Number(btn.dataset.idx);
        state.config.customCommands.splice(idx, 1);
        await Bridge.saveConfig(state.config);
        renderOpsCommandLibrary();
        toast("已删除自定义命令", "info");
      });
    });
  }

  $("ops-cmd-search").addEventListener("input", renderOpsCommandLibrary);
  $("btn-toggle-add-cmd").addEventListener("click", () => {
    const box = $("ops-add-cmd-box");
    box.classList.toggle("hidden");
    if (!box.classList.contains("hidden")) $("ops-custom-name").focus();
  });
  $("btn-cancel-custom-cmd").addEventListener("click", () => {
    $("ops-add-cmd-box").classList.add("hidden");
  });
  $("btn-save-custom-cmd").addEventListener("click", async () => {
    const name = $("ops-custom-name").value.trim();
    const cmd = $("ops-custom-cmd").value.trim();
    if (!name || !cmd) return toast("请填写命令名称和命令内容", "err");
    if (!Array.isArray(state.config.customCommands)) state.config.customCommands = [];
    state.config.customCommands.push({ id: "cmd_" + Date.now(), name, cmd });
    await Bridge.saveConfig(state.config);
    $("ops-custom-name").value = "";
    $("ops-custom-cmd").value = "";
    $("ops-add-cmd-box").classList.add("hidden");
    renderOpsCommandLibrary();
    toast(`已保存常用命令「${name}」`, "ok");
  });

  $("ops-custom-cmd").addEventListener("keydown", (e) => {
    if (e.key === "Enter") {
      e.preventDefault();
      $("btn-save-custom-cmd").click();
    }
  });

  // --- Settings & Logs ---
  function renderSettings() {
    const c = state.config;
    if (!c) return;
    $("set-client-port").value = c.clientUDPPort;
    $("set-device-port").value = c.deviceUDPPort;
    $("set-http-port").value = c.httpPort;
    $("set-override-ip").value = c.overrideServerIP || "";
    $("set-concurrency").value = c.scanConcurrency;
    $("set-rate").value = c.scanRatePerSec;
    $("set-timeout").value = c.scanTimeoutMs;
    $("set-multicast").checked = !!c.enableMulticast;
    $("set-directed-bcast").checked = !!c.includeDirectedBroadcast;
    $("set-rewrite-port").checked = !!c.autoRewriteScriptPort;
    $("status-udp").textContent = `UDP :${c.clientUDPPort} → :${c.deviceUDPPort}`;
  }

  $("btn-save-settings").addEventListener("click", async () => {
    const next = {
      ...state.config,
      clientUDPPort: parseInt($("set-client-port").value, 10) || 9527,
      deviceUDPPort: parseInt($("set-device-port").value, 10) || 9528,
      httpPort: parseInt($("set-http-port").value, 10) || 6900,
      overrideServerIP: $("set-override-ip").value.trim(),
      scanConcurrency: parseInt($("set-concurrency").value, 10) || 64,
      scanRatePerSec: parseInt($("set-rate").value, 10) || 500,
      scanTimeoutMs: parseInt($("set-timeout").value, 10) || 2500,
      enableMulticast: $("set-multicast").checked,
      includeDirectedBroadcast: $("set-directed-bcast").checked,
      autoRewriteScriptPort: $("set-rewrite-port").checked,
    };
    try {
      await Bridge.saveConfig(next);
      state.config = await Bridge.getConfig();
      renderSettings();
      refreshFirmware();
      toast("设置已保存并生效", "ok");
    } catch (err) {
      toast("保存设置失败: " + err.message, "err");
    }
  });

  function renderLogs() {
    const box = $("log-box");
    box.innerHTML = state.logs.map((l) =>
      `<div class="log-line log-${esc(l.level)}">[${esc(l.time)}] [${esc(l.level.toUpperCase())}] ${esc(l.message)}</div>`
    ).join("");
    box.scrollTop = box.scrollHeight;
  }

  $("btn-clear-logs").addEventListener("click", async () => {
    await Bridge.clearLogs();
    state.logs = [];
    renderLogs();
  });

  // --- Bootstrap ---
  async function init() {
    try {
      const [info, cfg, nics, devs, tasks, logs] = await Promise.all([
        Bridge.getAppInfo(),
        Bridge.getConfig(),
        Bridge.listInterfaces(),
        Bridge.getDevices(),
        Bridge.getUpgradeTasks(),
        Bridge.getLogs(),
      ]);
      state.appInfo = info || {};
      state.config = cfg;
      state.interfaces = nics || [];
      for (const d of devs || []) state.devices.set(d.id.toUpperCase(), d);
      for (const t of tasks || []) state.upgradeTasks.set(t.deviceID.toUpperCase(), t);
      state.logs = logs || [];

      $("app-version").textContent = `v${info.version || "1.2.0"} · ${info.mode === "desktop" ? "桌面版" : "Web通用版"}`;
      if (info.dataDir) {
        const l2Info = info.l2Mode ? ` · 二层发现: ${info.l2Mode}` : "";
        $("settings-data-dir").textContent = `数据目录: ${info.dataDir}${l2Info}`;
      }
      if (cfg && (cfg.theme === "dark" || cfg.theme === "light")) {
        document.documentElement.setAttribute("data-theme", cfg.theme);
        localStorage.setItem("scantool-theme", cfg.theme);
      }
      $("chk-clear-before").checked = !!(cfg && cfg.clearBeforeScan);
      $("quick-expr").value = (cfg && cfg.lastQuickExpr) || "";
      $("upgrade-server-ip").value = (cfg && (cfg.lastUpgradeServerIP || cfg.overrideServerIP)) || "";
      if (!Bridge.isDesktop) {
        $("btn-pick-fw-dir").classList.add("hidden");
      }

      renderSettings();
      renderSubnets();
      renderNICs();
      renderDevices();
      renderUpgradeTasks();
      renderLogs();
      renderTerminalBanner();
      renderOpsCommandLibrary();
      await refreshFirmware();

      Bridge.subscribe({
        device(dev) {
          state.devices.set(dev.id.toUpperCase(), dev);
          renderDevices();
        },
        progress(p) {
          renderProgress(p);
        },
        upgradeStatus(t) {
          state.upgradeTasks.set(t.deviceID.toUpperCase(), t);
          renderUpgradeTasks();
        },
        log(entry) {
          state.logs.push(entry);
          if (state.logs.length > 500) state.logs.shift();
          renderLogs();
        },
      });
    } catch (err) {
      toast("初始化失败: " + err.message, "err");
    }
  }

  // --- Theme-safe custom dropdown enhancer for all <select> elements ---
  // Fixes GTK3/WebKitGTK native popup drawing a white background behind light text in dark mode.
  const openSelectMenus = new Set();

  function closeAllSelectMenus(exceptMenu = null) {
    for (const entry of openSelectMenus) {
      if (entry.menu === exceptMenu) continue;
      entry.menu.classList.add("hidden");
      entry.trigger.setAttribute("aria-expanded", "false");
    }
  }

  document.addEventListener("mousedown", (e) => {
    for (const entry of openSelectMenus) {
      if (entry.wrap.contains(e.target) || entry.menu.contains(e.target)) return;
    }
    closeAllSelectMenus();
  });
  window.addEventListener("resize", () => closeAllSelectMenus());
  document.addEventListener("scroll", (e) => {
    if (e.target && e.target.classList && e.target.classList.contains("cselect-menu")) return;
    closeAllSelectMenus();
  }, true);
  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape") closeAllSelectMenus();
  });

  function enhanceSelect(selectEl) {
    if (!selectEl || selectEl.dataset.enhanced === "1") return;
    selectEl.dataset.enhanced = "1";

    const wrap = document.createElement("div");
    wrap.className = "cselect";
    selectEl.parentNode.insertBefore(wrap, selectEl);
    wrap.appendChild(selectEl);
    selectEl.classList.add("cselect-native");
    selectEl.tabIndex = -1;

    const trigger = document.createElement("button");
    trigger.type = "button";
    trigger.className = "cselect-trigger";
    trigger.setAttribute("aria-haspopup", "listbox");
    trigger.setAttribute("aria-expanded", "false");
    trigger.innerHTML = `<span class="cselect-label"></span><svg class="cselect-arrow" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="6 9 12 15 18 9"/></svg>`;
    wrap.appendChild(trigger);

    const menu = document.createElement("div");
    menu.className = "cselect-menu hidden";
    menu.setAttribute("role", "listbox");
    document.body.appendChild(menu);

    const entry = { wrap, trigger, menu, selectEl };
    openSelectMenus.add(entry);

    const labelEl = trigger.querySelector(".cselect-label");
    const nativeValDesc = Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value");

    function sync() {
      const opts = Array.from(selectEl.options);
      const curVal = nativeValDesc.get.call(selectEl);
      const activeOpt = opts.find((o) => o.value === curVal) || opts[0];
      labelEl.textContent = activeOpt ? activeOpt.textContent : "";

      menu.innerHTML = "";
      for (const opt of opts) {
        const item = document.createElement("button");
        item.type = "button";
        item.className = "cselect-option" + (opt.value === curVal ? " selected" : "");
        item.setAttribute("role", "option");
        item.setAttribute("aria-selected", opt.value === curVal ? "true" : "false");
        item.disabled = opt.disabled;
        item.textContent = opt.textContent;
        item.addEventListener("click", () => {
          nativeValDesc.set.call(selectEl, opt.value);
          sync();
          closeAllSelectMenus();
          selectEl.dispatchEvent(new Event("input", { bubbles: true }));
          selectEl.dispatchEvent(new Event("change", { bubbles: true }));
        });
        menu.appendChild(item);
      }
    }

    function positionMenu() {
      const rect = trigger.getBoundingClientRect();
      menu.style.minWidth = `${Math.max(rect.width, 140)}px`;
      menu.style.left = `${Math.max(8, Math.min(rect.left, window.innerWidth - Math.max(rect.width, 140) - 8))}px`;
      menu.classList.remove("hidden");
      const mh = menu.offsetHeight || 160;
      const spaceBelow = window.innerHeight - rect.bottom - 8;
      if (spaceBelow < mh && rect.top > mh + 8) {
        menu.style.top = `${Math.max(8, rect.top - mh - 4)}px`;
      } else {
        menu.style.top = `${rect.bottom + 4}px`;
      }
    }

    trigger.addEventListener("click", (e) => {
      e.stopPropagation();
      const willOpen = menu.classList.contains("hidden");
      closeAllSelectMenus();
      if (willOpen) {
        sync();
        positionMenu();
        trigger.setAttribute("aria-expanded", "true");
      }
    });

    Object.defineProperty(selectEl, "value", {
      configurable: true,
      get() {
        return nativeValDesc.get.call(selectEl);
      },
      set(v) {
        nativeValDesc.set.call(selectEl, v);
        sync();
      },
    });

    const mo = new MutationObserver(sync);
    mo.observe(selectEl, { childList: true, subtree: true, attributes: true });
    selectEl.addEventListener("change", sync);
    sync();
  }

  document.querySelectorAll("select").forEach(enhanceSelect);

  init();
})();
